package env

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// KindMachine is the guest-kernel isolation profile (ADR 0094): each
// environment is a virtual machine run by an operator backend program.
const KindMachine = "machine"

// Runner settings for the isolation profile (ADR 0094 D1, D6).
const (
	ProfileEnv        = "RUSUI_ISOLATION_PROFILE"
	MachineBackendEnv = "RUSUI_MACHINE_BACKEND"
)

// MachineTimeout bounds every backend operation except exec (ADR 0094 D2).
const MachineTimeout = 5 * time.Minute

// machineGuestEnvPrefix carries one guest environment value through the
// backend's own environment, so values never reach a host argv and never
// replace the backend's PATH or HOME.
const machineGuestEnvPrefix = "RUSUI_GUEST_ENV_"

// ErrHandleMismatch is a backend refusing a handle it did not issue: exit
// status 3 from stop, start, or remove (ADR 0094 D2). An exec status is the
// guest command's own and is never read as a mismatch.
var ErrHandleMismatch = errors.New("env: machine backend did not issue this handle")

// GuestKind reports whether a driver kind runs its environment in a guest
// reached only over an exec stream: a container or a machine. Such a
// handle is never a host path.
func GuestKind(kind string) bool {
	return kind == KindContainer || kind == KindMachine
}

// Profile reads the runner's isolation profile: container (the default) or
// machine. Any other value is an error, so a typo never runs a weaker one.
func Profile(getenv func(string) string) (string, error) {
	switch p := getenv(ProfileEnv); p {
	case "", KindContainer:
		return KindContainer, nil
	case KindMachine:
		return KindMachine, nil
	default:
		return "", fmt.Errorf("%s must be %s or %s, not %q", ProfileEnv, KindContainer, KindMachine, p)
	}
}

// Machine is the machine profile's driver. It is a Container whose
// runtime is a MachineBackend, so setup, resume, services, secrets, the
// tree copy and the guest stream all ride the backend's exec. Only the
// kind and the guest kill differ.
type Machine struct {
	Container
}

// NewMachine is the driver over backend b. Scope prefixes machine names
// as it does container names.
func NewMachine(b MachineBackend, image, caFile, scope string) Machine {
	return Machine{Container{RT: b, Image: image, CAFile: caFile, Scope: scope}}
}

func (m Machine) Kind() string { return KindMachine }

// KillGuest stops every guest process except PID 1, kernel threads, and
// the chain of processes that runs this exec: in a machine those are the
// guest's init and the backend's own exec agent, which must survive.
func (m Machine) KillGuest(handle string) error {
	if handle == "" || m.RT == nil {
		return nil
	}
	return m.RT.Exec(handle, []string{"/bin/sh", "-c", machineKillGuestScript})
}

// machineKillGuestScript keeps PID 1, kthreadd (PID 2) and its children,
// this shell, and its ancestors, then ends like killGuestScript.
const machineKillGuestScript = `ppid() { q=; { while read -r k v r; do [ "$k" = PPid: ] && { q=$v; break; }; done < /proc/$1/status; } 2>/dev/null; }; keep=" 1 2 $$ "; p=$$; while ppid $p; [ -n "$q" ] && [ "$q" -gt 2 ]; do keep="$keep$q "; p=$q; done; l=; for d in /proc/[0-9]*; do p=${d#/proc/}; case "$keep" in *" $p "*) continue;; esac; ppid $p; [ "$q" = 2 ] || l="$l $p"; done; ` + killGuestTail

// MachineBackend runs the operator backend program behind the ADR 0094 D2
// contract. Each operation is one run of the program, by argv, never
// through a shell:
//
//	create                 spec JSON on stdin; prints the handle
//	stop|start|remove H    exit 3 when the backend did not issue H
//	exec H ARGV...         guest stdin and stdout attached; exits with
//	                       ARGV's status; each guest environment value
//	                       NAME=V is RUSUI_GUEST_ENV_NAME=V in the
//	                       backend's environment
//
// The backend's stderr, and exec's guest stderr, go to Log. Exec's stdout
// is the guest stream and never the log.
type MachineBackend struct {
	Path string
	// Timeout bounds every operation except exec. Zero is MachineTimeout.
	Timeout time.Duration
	// Log is the runner log. Nil is os.Stderr.
	Log io.Writer
}

// LookMachineBackend checks that path names an executable regular file.
func LookMachineBackend(path string) (MachineBackend, error) {
	if path == "" {
		return MachineBackend{}, fmt.Errorf("%s is unset", MachineBackendEnv)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return MachineBackend{}, fmt.Errorf("machine backend %s: %w", path, err)
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return MachineBackend{}, fmt.Errorf("machine backend %s is not an executable file", path)
	}
	return MachineBackend{Path: path}, nil
}

// machineSpec is the create input (ADR 0094 D2).
type machineSpec struct {
	Name        string        `json:"name"`
	Image       string        `json:"image"`
	CPUMillis   int           `json:"cpu_millis,omitempty"`
	MemoryBytes int64         `json:"memory_bytes,omitempty"`
	CAFile      string        `json:"ca_file,omitempty"`
	Hosts       []machineHost `json:"hosts"`
}

type machineHost struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

func (b MachineBackend) log() io.Writer {
	if b.Log != nil {
		return b.Log
	}
	return os.Stderr
}

func (b MachineBackend) timeout() time.Duration {
	if b.Timeout > 0 {
		return b.Timeout
	}
	return MachineTimeout
}

// command is one backend run. The program leads its own process group, so
// a kill on deadline or stop also ends what it started.
func (b MachineBackend) command(ctx context.Context, op string, args []string, guestEnv []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, b.Path, append([]string{op}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	cmd.Stderr = b.log()
	env := make([]string, 0, len(guestEnv))
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, machineGuestEnvPrefix) {
			env = append(env, e)
		}
	}
	for _, e := range guestEnv {
		env = append(env, machineGuestEnvPrefix+e)
	}
	cmd.Env = env
	return cmd
}

// lifecycle runs a non-exec operation under the deadline.
func (b MachineBackend) lifecycle(op string, stdin io.Reader, args ...string) ([]byte, error) {
	if b.Path == "" {
		return nil, fmt.Errorf("env: machine backend required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), b.timeout())
	defer cancel()
	cmd := b.command(ctx, op, args, nil)
	cmd.Stdin = stdin
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("env: machine backend %s: no answer within %s", op, b.timeout())
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 3 && op != "create" {
		return nil, fmt.Errorf("env: machine backend %s: %w", op, ErrHandleMismatch)
	}
	if err != nil {
		return nil, fmt.Errorf("env: machine backend %s: %w", op, err)
	}
	return out.Bytes(), nil
}

// CreateAndStart boots a machine for spec, or returns the handle of the
// one already created under its name, and makes its workspace.
func (b MachineBackend) CreateAndStart(spec Spec) (string, error) {
	if spec.Image == "" {
		return "", fmt.Errorf("env: guest image required")
	}
	in := machineSpec{Name: spec.Name, Image: spec.Image, CPUMillis: spec.CPUMillis, MemoryBytes: spec.MemoryBytes, CAFile: spec.CAFile, Hosts: []machineHost{}}
	if in.Name != "" {
		in.Name = "rusui-" + in.Name
	}
	for _, h := range spec.ExtraHosts {
		name, addr, _ := strings.Cut(h, ":")
		in.Hosts = append(in.Hosts, machineHost{Name: name, Address: addr})
	}
	body, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	out, err := b.lifecycle("create", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	handle := strings.TrimSpace(string(out))
	if handle == "" || strings.ContainsFunc(handle, func(r rune) bool { return r <= ' ' }) || strings.HasPrefix(handle, "-") {
		return "", fmt.Errorf("env: machine backend create printed no single handle")
	}
	if err := b.run(handle, []string{"mkdir", "-p", WorkspaceDir}, nil, nil, io.Discard); err != nil {
		_ = b.Remove(handle)
		return "", err
	}
	return handle, nil
}

func (b MachineBackend) Stop(handle string) error {
	_, err := b.lifecycle("stop", nil, handle)
	return err
}

func (b MachineBackend) Start(handle string) error {
	_, err := b.lifecycle("start", nil, handle)
	return err
}

func (b MachineBackend) Remove(handle string) error {
	if handle == "" {
		return nil
	}
	_, err := b.lifecycle("remove", nil, handle)
	return err
}

// inWorkspace runs argv from the guest workspace, as docker exec -w does.
func inWorkspace(argv []string) []string {
	return append([]string{"/bin/sh", "-c", `cd ` + WorkspaceDir + ` && exec "$@"`, "sh"}, argv...)
}

// run execs argv in the guest to completion. Stderr goes to the log
// unless stdout is also given for it.
func (b MachineBackend) run(handle string, argv []string, env []string, stdin io.Reader, stdout io.Writer) error {
	if handle == "" {
		return fmt.Errorf("env: empty handle")
	}
	cmd := b.command(context.Background(), "exec", append([]string{handle}, argv...), env)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("env: machine exec: %w", err)
	}
	return nil
}

func (b MachineBackend) HasFile(handle, path string) bool {
	return b.run(handle, []string{"test", "-f", workspacePath(path)}, nil, nil, io.Discard) == nil
}

func (b MachineBackend) ReadFile(handle, path string) ([]byte, error) {
	var out bytes.Buffer
	err := b.run(handle, []string{"cat", workspacePath(path)}, nil, nil, &out)
	return out.Bytes(), err
}

func (b MachineBackend) Exec(handle string, cmd []string) error {
	return b.run(handle, inWorkspace(cmd), nil, nil, io.Discard)
}

// ExecOutput is Exec that returns the last CaptureLimit bytes of combined
// stdout and stderr.
func (b MachineBackend) ExecOutput(handle string, cmd []string) ([]byte, bool, error) {
	return b.combined(handle, inWorkspace(cmd), nil)
}

// ExecScript runs a plane hook as stdin to /bin/sh in the workspace.
func (b MachineBackend) ExecScript(handle, script string) ([]byte, bool, error) {
	return b.combined(handle, inWorkspace([]string{"/bin/sh"}), strings.NewReader(script))
}

func (b MachineBackend) combined(handle string, argv []string, stdin io.Reader) ([]byte, bool, error) {
	if handle == "" {
		return nil, false, fmt.Errorf("env: empty handle")
	}
	buf := &tailBuffer{limit: CaptureLimit}
	cmd := b.command(context.Background(), "exec", append([]string{handle}, argv...), nil)
	cmd.Stdin = stdin
	// One writer for both streams keeps a single copy goroutine.
	cmd.Stdout = buf
	cmd.Stderr = buf
	err := cmd.Run()
	out, truncated := buf.result()
	if err != nil {
		err = fmt.Errorf("env: machine exec: %w", err)
	}
	return out, truncated, err
}

// ExecStdio starts argv in the guest workspace with stdin and stdout
// attached. It has no deadline; stop ends it.
func (b MachineBackend) ExecStdio(handle string, argv, env []string) (io.WriteCloser, io.ReadCloser, func(), error) {
	if handle == "" {
		return nil, nil, nil, fmt.Errorf("env: empty handle")
	}
	cmd := b.command(context.Background(), "exec", append([]string{handle}, inWorkspace(argv)...), env)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, nil, err
	}
	stop := func() {
		_ = stdin.Close()
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}
	return stdin, stdout, stop, nil
}

// PlaceTree streams srcDir into the guest workspace as a tar on exec's
// stdin. Symlinks stay links.
func (b MachineBackend) PlaceTree(handle, srcDir string) error {
	if handle == "" || srcDir == "" {
		return fmt.Errorf("env: place tree requires handle and src")
	}
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(writeTar(srcDir, pw)) }()
	err := b.run(handle, []string{"tar", "-x", "-f", "-", "-C", WorkspaceDir}, nil, pr, io.Discard)
	_ = pr.Close()
	return err
}

// CaptureTree copies the guest workspace, .git included, into destDir.
// Members are written through an os.Root, so a guest tar cannot place
// anything outside destDir.
func (b MachineBackend) CaptureTree(handle, destDir string) error {
	if handle == "" || destDir == "" {
		return fmt.Errorf("env: capture tree requires handle and dest")
	}
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := readTar(destDir, pr)
		_, _ = io.Copy(io.Discard, pr)
		done <- err
	}()
	err := b.run(handle, []string{"tar", "-c", "-f", "-", "-C", WorkspaceDir, "."}, nil, nil, pw)
	_ = pw.Close()
	return errors.Join(err, <-done)
}

func (b MachineBackend) PutSecret(handle, id, value string) error {
	if !validSecretFileID(id) {
		return fmt.Errorf("env: invalid secret id")
	}
	// The value is stdin, never argv.
	script := `mkdir -p "$1" && cat > "$1/$2" && chmod 400 "$1/$2"`
	if err := b.run(handle, []string{"/bin/sh", "-c", script, "sh", SecretDir, id}, nil, strings.NewReader(value), io.Discard); err != nil {
		return fmt.Errorf("env: inject secret: %w", err)
	}
	return nil
}

func (b MachineBackend) DeleteSecrets(handle string) error {
	if handle == "" {
		return nil
	}
	return b.run(handle, []string{"rm", "-rf", SecretDir}, nil, nil, io.Discard)
}

// writeTar writes dir's regular files, directories, and symlinks, owned by
// the guest's root.
func writeTar(dir string, w io.Writer) error {
	tw := tar.NewWriter(w)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || rel == "." {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		if info.Mode()&fs.ModeSymlink != 0 {
			if link, err = os.Readlink(p); err != nil {
				return err
			}
		} else if !info.Mode().IsRegular() && !info.IsDir() {
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		_, err = io.Copy(tw, f)
		return errors.Join(err, f.Close())
	})
	return errors.Join(err, tw.Close())
}

// readTar extracts directories, regular files, and symlinks into dir.
// Other member types are skipped.
func readTar(dir string, r io.Reader) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(filepath.FromSlash(hdr.Name))
		if name == "." {
			continue
		}
		mode := fs.FileMode(hdr.Mode).Perm()
		switch hdr.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o700)
		case tar.TypeReg:
			err = extractFile(root, name, mode, tr)
		case tar.TypeSymlink:
			if err = root.MkdirAll(filepath.Dir(name), 0o700); err == nil {
				err = root.Symlink(hdr.Linkname, name)
			}
		}
		if err != nil {
			return fmt.Errorf("env: capture %s: %w", hdr.Name, err)
		}
	}
}

func extractFile(root *os.Root, name string, mode fs.FileMode, r io.Reader) error {
	if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode|0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Close())
}
