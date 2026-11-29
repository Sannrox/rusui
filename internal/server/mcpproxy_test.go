package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/sannrox/rusui/internal/policy"
)

const mcpGatewayKey = "mcp-gateway-hmac-key"

func jwtGateway(t *testing.T, key string, hits *atomic.Int32, now func() time.Time) *httptest.Server {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		opts := []jwt.ParserOption{jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()})}
		if now != nil {
			opts = append(opts, jwt.WithTimeFunc(now))
		}
		parsed, err := jwt.Parse(raw, func(tok *jwt.Token) (any, error) {
			if tok.Method != jwt.SigningMethodHS256 {
				return nil, jwt.ErrSignatureInvalid
			}
			return []byte(key), nil
		}, opts...)
		if err != nil || !parsed.Valid {
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		claims, _ := parsed.Claims.(jwt.MapClaims)
		if claims["sub"] != "alice" || claims["act"] != "claude" || claims["iss"] != "rusui" {
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	t.Cleanup(up.Close)
	return up
}

func withMCPGateway(t *testing.T, gateway string) *policy.Effective {
	t.Helper()
	p, err := policy.Parse([]byte(strings.Replace(slackPol, "defaults:\n", "defaults:\n  mcp_gateway: '"+gateway+"'\n", 1)))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMCPProxyPresentsSubjectToken(t *testing.T) {
	t.Parallel()
	e, _, tok := leasedTurn(t)
	var hits atomic.Int32
	up := jwtGateway(t, mcpGatewayKey, &hits, e.Clock.Now)
	if _, err := e.Store.DB.Exec(`UPDATE sessions SET created_by='alice', guest_name='claude'`); err != nil {
		t.Fatal(err)
	}
	e.ReloadPolicy(withMCPGateway(t, up.URL+"/mcp"))
	hs := httptest.NewServer((&Server{Eng: e, MCPGatewayKey: mcpGatewayKey}).Handler())
	t.Cleanup(hs.Close)

	req, err := http.NewRequest(http.MethodPost, hs.URL+"/mcp-proxy", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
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
	if hits.Load() != 1 {
		t.Fatalf("gateway hits %d", hits.Load())
	}

	direct, err := http.NewRequest(http.MethodPost, up.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	direct.Header.Set("Authorization", "Bearer "+tok)
	denied, err := http.DefaultClient.Do(direct)
	if err != nil {
		t.Fatal(err)
	}
	_ = denied.Body.Close()
	if denied.StatusCode != http.StatusUnauthorized {
		t.Fatalf("raw grant at gateway %d", denied.StatusCode)
	}
}

func TestMCPProxyMissingKeyOrGatewayRefuses(t *testing.T) {
	t.Parallel()
	e, _, tok := leasedTurn(t)
	var hits atomic.Int32
	up := jwtGateway(t, mcpGatewayKey, &hits, e.Clock.Now)
	e.ReloadPolicy(withMCPGateway(t, up.URL+"/mcp"))

	post := func(srv *Server) int {
		hs := httptest.NewServer(srv.Handler())
		t.Cleanup(hs.Close)
		req, _ := http.NewRequest(http.MethodPost, hs.URL+"/mcp-proxy", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(&Server{Eng: e}); code != http.StatusServiceUnavailable {
		t.Fatalf("missing key %d", code)
	}
	p, err := policy.Parse([]byte(slackPol))
	if err != nil {
		t.Fatal(err)
	}
	e.ReloadPolicy(p)
	if code := post(&Server{Eng: e, MCPGatewayKey: mcpGatewayKey}); code != http.StatusServiceUnavailable {
		t.Fatalf("missing gateway %d", code)
	}
	if hits.Load() != 0 {
		t.Fatalf("gateway reached without a subject token: %d", hits.Load())
	}
}

func TestMCPProxyRejectsRunnerTurnToken(t *testing.T) {
	t.Parallel()
	e, clk, _ := eventEnv(t)
	var hits atomic.Int32
	up := jwtGateway(t, mcpGatewayKey, &hits, e.Clock.Now)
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
	e.ReloadPolicy(withMCPGateway(t, up.URL+"/mcp"))
	hs := httptest.NewServer((&Server{Eng: e, MCPGatewayKey: mcpGatewayKey}).Handler())
	t.Cleanup(hs.Close)
	req, _ := http.NewRequest(http.MethodPost, hs.URL+"/mcp-proxy", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+sec.Runner)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("runner token on mcp proxy %d", resp.StatusCode)
	}
	if hits.Load() != 0 {
		t.Fatalf("gateway hits %d", hits.Load())
	}
}

func TestAssignMCPServersLeavesDirectURLs(t *testing.T) {
	t.Parallel()
	raw := strings.Replace(slackPol, "  test:\n", "  test:\n    mcp_servers: [{name: docs, url: 'https://tools.example/mcp'}]\n", 1)
	p, err := policy.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	proj, ok := p.Project("test")
	if !ok {
		t.Fatal("project")
	}
	out := map[string]any{}
	assignMCPServers(out, p, proj, httptest.NewRequest(http.MethodPost, "/", nil), "")
	if _, ok := out["mcp_gateway"]; ok {
		t.Fatalf("gateway set: %v", out["mcp_gateway"])
	}
	servers, _ := out["mcp_servers"].([]policy.MCPServer)
	if len(servers) != 1 || servers[0].URL != "https://tools.example/mcp" {
		t.Fatalf("servers %+v", servers)
	}
}
