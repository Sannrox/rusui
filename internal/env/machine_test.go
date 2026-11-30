package env

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func fakeMachine(t *testing.T) (Machine, FakeMachineBackend, *bytes.Buffer) {
	t.Helper()
	f, err := NewFakeMachineBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := &bytes.Buffer{}
	m := NewMachine(MachineBackend{Path: f.Path, Log: log}, "guest:test", "/etc/rusui/ca.pem", "plane")
	return m, f, log
}

func lastCall(f FakeMachineBackend) []string {
	calls := f.Calls()
	return calls[len(calls)-1]
}

func TestMachineLifecycleRunsBackendOperations(t *testing.T) {
	m, f, _ := fakeMachine(t)
	if m.Kind() != KindMachine {
		t.Fatalf("kind %q", m.Kind())
	}
	h, err := m.CreateSpec(Spec{Name: "s1", CPUMillis: 500, MemoryBytes: 256 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if h != "fake-rusui-plane-s1" {
		t.Fatalf("handle %q", h)
	}
	create := f.Calls()[0]
	if create[0] != "create" || len(create) != 2 {
		t.Fatalf("create call %q", create)
	}
	var spec machineSpec
	if err := json.Unmarshal([]byte(create[1]), &spec); err != nil {
		t.Fatal(err)
	}
	want := machineSpec{Name: "rusui-plane-s1", Image: "guest:test", CPUMillis: 500, MemoryBytes: 256 << 20, CAFile: "/etc/rusui/ca.pem", Hosts: []machineHost{
		{PlaneHost, GuestPlaneIP}, {"github.com", GuestGitHubIP}, {"api.github.com", GuestGitHubAPIIP},
	}}
	if !slices.Equal(spec.Hosts, want.Hosts) || spec.Name != want.Name || spec.Image != want.Image || spec.CPUMillis != want.CPUMillis || spec.MemoryBytes != want.MemoryBytes || spec.CAFile != want.CAFile {
		t.Fatalf("spec %+v", spec)
	}
	for _, step := range []struct {
		do func(string) error
		op string
	}{{m.Sleep, "stop"}, {m.Sleep, "stop"}, {m.Wake, "start"}, {m.Destroy, "remove"}, {m.Destroy, "remove"}} {
		if err := step.do(h); err != nil {
			t.Fatalf("%s: %v", step.op, err)
		}
		if got := lastCall(f); !slices.Equal(got, []string{step.op, h}) {
			t.Fatalf("call %q, want %s %s", got, step.op, h)
		}
	}
	if _, err := os.Stat(filepath.Dir(f.Root(h))); !os.IsNotExist(err) {
		t.Fatalf("machine kept after remove: %v", err)
	}
}

func TestMachineCreateOfExistingNameReturnsItsHandle(t *testing.T) {
	m, f, _ := fakeMachine(t)
	first, err := m.Create("s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.Root(first), "workspace", "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := m.Create("s1")
	if err != nil || again != first {
		t.Fatalf("second create %q %v, want %q", again, err, first)
	}
	if !m.RT.HasFile(again, "keep") {
		t.Fatal("second create replaced the machine")
	}
}

func TestMachineHandleMismatchIsTyped(t *testing.T) {
	m, _, _ := fakeMachine(t)
	for name, do := range map[string]func(string) error{"stop": m.Sleep, "start": m.Wake, "remove": m.Destroy} {
		if err := do("other-backend-1"); !errors.Is(err, ErrHandleMismatch) {
			t.Fatalf("%s of a foreign handle: %v", name, err)
		}
	}
	// A handle of the right shape the backend no longer has is an ordinary failure.
	if err := m.Wake("fake-gone"); err == nil || errors.Is(err, ErrHandleMismatch) {
		t.Fatalf("start of a missing machine: %v", err)
	}
	h, err := m.Create("s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RT.Exec(h, []string{"/bin/sh", "-c", "exit 3"}); err == nil || errors.Is(err, ErrHandleMismatch) {
		t.Fatalf("exec status 3: %v", err)
	}
}

func TestMachineLifecycleDeadlineKillsBackend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backend")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nsleep 30 &\nwait\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	b := MachineBackend{Path: path, Timeout: 50 * time.Millisecond, Log: io.Discard}
	start := time.Now()
	err := b.Stop("fake-1")
	if err == nil || !strings.Contains(err.Error(), "no answer within") {
		t.Fatalf("stop past deadline: %v", err)
	}
	if took := time.Since(start); took > 900*time.Millisecond {
		t.Fatalf("deadline took %s", took)
	}
}

func TestMachineExecStdioStreamsGuestOutputOnly(t *testing.T) {
	m, f, log := fakeMachine(t)
	h, err := m.Create("s1")
	if err != nil {
		t.Fatal(err)
	}
	argv := []string{"/bin/sh", "-c", `cat; printf '%s\n' "$GREETING"; echo guest-diag >&2`}
	stdin, stdout, stop, err := m.ExecStdio(h, argv, []string{"GREETING=hi there"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(stdin, "from plane\n"); err != nil {
		t.Fatal(err)
	}
	_ = stdin.Close()
	out, err := io.ReadAll(stdout)
	stop()
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "from plane\nhi there\n" {
		t.Fatalf("stream %q", out)
	}
	if !strings.Contains(log.String(), "guest-diag") {
		t.Fatalf("guest stderr not in the log: %q", log.String())
	}
	call := lastCall(f)
	if call[0] != "exec" || call[1] != h || !slices.Equal(call[len(call)-len(argv):], argv) {
		t.Fatalf("exec call %q", call)
	}
	if slices.ContainsFunc(call, func(a string) bool { return strings.Contains(a, "hi there") }) {
		t.Fatalf("guest env value on argv: %q", call)
	}
}

func TestMachineGuestOperationsRideExec(t *testing.T) {
	m, f, _ := fakeMachine(t)
	h, err := m.Create("s1")
	if err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	files := map[string]string{
		"README.md":    "hello\n",
		"sub/deep.txt": "deep\n",
		SetupPath:      "echo prepared > made-by-setup\n",
		ResumePath:     "echo resumed\n",
	}
	for rel, body := range files {
		p := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("sub/deep.txt", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	if err := m.PlaceTree(h, src); err != nil {
		t.Fatal(err)
	}
	setup, err := m.Setup(h, "hash")
	if err != nil || !setup.Ran {
		t.Fatalf("setup %+v %v", setup, err)
	}
	resume, err := m.Resume(h)
	if err != nil || !resume.Ran || string(resume.Output) != "resumed\n" {
		t.Fatalf("resume %+v %v", resume, err)
	}
	dest := t.TempDir()
	if err := m.CaptureTree(h, dest); err != nil {
		t.Fatal(err)
	}
	files["made-by-setup"] = "prepared\n"
	for rel, body := range files {
		got, err := os.ReadFile(filepath.Join(dest, rel))
		if err != nil || string(got) != body {
			t.Fatalf("captured %s = %q %v", rel, got, err)
		}
	}
	if link, err := os.Readlink(filepath.Join(dest, "link")); err != nil || link != "sub/deep.txt" {
		t.Fatalf("captured link %q %v", link, err)
	}

	if err := m.PutSecret(h, "api_key", "s3cret"); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(f.Root(h), "run", "rusui", "secrets", "api_key")
	if got, err := os.ReadFile(secret); err != nil || string(got) != "s3cret" {
		t.Fatalf("secret %q %v", got, err)
	}
	if err := m.DeleteSecrets(h); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(secret); !os.IsNotExist(err) {
		t.Fatalf("secret kept: %v", err)
	}
	if err := m.KillGuest(h); err != nil {
		t.Fatal(err)
	}
	if call := lastCall(f); call[0] != "exec" || !strings.Contains(strings.Join(call, " "), "PPid:") {
		t.Fatalf("kill guest call %q", call)
	}
	for _, call := range f.Calls()[1:] {
		if call[0] != "exec" || call[1] != h {
			t.Fatalf("guest operation outside exec: %q", call)
		}
		if slices.ContainsFunc(call, func(a string) bool {
			return strings.Contains(a, src) || strings.Contains(a, dest) || strings.Contains(a, "s3cret")
		}) {
			t.Fatalf("host path or secret on the backend argv: %q", call)
		}
	}
}
