package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	envpkg "github.com/sannrox/rusui/internal/env"
)

// A machine runner whose backend is unusable configures no guest driver
// and names why; it never substitutes another profile.
func TestMachineDriverRefusesUnusableBackend(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ok := filepath.Join(dir, "backend")
	if err := os.WriteFile(ok, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, backend, want string }{
		{"unset", "", "RUSUI_MACHINE_BACKEND is unset"},
		{"missing", filepath.Join(dir, "missing"), "no such file"},
		{"not executable", plain, "not an executable file"},
		{"directory", dir, "not an executable file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vars := map[string]string{"RUSUI_TLS_CERT": "c", "RUSUI_TLS_KEY": "k", envpkg.MachineBackendEnv: tc.backend}
			m, reason := machineDriver(func(k string) string { return vars[k] }, "", "plane")
			if !strings.Contains(reason, tc.want) || m.RT != nil {
				t.Fatalf("reason %q driver %+v", reason, m)
			}
		})
	}
	vars := map[string]string{"RUSUI_TLS_CERT": "c", "RUSUI_TLS_KEY": "k", envpkg.MachineBackendEnv: ok}
	m, reason := machineDriver(func(k string) string { return vars[k] }, "", "plane")
	if reason != "" || m.Kind() != envpkg.KindMachine {
		t.Fatalf("usable backend: %q %+v", reason, m)
	}
}
