package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sannrox/rusui/internal/env"
	"github.com/sannrox/rusui/internal/store"
)

// A machine environment's handle is a backend handle, never a host path.
// Every surface that branches on the container driver refuses it by
// profile instead of reading the host or calling the backend.
func TestMachineEnvironmentSurfacesRefuseByProfile(t *testing.T) {
	s, hs, e := consoleEnv(t)
	// A backend that cannot run: any call to it would surface a raw error.
	e.Container = env.NewMachine(env.MachineBackend{Path: filepath.Join(t.TempDir(), "absent")}, "guest:test", "", "")
	sid, err := e.StartRun("test", "machine", "")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := store.GetSession(e.Store, sid)
	if err != nil {
		t.Fatal(err)
	}
	envRow, err := store.GetEnvironment(e.Store, sess.EnvironmentID)
	if err != nil {
		t.Fatal(err)
	}
	// The handle names a real host directory, so a host-side read of the
	// wrong path would show this file.
	hostDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(hostDir, "note.txt"), []byte("HOST-SIDE-BYTES"), 0o600); err != nil {
		t.Fatal(err)
	}
	envRow.Driver, envRow.Handle, envRow.State = env.KindMachine, hostDir, store.EnvReady
	if err := store.UpdateEnvironment(e.Store, *envRow); err != nil {
		t.Fatal(err)
	}

	c := operatorClient(t, hs)
	res, err := c.Get(hs.URL + "/console/sessions/" + itoa64(sid) + "/terminal")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	csrf := csrfFrom(string(page))
	base := "/sessions/" + itoa64(sid)
	console := "/console/sessions/" + itoa64(sid)

	upload := func() (io.Reader, string) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		fw, _ := mw.CreateFormFile("file", "new.txt")
		_, _ = fw.Write([]byte("x"))
		_ = mw.Close()
		return &b, mw.FormDataContentType()
	}
	for _, tc := range []struct {
		name, method, path string
		cookie             bool
		body               func() (io.Reader, string)
		field              string // a JSON field that carries the refusal
	}{
		{name: "workspace list", method: "GET", path: base + "/workspace"},
		{name: "file read", method: "GET", path: base + "/workspace?path=note.txt"},
		{name: "upload", method: "POST", path: base + "/workspace?path=new.txt", body: upload},
		{name: "export", method: "GET", path: base + "/workspace/export"},
		{name: "patch", method: "GET", path: base + "/read", field: "diff_state"},
		{name: "preview and port forward", method: "POST", path: base + "/preview", body: func() (io.Reader, string) {
			return strings.NewReader(`{"port":3000}`), "application/json"
		}},
		{name: "preview of a service", method: "POST", path: base + "/preview", body: func() (io.Reader, string) {
			return strings.NewReader(`{"service":"web"}`), "application/json"
		}},
		{name: "console files", method: "GET", path: console, cookie: true},
		{name: "console file read", method: "GET", path: console + "/files?path=note.txt", cookie: true},
		{name: "console exec and terminal", method: "POST", path: console + "/terminal/lease", cookie: true, body: func() (io.Reader, string) {
			return strings.NewReader(url.Values{"csrf": {csrf}}.Encode()), "application/x-www-form-urlencoded"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body io.Reader
			ctype := ""
			if tc.body != nil {
				body, ctype = tc.body()
			}
			req, err := http.NewRequest(tc.method, hs.URL+tc.path, body)
			if err != nil {
				t.Fatal(err)
			}
			if ctype != "" {
				req.Header.Set("Content-Type", ctype)
			}
			client := http.DefaultClient
			if tc.cookie {
				client = c
			} else {
				req.Header.Set("Authorization", "Bearer "+s.OperatorTok)
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(res.Body)
			_ = res.Body.Close()
			got := string(b)
			if tc.field != "" {
				var out map[string]any
				if err := json.Unmarshal(b, &out); err != nil {
					t.Fatalf("%d %s", res.StatusCode, b)
				}
				got, _ = out[tc.field].(string)
			} else if !tc.cookie && res.StatusCode != http.StatusConflict {
				t.Fatalf("status %d %s", res.StatusCode, b)
			}
			if !strings.Contains(got, "machine isolation profile") {
				t.Fatalf("no profile refusal: %d %s", res.StatusCode, b)
			}
			if strings.Contains(string(b), "HOST-SIDE-BYTES") || strings.Contains(string(b), "absent") {
				t.Fatalf("host read or raw backend error: %s", b)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(hostDir, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("upload wrote to the host: %v", err)
	}
}
