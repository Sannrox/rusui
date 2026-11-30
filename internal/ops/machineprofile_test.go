package ops

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sannrox/rusui/internal/env"
)

// The check runs against the fake backend: a guest is a host directory
// and its node is confined to loopback. Each fault breaks one D4
// property and must make the check not ready with its own reason, and no
// throwaway machine may survive any run.
func TestCheckMachineProfileVerifiesEachProperty(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is required to run the guest probes on the fake backend")
	}
	caFile, planeURL := machinePlane(t)
	for _, tc := range []struct {
		name   string
		faults env.FakeMachineFaults
		noPID1 bool
		status string
		want   string
	}{
		{name: "verified", status: StatusReady, want: "no network but loopback"},
		{name: "network device", faults: env.FakeMachineFaults{NetDevice: true}, status: StatusMisconfigured, want: "guest has a network device"},
		{name: "missing CA", faults: env.FakeMachineFaults{NoCA: true}, status: StatusMisconfigured, want: "plane CA is missing"},
		{name: "host kernel", faults: env.FakeMachineFaults{HostProc: "@proc"}, status: StatusMisconfigured, want: "visible on the host"},
		{name: "proc hides PID 1", noPID1: true, status: StatusMisconfigured, want: "hides PID 1"},
		{name: "stop fails", faults: env.FakeMachineFaults{FailStop: true}, status: StatusUnavailable, want: "stop failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := env.NewFakeMachineBackend(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			proc := hostProc(t, !tc.noPID1)
			if tc.faults.HostProc != "" {
				tc.faults.HostProc = proc
			}
			if err := f.SetFaults(tc.faults); err != nil {
				t.Fatal(err)
			}
			b := env.MachineBackend{Path: f.Path, Timeout: 30 * time.Second, Log: io.Discard}
			c := CheckMachineProfile(MachineProbe{Driver: env.NewMachine(b, "rusui-guest:test", caFile, ""), PlaneURL: planeURL, HostProc: proc})
			if c.Name != MachineProfileName || !c.Blocker || c.Status != tc.status || !strings.Contains(c.Detail, tc.want) {
				t.Fatalf("check %+v, want %s containing %q", c, tc.status, tc.want)
			}
			if c.Backend != f.Path || !strings.HasPrefix(c.Digest, "sha256:") {
				t.Fatalf("backend %q digest %q", c.Backend, c.Digest)
			}
			created := 0
			for _, call := range f.Calls() {
				if call[0] == "create" {
					created++
				}
			}
			left, _ := os.ReadDir(filepath.Join(f.Dir, "m"))
			if created != 2 || len(left) != 0 {
				t.Fatalf("created %d machines, %d left", created, len(left))
			}
		})
	}
}

// hostProc is a host process table with an init and another user's
// process, and the host boot id.
func hostProc(t *testing.T, pid1 bool) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if pid1 {
		write("1/cmdline", "/sbin/init\x00")
		write("1/status", "Name:\tinit\nUid:\t0\t0\t0\t0\n")
	}
	other := strconv.Itoa(os.Getuid() + 1)
	write("4242/cmdline", "/usr/bin/daemon\x00")
	write("4242/status", "Name:\tdaemon\nUid:\t"+other+"\t"+other+"\t"+other+"\t"+other+"\n")
	write("sys/kernel/random/boot_id", "00000000-0000-4000-8000-000000000000\n")
	return dir
}

// machinePlane serves /healthz over TLS for the plane host name, signed
// by a CA written to a file.
func machinePlane(t *testing.T) (caFile, planeURL string) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{env.PlaneHost}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			_, _ = io.WriteString(w, "ok\n")
			return
		}
		http.NotFound(w, r)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	caFile = filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return caFile, srv.URL
}
