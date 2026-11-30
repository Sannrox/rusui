package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sannrox/rusui/internal/env"
	"github.com/sannrox/rusui/internal/ops"
)

func TestReadyzAndBoundedRunSession(t *testing.T) {
	t.Parallel()
	e, _, _ := eventEnv(t)
	dir := t.TempDir()
	pol := filepath.Join(dir, "policy.yaml")
	b, err := os.ReadFile(filepath.Join("..", "..", "policy.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	// Bind the fixture project used by eventEnv (test / example/test-repo).
	b = []byte(strings.ReplaceAll(string(b), "Sannrox/rusui", "example/test-repo"))
	if err := os.WriteFile(pol, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cert := filepath.Join(dir, "c")
	key := filepath.Join(dir, "k")
	ca := filepath.Join(dir, "ca")
	for _, p := range []string{cert, key, ca} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	getenv := func(k string) string {
		switch k {
		case "RUSUI_GUEST_IMAGE":
			return "rusui-guest:test"
		case "RUSUI_TLS_CERT":
			return cert
		case "RUSUI_TLS_KEY":
			return key
		case "RUSUI_PLANE_CA":
			return ca
		case "RUSUI_WORKER_SECRET":
			return "wsec"
		default:
			return ""
		}
	}
	srv := &Server{
		Eng: e, WorkerSec: "wsec", PolicyPath: pol, Addr: "127.0.0.1:8080",
		DiagnoseLookRuntime: func() (env.Runtime, error) { return env.DockerCLI{Bin: "docker"}, nil },
		DiagnoseEnv:         getenv,
	}
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	srv.DiagnosePlaneURL = hs.URL
	srv.DiagnoseHTTP = hs.Client()

	res, err := http.Get(hs.URL + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("readyz %d %s", res.StatusCode, body)
	}
	var rep ops.Report
	if err := json.Unmarshal(body, &rep); err != nil || !rep.Ready {
		t.Fatalf("report %s %v", body, err)
	}
	if strings.Contains(string(body), "wsec") {
		t.Fatal("secret leaked")
	}

	req, err := http.NewRequest("POST", hs.URL+"/projects/test/sessions", strings.NewReader(`{"kind":"run","prompt":"hello topology"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer wsec")
	req.Header.Set("Content-Type", "application/json")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("session %d %s", res.StatusCode, body)
	}
	if !strings.Contains(string(body), `"session_id"`) {
		t.Fatalf("session body %s", body)
	}

	// Ready means able to work: once the store cannot answer, /readyz fails.
	if c := readyzStore(t, hs.URL); c.Status != ops.StatusReady {
		t.Fatalf("store check before close %+v", c)
	}
	if err := e.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if c := readyzStore(t, hs.URL); c.Status != ops.StatusUnavailable || !c.Blocker {
		t.Fatalf("store check after close %+v", c)
	}
}

// readyzStore fetches /readyz, checks that ready matches the status code,
// and returns the store check.
func readyzStore(t *testing.T, base string) ops.Check {
	t.Helper()
	res, err := http.Get(base + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var rep ops.Report
	if err := json.NewDecoder(res.Body).Decode(&rep); err != nil {
		t.Fatal(err)
	}
	if rep.Ready != (res.StatusCode == http.StatusOK) {
		t.Fatalf("ready %v with status %d", rep.Ready, res.StatusCode)
	}
	for _, c := range rep.Checks {
		if c.Name == "store" {
			return c
		}
	}
	t.Fatalf("no store check in %+v", rep.Checks)
	return ops.Check{}
}

func TestReadyzUnavailableWhenPlaneDown(t *testing.T) {
	t.Parallel()
	e, _, _ := eventEnv(t)
	srv := &Server{
		Eng: e, PolicyPath: filepath.Join(t.TempDir(), "missing.yaml"),
		DiagnoseLookRuntime: func() (env.Runtime, error) { return nil, fmt.Errorf("none") },
		DiagnoseEnv:         func(string) string { return "" },
		DiagnosePlaneURL:    "http://127.0.0.1:1",
	}
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	res, err := http.Get(hs.URL + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("code %d", res.StatusCode)
	}
}

// A machine runner without a container CLI is ready only while its
// machine_profile check passes; /readyz names the backend and its digest.
// A container runner has no such check.
func TestReadyzReportsMachineProfile(t *testing.T) {
	t.Parallel()
	e, _, _ := eventEnv(t)
	dir := t.TempDir()
	pol := filepath.Join(dir, "policy.yaml")
	b, err := os.ReadFile(filepath.Join("..", "..", "policy.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pol, b, 0o600); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{env.ProfileEnv: env.KindMachine, "RUSUI_GUEST_IMAGE": "rusui-guest:test"}
	for _, k := range []string{"RUSUI_TLS_CERT", "RUSUI_TLS_KEY", "RUSUI_PLANE_CA"} {
		vars[k] = filepath.Join(dir, k)
		if err := os.WriteFile(vars[k], []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	serve := func(profile *ops.MachineProfile, getenv func(string) string, look func() (env.Runtime, error)) string {
		srv := &Server{Eng: e, PolicyPath: pol, Addr: "127.0.0.1:8080", DiagnoseLookRuntime: look, DiagnoseEnv: getenv, MachineProfile: profile}
		hs := httptest.NewServer(srv.Handler())
		t.Cleanup(hs.Close)
		return hs.URL
	}
	get := func(base string) (int, ops.Report) {
		t.Helper()
		res, err := http.Get(base + "/readyz")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		var rep ops.Report
		if err := json.NewDecoder(res.Body).Decode(&rep); err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, rep
	}
	machineCheck := func(rep ops.Report) (ops.Check, bool) {
		for _, c := range rep.Checks {
			if c.Name == ops.MachineProfileName {
				return c, true
			}
		}
		return ops.Check{}, false
	}

	profile := ops.NewMachineProfile("/opt/backend", "")
	machine := serve(profile, func(k string) string { return vars[k] }, func() (env.Runtime, error) { return nil, fmt.Errorf("no container CLI") })
	failed := ops.Check{Name: ops.MachineProfileName, Blocker: true, Status: ops.StatusMisconfigured, Detail: "guest has a network device", Backend: "/opt/backend", Digest: "sha256:abc"}
	profile.Record(failed)
	code, rep := get(machine)
	if c, ok := machineCheck(rep); code != http.StatusServiceUnavailable || rep.Ready || !ok || c != failed {
		t.Fatalf("failing check: %d %+v", code, rep)
	}

	passed := failed
	passed.Status, passed.Detail = ops.StatusReady, "verified"
	profile.Record(passed)
	if code, rep := get(machine); code != http.StatusOK || !rep.Ready {
		t.Fatalf("passing check: %d %+v", code, rep)
	}

	container := serve(nil, func(k string) string {
		if k == env.ProfileEnv {
			return ""
		}
		return vars[k]
	}, func() (env.Runtime, error) { return env.DockerCLI{Bin: "docker"}, nil })
	if code, rep := get(container); code != http.StatusOK || !rep.Ready {
		t.Fatalf("container runner: %d %+v", code, rep)
	} else if _, ok := machineCheck(rep); ok {
		t.Fatalf("container runner reports %s", ops.MachineProfileName)
	}
}
