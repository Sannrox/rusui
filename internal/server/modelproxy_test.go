package server

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sannrox/rusui/internal/clock"
	"github.com/sannrox/rusui/internal/engine"
	"github.com/sannrox/rusui/internal/policy"
)

func TestModelProxySwapsTurnToken(t *testing.T) {
	t.Parallel()
	var sawAuth, sawPath string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		sawPath = r.URL.Path
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(up.Close)
	origin, err := url.Parse(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	e, _, tok := leasedTurn(t)
	hs := httptest.NewServer((&Server{Eng: e, ModelKey: "plane-secret", ModelOrigin: origin}).Handler())
	t.Cleanup(hs.Close)

	req, err := http.NewRequest("POST", hs.URL+"/model-proxy/v1/chat/completions", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("code %d %s", resp.StatusCode, body)
	}
	if sawAuth != "Bearer plane-secret" {
		t.Fatalf("upstream auth %q", sawAuth)
	}
	if strings.Contains(sawAuth, tok) {
		t.Fatal("turn token leaked")
	}
	if sawPath != "/v1/chat/completions" {
		t.Fatalf("path %q", sawPath)
	}
}

func TestModelProxyRejectsBadTokenAndMissingUpstream(t *testing.T) {
	t.Parallel()
	e, _, tok := leasedTurn(t)
	origin, _ := url.Parse("http://127.0.0.1:1")
	hs := httptest.NewServer((&Server{Eng: e, ModelKey: "k", ModelOrigin: origin}).Handler())
	t.Cleanup(hs.Close)
	req, _ := http.NewRequest("POST", hs.URL+"/model-proxy/v1/x", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer deadbeef")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("code %d", resp.StatusCode)
	}
	// A provider key alone does not reach a provider default.
	hs2 := httptest.NewServer((&Server{Eng: e, ModelKey: "k"}).Handler())
	t.Cleanup(hs2.Close)
	req, _ = http.NewRequest("POST", hs2.URL+"/model-proxy/v1/x", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("code %d", resp.StatusCode)
	}
}

func TestModelProxyRefusingGatewayDoesNotComplete(t *testing.T) {
	t.Parallel()
	var sawAuth string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		http.Error(w, "denied", http.StatusForbidden)
	}))
	t.Cleanup(up.Close)
	origin, err := url.Parse(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	e, _, tok := leasedTurn(t)
	hs := httptest.NewServer((&Server{Eng: e, ModelKey: "gateway-key", ModelOrigin: origin}).Handler())
	t.Cleanup(hs.Close)
	req, err := http.NewRequest("POST", hs.URL+"/model-proxy/v1/chat/completions", strings.NewReader(`{"messages":[{"role":"user","content":"ping"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("gateway refusal became %d %s", resp.StatusCode, body)
	}
	if sawAuth != "Bearer gateway-key" {
		t.Fatalf("upstream auth %q", sawAuth)
	}
}

func TestModelProxyRejectsRunnerTurnToken(t *testing.T) {
	t.Parallel()
	e, clk, _ := eventEnv(t)
	now := clk.T.UTC().Format(time.RFC3339Nano)
	var sid int64
	if err := e.Store.DB.QueryRow(`INSERT INTO sessions (environment_id, kind, repo, item, item_kind, state, created_at) VALUES (1,'review','example/test-repo',9,'issue','open',?) RETURNING id`, now).Scan(&sid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.DB.Exec(`INSERT INTO turns (session_id, lane, state) VALUES (?, 'review', 'leased')`, sid); err != nil {
		t.Fatal(err)
	}
	var turnID int64
	if err := e.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id=?`, sid).Scan(&turnID); err != nil {
		t.Fatal(err)
	}
	sec, err := issueTurnSecrets(e.Store, turnID, 1, clk.T)
	if err != nil {
		t.Fatal(err)
	}
	origin, _ := url.Parse("http://127.0.0.1:1")
	hs := httptest.NewServer((&Server{Eng: e, ModelKey: "k", ModelOrigin: origin}).Handler())
	t.Cleanup(hs.Close)
	req, _ := http.NewRequest("POST", hs.URL+"/model-proxy/v1/x", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+sec.Runner)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("runner token on model proxy %d", resp.StatusCode)
	}
}

func TestModelProxyRejectsPrepareExpiredAndRequiresTLS(t *testing.T) {
	t.Parallel()
	e, clk, tok := leasedTurn(t)
	origin, _ := url.Parse("http://127.0.0.1:1")
	hs := httptest.NewServer((&Server{Eng: e, ModelKey: "k", ModelOrigin: origin, GuestHTTPSOnly: true}).Handler())
	t.Cleanup(hs.Close)

	prep, _, err := e.IssuePrepareGrant("example/test-repo")
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", hs.URL+"/model-proxy/v1/x", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+prep)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("prepare %d", resp.StatusCode)
	}

	req = httptest.NewRequest("POST", "/model-proxy/v1/x", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.RemoteAddr = "172.17.0.2:9"
	rr := httptest.NewRecorder()
	(&Server{Eng: e, ModelKey: "k", ModelOrigin: origin, GuestHTTPSOnly: true}).Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("http guest %d", rr.Code)
	}

	clk.Advance(engine.GrantTTL + time.Second)
	req, _ = http.NewRequest("POST", hs.URL+"/model-proxy/v1/x", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired %d", resp.StatusCode)
	}
}

func TestModelProxyTLSIdentity(t *testing.T) {
	t.Parallel()
	var sawAuth bool
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization") != ""
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(up.Close)
	origin, _ := url.Parse(up.URL)
	e, _, tok := leasedTurn(t)
	hs := httptest.NewTLSServer((&Server{Eng: e, ModelKey: "plane-secret", ModelOrigin: origin, GuestHTTPSOnly: true}).Handler())
	t.Cleanup(hs.Close)

	req, _ := http.NewRequest("POST", hs.URL+"/model-proxy/v1/chat/completions", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := hs.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !sawAuth {
		t.Fatalf("trusted tls %d saw=%v", resp.StatusCode, sawAuth)
	}

	untrusted := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: x509.NewCertPool()}}}
	req, _ = http.NewRequest("POST", hs.URL+"/model-proxy/v1/chat/completions", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	if _, err := untrusted.Do(req); err == nil {
		t.Fatal("untrusted endpoint accepted grant")
	}
}

func leasedTurn(t *testing.T) (*engine.Engine, *clock.Fake, string) {
	t.Helper()
	e, clk, _ := eventEnv(t)
	now := clk.T.UTC().Format(time.RFC3339Nano)
	var sid int64
	if err := e.Store.DB.QueryRow(`INSERT INTO sessions (environment_id, kind, repo, item, item_kind, state, created_at) VALUES (1,'review','example/test-repo',8,'issue','open',?) RETURNING id`, now).Scan(&sid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.DB.Exec(`INSERT INTO turns (session_id, lane, state) VALUES (?, 'review', 'leased')`, sid); err != nil {
		t.Fatal(err)
	}
	var turnID int64
	if err := e.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id=?`, sid).Scan(&turnID); err != nil {
		t.Fatal(err)
	}
	sec, err := issueTurnSecrets(e.Store, turnID, 1, clk.T)
	if err != nil {
		t.Fatal(err)
	}
	return e, clk, sec.Guest
}

// upstreamSaw proxies one guest request through a plane configured with srv
// and returns the headers the upstream received.
func upstreamSaw(t *testing.T, srv *Server, guestHeaders map[string]string) http.Header {
	t.Helper()
	var saw http.Header
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		saw = r.Header.Clone()
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(up.Close)
	origin, err := url.Parse(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	e, _, tok := leasedTurn(t)
	srv.Eng = e
	srv.ModelOrigin = origin
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	req, err := http.NewRequest("POST", hs.URL+"/model-proxy/v1/messages", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	for k, v := range guestHeaders {
		req.Header.Set(k, strings.ReplaceAll(v, "$GRANT", tok))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("code %d %s", resp.StatusCode, body)
	}
	for k, vs := range saw {
		for _, v := range vs {
			if strings.Contains(v, tok) {
				t.Fatalf("grant reached upstream in %s", k)
			}
		}
	}
	return saw
}

func TestModelProxyAnthropicSendsAPIKeyHeader(t *testing.T) {
	t.Parallel()
	saw := upstreamSaw(t, &Server{ModelProvider: ProviderAnthropic, ModelKey: "sk-ant-plane"},
		map[string]string{"X-Api-Key": "$GRANT", "Anthropic-Version": "2023-06-01"})
	if saw.Get("X-Api-Key") != "sk-ant-plane" || saw.Get("Authorization") != "" {
		t.Fatalf("upstream auth x-api-key=%q authorization=%q", saw.Get("X-Api-Key"), saw.Get("Authorization"))
	}
	if saw.Get("Anthropic-Version") != "2023-06-01" {
		t.Fatal("anthropic-version not passed through")
	}
}

func TestModelProxyKeylessOperatorUpstream(t *testing.T) {
	t.Parallel()
	// A CLI proxy on the plane host holds the operator's login itself.
	saw := upstreamSaw(t, &Server{ModelProvider: ProviderAnthropic}, nil)
	if saw.Get("X-Api-Key") != "" || saw.Get("Authorization") != "" {
		t.Fatalf("keyless upstream got credentials %v", saw)
	}
}

func TestModelConfigFromEnv(t *testing.T) {
	t.Parallel()
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	c, err := ModelConfigFromEnv(env(map[string]string{"RUSUI_XAI_API_KEY": "x"}))
	if err != nil || c.Provider != ProviderXAI || c.Key != "x" || c.Origin != nil {
		t.Fatalf("default %+v %v", c, err)
	}
	c, err = ModelConfigFromEnv(env(map[string]string{
		"RUSUI_GUEST": "claude", "ANTHROPIC_API_KEY": "a", "RUSUI_ANTHROPIC_API_KEY": "b",
		"RUSUI_MODEL_UPSTREAM": "http://127.0.0.1:8317", "XAI_API_KEY": "x",
	}))
	if err != nil || c.Provider != ProviderAnthropic || c.Key != "b" || c.Origin.String() != "http://127.0.0.1:8317" || c.GuestModel != "" {
		t.Fatalf("claude %+v %v", c, err)
	}
	c, err = ModelConfigFromEnv(env(map[string]string{
		"RUSUI_GUEST": "claude", "RUSUI_GUEST_MODEL": "glm-5.3",
	}))
	if err != nil || c.GuestModel != "glm-5.3" {
		t.Fatalf("guest model %+v %v", c, err)
	}
	c, err = ModelConfigFromEnv(env(map[string]string{
		"RUSUI_MODEL_UPSTREAM":    "http://127.0.0.1:8317",
		"RUSUI_MODEL_CONNECTIONS": "xai=http://127.0.0.1:1",
	}))
	if err != nil || c.Origin == nil || c.Origin.String() != "http://127.0.0.1:8317" {
		t.Fatalf("one upstream %+v %v", c, err)
	}
	if _, err := ModelConfigFromEnv(env(map[string]string{"RUSUI_GUEST_MODEL": "bad model"})); !errors.Is(err, ErrInvalidGuestModel) || (err != nil && strings.Contains(err.Error(), "bad model")) {
		t.Fatalf("invalid model: %v", err)
	}
	c, err = ModelConfigFromEnv(env(map[string]string{
		"RUSUI_GUEST": "shikigami", "OPENAI_API_KEY": "k",
	}))
	if err != nil || c.Guest != "shikigami" || c.Provider != ProviderOpenAI || c.Key != "k" {
		t.Fatalf("shikigami %+v %v", c, err)
	}
	for _, bad := range []map[string]string{
		{"RUSUI_GUEST": "cursor"},
		{"RUSUI_MODEL_UPSTREAM": "127.0.0.1:8317"},
		{"RUSUI_MODEL_UPSTREAM": "file:///etc/passwd"},
	} {
		if _, err := ModelConfigFromEnv(env(bad)); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func TestModelUpstreamErrorsNeverEchoCredentials(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"ftp://op:s3cret-key@gateway", "http://op:s3cret-key@[bad", "op:s3cret-key@gateway"} {
		_, err := ModelConfigFromEnv(func(k string) string {
			if k == "RUSUI_MODEL_UPSTREAM" {
				return raw
			}
			return ""
		})
		if err == nil || strings.Contains(err.Error(), "s3cret-key") {
			t.Fatalf("%q: %v", raw, err)
		}
	}
}

// A failing upstream must not put the provider key or the guest grant in
// the plane log or the guest-visible response.
// Serial: it captures the package-global logger.
func TestModelProxyFailureLeaksNoSecrets(t *testing.T) {
	var logs strings.Builder
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	e, _, tok := leasedTurn(t)
	origin, _ := url.Parse("http://127.0.0.1:1")
	hs := httptest.NewServer((&Server{Eng: e, ModelKey: "sk-provider-secret", ModelOrigin: origin}).Handler())
	t.Cleanup(hs.Close)
	req, _ := http.NewRequest("POST", hs.URL+"/model-proxy/v1/messages", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("code %d %s", resp.StatusCode, body)
	}
	if logs.Len() == 0 {
		t.Fatal("proxy failure was not logged")
	}
	for _, secret := range []string{"sk-provider-secret", tok} {
		if strings.Contains(logs.String(), secret) || strings.Contains(string(body), secret) {
			t.Fatalf("secret leaked:\nlog: %s\nbody: %s", logs.String(), body)
		}
	}
}

func TestPolicyDefaultSelectsModelProviderWithoutChangingLegacyOverride(t *testing.T) {
	t.Parallel()
	pol, err := policy.Parse([]byte(`version: 2
projects:
  default:
    guests: {default: shikigami, allowed: [shikigami]}
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ legacy, guest, provider, key string }{
		{"", "shikigami", ProviderOpenAI, "openai-fixture"},
		{"claude", "claude", ProviderAnthropic, "anthropic-fixture"},
	} {
		t.Run(tc.guest, func(t *testing.T) {
			env := func(key string) string {
				return map[string]string{"RUSUI_GUEST": tc.legacy, "RUSUI_OPENAI_API_KEY": "openai-fixture", "RUSUI_ANTHROPIC_API_KEY": "anthropic-fixture"}[key]
			}
			model, err := ModelConfigFromEnv(PolicyModelEnv(env, pol))
			if err != nil || model.Guest != tc.guest || model.Provider != tc.provider || model.Key != tc.key {
				t.Fatalf("model configuration %+v %v", model, err)
			}
		})
	}
}

func TestGenericPolicyGuestKeepsLegacyModelProvider(t *testing.T) {
	t.Parallel()
	pol := &policy.Effective{Projects: map[string]policy.Project{
		"default": {Guests: &policy.ProjectGuests{Default: "second", Allowed: []string{"second"}}},
	}}
	model, err := ModelConfigFromEnv(PolicyModelEnv(func(string) string { return "" }, pol))
	if err != nil || model.Guest != "grok" || model.Provider != ProviderXAI {
		t.Fatalf("generic guest changed legacy provider: %+v %v", model, err)
	}
}
