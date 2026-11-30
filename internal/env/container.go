package env

import (
	"fmt"
	"io"
)

// Runtime is the Docker/Podman-shaped control plane. Tests use FakeRuntime.
type Runtime interface {
	CreateAndStart(Spec) (id string, err error)
	Stop(id string) error
	Start(id string) error
	Remove(id string) error
	HasFile(id, path string) bool
	ReadFile(id, path string) ([]byte, error)
	Exec(id string, cmd []string) error
}

// StdioExecutor execs a command in a container with attached stdin/stdout.
type StdioExecutor interface {
	ExecStdio(handle string, argv, env []string) (stdin io.WriteCloser, stdout io.ReadCloser, stop func(), err error)
}

type Spec struct {
	Name        string
	Image       string
	CPUMillis   int
	MemoryBytes int64
	Network     string
	ExtraHosts  []string
	DisableIPv6 bool
	CAFile      string
}

type Container struct {
	RT     Runtime
	Image  string
	CAFile string
	// Scope is the plane identity. It prefixes container names so planes
	// sharing a runtime never collide; DockerCLI adds "rusui-", giving the
	// documented rusui-<scope>-<name>. The handle stays the container id.
	Scope string
}

func (c Container) Kind() string { return KindContainer }

func (c Container) Create(name string) (string, error) {
	return c.CreateSpec(Spec{Name: name})
}

func (c Container) CreateSpec(spec Spec) (string, error) {
	if c.RT == nil {
		return "", fmt.Errorf("env: container runtime required")
	}
	if spec.Image == "" {
		spec.Image = c.Image
	}
	if spec.Image == "" {
		return "", fmt.Errorf("env: guest image required")
	}
	if c.CAFile != "" && spec.CAFile == "" {
		spec.CAFile = c.CAFile
	}
	if c.Scope != "" && spec.Name != "" {
		spec.Name = c.Scope + "-" + spec.Name
	}
	ApplyTrustedNetwork(&spec)
	return c.RT.CreateAndStart(spec)
}

type SpecCreator interface {
	CreateSpec(Spec) (string, error)
}

func (c Container) Sleep(handle string) error {
	return c.RT.Stop(handle)
}

func (c Container) Wake(handle string) error {
	return c.RT.Start(handle)
}

func (c Container) Destroy(handle string) error {
	if handle == "" {
		return nil
	}
	return c.RT.Remove(handle)
}

// killGuestScript signals every process in the guest that exists when it
// starts, except PID 1 (the container keepalive) and the shell itself.
// Processes started by `docker exec`, such as the harness, have parent
// PID 0 inside the container, so selecting children of PID 1 misses them
// (#441). The list is taken once, so a harness exec'd for a requeued turn
// during the grace period is not killed. The grace ends as soon as every
// listed process is gone or a zombie (PID 1 does not reap), polled every
// 0.1 s; a process that ignores TERM is killed after one second (#448).
// The glob, loops, and read are shell builtins, so listing starts no
// process of its own.
const killGuestScript = `l=; for d in /proc/[0-9]*; do p=${d#/proc/}; [ "$p" = 1 ] || [ "$p" = "$$" ] || l="$l $p"; done; ` + killGuestTail

// killGuestTail signals the processes listed in $l and waits for them.
const killGuestTail = `[ -n "$l" ] || exit 0; kill -TERM $l 2>/dev/null; i=0; while :; do a=; for p in $l; do s=Z; { while read -r k v r; do [ "$k" = State: ] && { s=$v; break; }; done < /proc/$p/status; } 2>/dev/null; [ "$s" = Z ] || a="$a $p"; done; [ -n "$a" ] || exit 0; [ $i -lt 10 ] || break; sleep 0.1 2>/dev/null || sleep 1; i=$((i+1)); done; kill -KILL $a 2>/dev/null; exit 0`

func (c Container) KillGuest(handle string) error {
	if handle == "" || c.RT == nil {
		return nil
	}
	return c.RT.Exec(handle, []string{"/bin/sh", "-c", killGuestScript})
}

func (c Container) ExecStdio(handle string, argv, env []string) (io.WriteCloser, io.ReadCloser, func(), error) {
	x, ok := c.RT.(StdioExecutor)
	if !ok {
		return nil, nil, nil, fmt.Errorf("env: runtime cannot exec stdio")
	}
	return x.ExecStdio(handle, argv, env)
}

func (c Container) PlaceTree(handle, srcDir string) error {
	p, ok := c.RT.(interface {
		PlaceTree(handle, srcDir string) error
	})
	if !ok {
		return fmt.Errorf("env: runtime cannot place tree")
	}
	return p.PlaceTree(handle, srcDir)
}

// CaptureTree copies the workspace onto the host at destDir, so the tree
// after setup can become the snapshot (ADR 0007).
func (c Container) CaptureTree(handle, destDir string) error {
	x, ok := c.RT.(TreeCapturer)
	if !ok {
		return fmt.Errorf("env: runtime cannot capture tree")
	}
	return x.CaptureTree(handle, destDir)
}

// Setup runs `.agents/setup` when present. The engine calls this only
// when the environment's source hash is new.
func (c Container) Setup(handle, _ string) (Capture, error) {
	if !c.RT.HasFile(handle, SetupPath) {
		return Capture{Kind: CaptureSetup}, nil
	}
	return c.capture(handle, CaptureSetup, "", []string{"/bin/sh", SetupPath})
}

// Resume runs `.agents/resume` after wake when the file exists.
func (c Container) Resume(handle string) (Capture, error) {
	if !c.RT.HasFile(handle, ResumePath) {
		return Capture{Kind: CaptureResume}, nil
	}
	return c.capture(handle, CaptureResume, "", []string{"/bin/sh", ResumePath})
}

type Preparer interface {
	Setup(handle, sourceHash string) (Capture, error)
}

// TreeCapturer copies an environment's workspace into an existing host
// directory.
type TreeCapturer interface {
	CaptureTree(handle, destDir string) error
}

type Resumer interface {
	Resume(handle string) (Capture, error)
}
