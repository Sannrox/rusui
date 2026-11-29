package server

import (
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/sannrox/rusui/internal/policy"
	"github.com/sannrox/rusui/internal/store"
)

var errMCPSubjectUnavailable = errors.New("mcp subject token unavailable")

func mcpProxyBaseURL(r *http.Request, driver string) string {
	u, err := url.Parse(modelBaseURL(r, driver))
	if err != nil {
		return ""
	}
	u.Path = "/mcp-proxy"
	u.RawQuery = ""
	return u.String()
}

// assignMCPServers puts the plane MCP proxy on the claim when gateway mode
// is on, so the guest presents its grant only to the plane. Direct servers
// keep the policy URLs.
func assignMCPServers(out map[string]any, pol *policy.Effective, p policy.Project, r *http.Request, driver string) {
	if pol == nil {
		return
	}
	if pol.MCPGateway != "" {
		proxy := mcpProxyBaseURL(r, driver)
		out["mcp_gateway"] = proxy
		out["mcp_servers"] = []policy.MCPServer{{Name: policy.MCPGatewayName, URL: proxy}}
		return
	}
	if servers := pol.SessionMCPServers(p); len(servers) > 0 {
		out["mcp_servers"] = servers
	}
}

func (s *Server) mcpProxy(w http.ResponseWriter, r *http.Request) {
	if !s.requireGuestTLS(w, r) {
		return
	}
	g, ok := s.grantFromRequest(r)
	if !ok || g.Kind != store.GrantTurn {
		http.Error(w, "auth", http.StatusUnauthorized)
		return
	}
	upstream, err := s.mcpGatewayOrigin()
	if err != nil {
		http.Error(w, "mcp gateway unset", http.StatusServiceUnavailable)
		return
	}
	token, err := s.mcpSubjectToken(g, upstream.Host)
	if err != nil {
		http.Error(w, "mcp subject token unavailable", http.StatusServiceUnavailable)
		return
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = upstream.Scheme
			pr.Out.URL.Host = upstream.Host
			pr.Out.URL.Path = upstream.Path
			pr.Out.URL.RawPath = upstream.RawPath
			pr.Out.Host = upstream.Host
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Set("Authorization", "Bearer "+token)
		},
	}
	proxy.ServeHTTP(w, r)
}

func (s *Server) mcpGatewayOrigin() (*url.URL, error) {
	if s.Eng == nil {
		return nil, errMCPSubjectUnavailable
	}
	pol := s.Eng.PolicySnapshot()
	if pol == nil || pol.MCPGateway == "" {
		return nil, errMCPSubjectUnavailable
	}
	u, err := url.Parse(pol.MCPGateway)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errMCPSubjectUnavailable
	}
	return u, nil
}

func (s *Server) mcpSubjectToken(g *store.Grant, audience string) (string, error) {
	if s.MCPGatewayKey == "" || g == nil || audience == "" {
		return "", errMCPSubjectUnavailable
	}
	if s.Eng == nil || s.Eng.Store == nil {
		return "", errMCPSubjectUnavailable
	}
	sess, err := store.GetSession(s.Eng.Store, g.SessionID)
	if err != nil {
		return "", errMCPSubjectUnavailable
	}
	user := strings.TrimSpace(sess.CreatedBy)
	agent := strings.TrimSpace(sess.GuestName)
	if agent == "" {
		agent = s.guest()
	}
	if user == "" || agent == "" {
		return "", errMCPSubjectUnavailable
	}
	now := s.Eng.Clock.Now().UTC()
	exp := g.ExpiresAt.UTC()
	if !exp.After(now) {
		return "", errMCPSubjectUnavailable
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": user,
		"act": agent,
		"iss": "rusui",
		"aud": audience,
		"iat": now.Unix(),
		"exp": exp.Unix(),
	})
	signed, err := tok.SignedString([]byte(s.MCPGatewayKey))
	if err != nil {
		return "", errMCPSubjectUnavailable
	}
	return signed, nil
}
