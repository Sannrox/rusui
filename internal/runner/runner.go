package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sannrox/rusui/internal/acp"
	"github.com/sannrox/rusui/internal/engine"
	rusuienv "github.com/sannrox/rusui/internal/env"
	"github.com/sannrox/rusui/internal/guest"
)

// Client talks outbound-only to the plane. Bootstrap authenticates
// register and claim. The driver process never receives Bootstrap.
type Client struct {
	Base      string
	Bootstrap string
	Repo      string // legacy single-repository configuration
	Repos     []string
	Name      string
	// Commit is the runner binary's git commit. The plane refuses a
	// hello from a different commit when both sides know theirs.
	Commit string
	HTTP   *http.Client
	Exec   StdioExec
	// Profile is the runner's configured isolation profile (ADR 0094 D6).
	// Under machine the runner runs a turn only in a machine guest and
	// never on the host; container or empty keeps the plane's choice.
	Profile  string
	nextRepo int
}

// StdioExec runs a command inside a container or machine handle with ACP stdio.
type StdioExec interface {
	ExecStdio(handle string, argv, env []string) (stdin io.WriteCloser, stdout io.ReadCloser, stop func(), err error)
}

type Assignment struct {
	TurnID          int64  `json:"turn_id"`
	JobID           int64  `json:"job_id"`
	LeaseGeneration int    `json:"lease_generation"`
	ClaimedRevision int    `json:"claimed_revision"`
	Repo            string `json:"repo"`
	Item            int    `json:"item"`
	ItemKind        string `json:"item_kind"`
	ItemHash        string `json:"item_hash"`
	SessionID       int64  `json:"session_id"`
	TurnToken       string `json:"turn_token"`
	// Traceparent is this turn's W3C context for session/prompt _meta.
	Traceparent string `json:"traceparent,omitempty"`
	Tracestate  string `json:"tracestate,omitempty"`
	// GuestGrant is the model-proxy and git-proxy credential. It is the
	// only plane secret copied into the guest environment.
	GuestGrant   string `json:"guest_grant,omitempty"`
	Driver       string `json:"driver"`
	Handle       string `json:"handle"`
	Workspace    string `json:"workspace"`
	ModelBaseURL string `json:"model_base_url"`
	GuestModel   string `json:"guest_model,omitempty"`
	GitProxyURL  string `json:"git_proxy_url"`
	GitHubToken  string `json:"github_token,omitempty"`
	// Publication is "plane" for an implement turn under ADR 0044: the
	// guest holds no GitHub credential and asks the plane to publish.
	Publication string `json:"publication,omitempty"`
	// Ship is pull-request or push-base for an implement turn (ADR 0068).
	Ship string `json:"ship,omitempty"`
	// ShipBase is the default branch a push-base implement turn may push.
	ShipBase      string      `json:"ship_base,omitempty"`
	Guest         string      `json:"guest,omitempty"`
	GuestSpec     guest.Entry `json:"guest_spec"`
	Mode          string      `json:"mode,omitempty"`
	ExecutionMode string      `json:"execution_mode,omitempty"`
	Act           string      `json:"act,omitempty"`
	ToolGrants    []string    `json:"tool_grants,omitempty"`
	Retention     string      `json:"retention,omitempty"`
	WriteOverride bool        `json:"write_override,omitempty"`
	// LiveTools returns the current write-tool grants for this session.
	// The runner consults it on every permission decision so a revoke
	// during the turn is enforced. Unset in tests that inject ToolGrants.
	LiveTools func() ([]string, error) `json:"-"`
	// LiveRetention returns the current retention class and write
	// override so an override during the turn is enforced.
	LiveRetention  func() (class string, override bool, err error) `json:"-"`
	CommitTrailers []string                                        `json:"commit_trailers,omitempty"`
	// CommitHooksDir is where PrepareCommitHooks placed the attribution
	// hooks for this turn; set on the runner, never by the plane.
	CommitHooksDir string `json:"-"`
	// ResultPath is where a run turn's guest writes its structured result
	// (PrepareResult).
	ResultPath        string            `json:"-"`
	Permissions       []acp.Rule        `json:"permissions"`
	Secrets           map[string]string `json:"secrets,omitempty"`
	ExecutionDeadline *time.Time        `json:"execution_deadline"`
	Input             json.RawMessage   `json:"input"`
	GuestSessionID    string            `json:"guest_session_id,omitempty"`
	// MCPServers are the remote MCP tool servers for the turn. When
	// MCPGateway is set the plane sends only the plane MCP proxy, which the
	// guest reaches with the turn credential; the plane redeems it.
	MCPServers []MCPServer `json:"mcp_servers,omitempty"`
	// EgressAllow are the custom egress class's destinations (host:port)
	// the guest link forwards for the turn, in addition to the plane.
	EgressAllow []string `json:"egress_allow,omitempty"`
	// Egress is set to "full" when the guest link also serves the egress
	// proxy (ADR 0093). An older plane omits it: plane only.
	Egress     string `json:"egress,omitempty"`
	MCPGateway string `json:"mcp_gateway,omitempty"`
	// Attachments are prompt files stored outside the workspace (#508).
	Attachments   []PromptAttachment `json:"attachments,omitempty"`
	steerReceipts *steerReceiptState
}

// PromptAttachment is one ACP prompt part the guest may read.
type PromptAttachment struct {
	Name   string `json:"name"`
	MIME   string `json:"mime"`
	Data   string `json:"data,omitempty"`
	Digest string `json:"digest,omitempty"`
	Path   string `json:"path,omitempty"`
}

type steerReceiptState struct {
	mu  sync.Mutex
	ids []int64
}

var steerReceiptInitMu sync.Mutex

func (a *Assignment) steerReceiptState() *steerReceiptState {
	steerReceiptInitMu.Lock()
	defer steerReceiptInitMu.Unlock()
	if a.steerReceipts == nil {
		a.steerReceipts = &steerReceiptState{}
	}
	return a.steerReceipts
}

type ClaimOutcome struct {
	Assignment    *Assignment
	NoWorkReasons []string
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) Hello() error {
	body, _ := json.Marshal(map[string]string{"name": c.Name, "commit": c.Commit})
	req, err := http.NewRequest("POST", c.Base+"/runners/hello", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Bootstrap)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(res.Body)
		return fmt.Errorf("hello: %s %s", res.Status, b)
	}
	return nil
}

func (c *Client) Claim() (*Assignment, error) {
	outcome, err := c.ClaimWithOutcome()
	return outcome.Assignment, err
}

func (c *Client) ClaimWithOutcome() (ClaimOutcome, error) {
	var outcome ClaimOutcome
	repos, err := c.configuredRepos()
	if err != nil {
		return outcome, err
	}
	if len(repos) == 1 {
		a, reason, err := c.claimRepo(repos[0])
		outcome.Assignment = a
		if a == nil && reason != "" {
			outcome.NoWorkReasons = append(outcome.NoWorkReasons, reason)
		}
		return outcome, err
	}
	start := c.nextRepo % len(repos)
	c.nextRepo = (start + 1) % len(repos)
	ordered := make([]string, len(repos))
	for i := range repos {
		ordered[i] = repos[(start+i)%len(repos)]
	}
	a, reason, err := c.postClaimRepos(ordered)
	outcome.Assignment = a
	if reason != "" {
		outcome.NoWorkReasons = appendReason(outcome.NoWorkReasons, reason)
	}
	return outcome, err
}

func appendReason(reasons []string, reason string) []string {
	if slices.Contains(reasons, reason) {
		return reasons
	}
	return append(reasons, reason)
}

func (c *Client) configuredRepos() ([]string, error) {
	if c.Repo != "" && len(c.Repos) != 0 {
		return nil, fmt.Errorf("claim: configure Repo or Repos, not both")
	}
	repos := append([]string(nil), c.Repos...)
	if len(repos) == 0 && c.Repo != "" {
		repos = []string{c.Repo}
	}
	if len(repos) == 0 {
		return nil, fmt.Errorf("claim: at least one repository must be configured")
	}
	seen := make(map[string]struct{}, len(repos))
	for i, repo := range repos {
		repo = strings.TrimSpace(repo)
		if repo == "" {
			return nil, fmt.Errorf("claim: repository must not be empty")
		}
		key := strings.ToLower(repo)
		if _, ok := seen[key]; ok {
			return nil, fmt.Errorf("claim: repository %q was listed more than once", repo)
		}
		seen[key] = struct{}{}
		repos[i] = repo
	}
	return repos, nil
}

func (c *Client) postClaimRepos(repos []string) (*Assignment, string, error) {
	body, _ := json.Marshal(map[string]any{"repos": repos, "claim_token": newClaimToken()})
	return c.decodeClaim(body, repos)
}

func (c *Client) claimRepo(repo string) (*Assignment, string, error) {
	body, _ := json.Marshal(map[string]string{"repo": repo, "claim_token": newClaimToken()})
	return c.decodeClaim(body, []string{repo})
}

// claimAttempts bounds how often one claim is sent when its response is
// lost in transport. Every attempt carries the same claim token, so the
// plane returns a lease it already granted instead of leaving it orphaned.
const claimAttempts = 3

// claimRetryDelay is the pause before resending a claim; tests shorten it.
var claimRetryDelay = time.Second

func newClaimToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// postClaim sends one claim, resending the same body after a transport
// error such as a client timeout.
func (c *Client) postClaim(body []byte) (*http.Response, error) {
	var err error
	for attempt := range claimAttempts {
		if attempt > 0 {
			time.Sleep(claimRetryDelay)
		}
		var req *http.Request
		req, err = http.NewRequest("POST", c.Base+"/jobs/claim", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+c.Bootstrap)
		req.Header.Set("Content-Type", "application/json")
		var res *http.Response
		if res, err = c.http().Do(req); err == nil {
			return res, nil
		}
	}
	return nil, err
}

func (c *Client) decodeClaim(body []byte, allowed []string) (*Assignment, string, error) {
	res, err := c.postClaim(body)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == 204 {
		return nil, "no queued turn", nil
	}
	if res.StatusCode != 200 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
		detail := strings.TrimSpace(string(body))
		reason := fmt.Sprintf("claim failed (HTTP %d)", res.StatusCode)
		switch res.Header.Get("X-Rusui-Claim-Blocked") {
		case "budget":
			reason = "lease cap or review budget"
		case "paused":
			reason = "paused"
		case "":
			// Engine.Claim uses this exact body for policy denials; other
			// claim failures can also be 409 and stay generic.
			if res.StatusCode == http.StatusConflict && detail == "policy" {
				reason = "policy or lane disabled"
			}
		}
		if detail == "" {
			return nil, reason, fmt.Errorf("claim: %s", res.Status)
		}
		return nil, reason, fmt.Errorf("claim: %s %s", res.Status, detail)
	}
	var a Assignment
	if err := json.NewDecoder(res.Body).Decode(&a); err != nil {
		return nil, "", err
	}
	if a.TurnID == 0 {
		a.TurnID = a.JobID
	}
	ok := false
	for _, repo := range allowed {
		if strings.EqualFold(a.Repo, repo) {
			ok = true
			break
		}
	}
	if !ok {
		return nil, "", fmt.Errorf("claim: plane returned repository %q outside configured set", a.Repo)
	}
	return &a, "", nil
}

func (c *Client) turnReq(method, path string, a *Assignment, payload any) error {
	var rdr io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.Base+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.TurnToken)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(res.Body)
		return fmt.Errorf("%s: %s %s", path, res.Status, b)
	}
	return nil
}

func (c *Client) Heartbeat(a *Assignment) error {
	_, err := c.PollHeartbeat(a)
	return err
}

// ErrLeaseLost is a heartbeat the plane refused: the lease is no longer
// current (cancelled, expired, or past its deadline, 409) or the turn
// credential was replaced by a new claim of the turn (401).
var ErrLeaseLost = errors.New("turn lease lost")

func (c *Client) PollHeartbeat(a *Assignment) (*engine.Steer, error) {
	state := a.steerReceiptState()
	state.mu.Lock()
	steerAcks := append([]int64(nil), state.ids...)
	state.mu.Unlock()
	body, err := json.Marshal(map[string]any{
		"lease_generation": a.LeaseGeneration,
		"claimed_revision": a.ClaimedRevision,
		"ack_steer_ids":    steerAcks,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/jobs/%d/heartbeat", c.Base, a.TurnID), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.TurnToken)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode == http.StatusConflict || res.StatusCode == http.StatusUnauthorized {
			return nil, fmt.Errorf("%w: /jobs/%d/heartbeat: %s %s", ErrLeaseLost, a.TurnID, res.Status, b)
		}
		return nil, fmt.Errorf("/jobs/%d/heartbeat: %s %s", a.TurnID, res.Status, b)
	}
	var out struct {
		Steer *engine.Steer `json:"steer"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	state.mu.Lock()
	if len(steerAcks) > 0 {
		remaining := state.ids[:0]
		for _, pendingID := range state.ids {
			if !slices.Contains(steerAcks, pendingID) {
				remaining = append(remaining, pendingID)
			}
		}
		state.ids = remaining
	}
	if out.Steer != nil {
		if !slices.Contains(state.ids, out.Steer.ID) {
			state.ids = append(state.ids, out.Steer.ID)
		}
	}
	state.mu.Unlock()
	return out.Steer, nil
}

func (c *Client) Complete(a *Assignment, art engine.Artifact) error {
	return c.CompleteWithSteers(a, art, nil)
}

// CompleteWithSteers persists the result and steer acknowledgements together.
func (c *Client) CompleteWithSteers(a *Assignment, art engine.Artifact, steerIDs []int64) error {
	return c.turnReq("POST", fmt.Sprintf("/jobs/%d/complete", a.TurnID), a, map[string]any{
		"lease_generation": a.LeaseGeneration,
		"claimed_revision": a.ClaimedRevision,
		"artifact":         art,
		"ack_steer_ids":    steerIDs,
	})
}

func (c *Client) Fail(a *Assignment) error {
	return c.turnReq("POST", fmt.Sprintf("/jobs/%d/fail", a.TurnID), a, map[string]int{
		"lease_generation": a.LeaseGeneration,
		"claimed_revision": a.ClaimedRevision,
	})
}

// inGuest reports whether the turn runs in an isolated guest reached only
// over exec, a container or a machine (ADR 0094), never on a host path.
func (a *Assignment) inGuest() bool {
	return rusuienv.GuestKind(a.Driver) && a.Handle != ""
}

// ErrProfileRefused is a turn a machine runner will not run: anything but a
// machine guest would start on the host or a weaker profile (ADR 0094 D4,
// D6). The runner never falls back.
var ErrProfileRefused = errors.New("runner: isolation profile machine refuses")

// refuseUnderProfile returns ErrProfileRefused with the reason when the
// runner's profile does not allow a. Call it before anything starts for a.
func (c *Client) refuseUnderProfile(a *Assignment) error {
	if c.Profile != rusuienv.KindMachine || (a.Driver == rusuienv.KindMachine && a.Handle != "") {
		return nil
	}
	return fmt.Errorf("%w turn %d: driver %q handle set=%v is not a machine guest", ErrProfileRefused, a.TurnID, a.Driver, a.Handle != "")
}

func (a *Assignment) guestToken() string {
	if a == nil {
		return ""
	}
	return a.GuestGrant
}

// DriverEnv is the only environment the process driver may see.
func DriverEnv(a *Assignment, home, path string) []string {
	grant := a.guestToken()
	env := []string{
		"PATH=" + path,
		"HOME=" + home,
		turnTokenEnv + "=" + grant,
		"RUSUI_TURN_ID=" + fmt.Sprint(a.TurnID),
	}
	if a.ExecutionMode != "" {
		env = append(env, "RUSUI_EXECUTION_MODE="+a.ExecutionMode)
	}
	if a.Act != "" {
		env = append(env, "RUSUI_ACT="+a.Act)
	}
	switch a.Guest {
	case acp.GuestShikigami:
		env = append(env, "OPENAI_API_KEY="+grant, "SHIKIGAMI_MODEL_ADAPTER=http")
		if acp.ValidGuestModel(a.GuestModel) {
			env = append(env, "SHIKIGAMI_MODEL="+a.GuestModel)
		}
		if a.ModelBaseURL != "" {
			env = append(env, "OPENAI_BASE_URL="+a.ModelBaseURL)
		}
	case "codex":
		env = append(env, "CODEX_HOME="+home)
		if a.ModelBaseURL != "" {
			base := strings.TrimRight(a.ModelBaseURL, "/")
			if !strings.HasSuffix(base, "/v1") {
				base += "/v1"
			}
			env = append(env, "OPENAI_BASE_URL="+base)
		}
	case acp.GuestClaude:
		// Claude Code talks to the plane model proxy with the grant; its
		// config dir is fresh, so no operator login is found (ADR 0017 D1).
		configDir := "/tmp/rusui-claude"
		if home != "" {
			configDir = home + "/.rusui-claude"
		}
		env = append(env,
			"ANTHROPIC_AUTH_TOKEN="+grant,
			"CLAUDE_CONFIG_DIR="+configDir,
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
			"DISABLE_TELEMETRY=1",
		)
		if a.ModelBaseURL != "" {
			env = append(env, "ANTHROPIC_BASE_URL="+a.ModelBaseURL)
		}
		// An empty key keeps a cached login in the config dir from beating
		// the per-turn grant. The config dir itself is already fresh.
		env = append(env, "ANTHROPIC_API_KEY=")
		// The id is the operator's name for this turn. DriverEnv copies it
		// into the request and into Claude's internal tiers. It does not
		// choose a model of its own.
		if acp.ValidGuestModel(a.GuestModel) {
			env = append(env,
				"ANTHROPIC_MODEL="+a.GuestModel,
				"ANTHROPIC_DEFAULT_OPUS_MODEL="+a.GuestModel,
				"ANTHROPIC_DEFAULT_SONNET_MODEL="+a.GuestModel,
				"ANTHROPIC_DEFAULT_HAIKU_MODEL="+a.GuestModel,
			)
		}
	default:
		env = append(env, "XAI_API_KEY="+grant)
		if a.ModelBaseURL != "" {
			env = append(env, "GROK_XAI_API_BASE_URL="+a.ModelBaseURL)
		}
	}
	if a.proxiedEgress() {
		env = append(env, rusuienv.GuestProxyEnv()...)
	}
	if a.ResultPath != "" {
		env = append(env, "RUSUI_RESULT="+a.ResultPath)
	}
	if len(a.Secrets) > 0 {
		ids := make([]string, 0, len(a.Secrets))
		for id := range a.Secrets {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			env = append(env, strings.ToUpper(id)+"="+a.Secrets[id])
		}
	}
	var git [][2]string
	if a.GitHubToken != "" {
		// Implement session (ADR 0015): the agent talks to GitHub directly as
		// the operator, so git bypasses the proxy grant.
		env = append(env, "GH_TOKEN="+a.GitHubToken)
		git = append(git, [2]string{"credential.https://github.com.helper",
			`!f() { test "$1" = get && echo username=x-access-token && echo "password=$GH_TOKEN"; }; f`})
	} else if a.GitProxyURL != "" {
		git = append(git,
			[2]string{"url." + a.GitProxyURL + ".insteadof", "https://github.com/"},
			[2]string{"http.extraHeader", "Authorization: Bearer " + grant},
		)
	}
	if a.CommitHooksDir != "" {
		env = append(env, "RUSUI_COMMIT_TRAILERS="+strings.Join(a.CommitTrailers, "\n"))
		git = append(git, [2]string{"core.hooksPath", a.CommitHooksDir})
	}
	if a.inGuest() {
		// The tree is copied in with another owner; trust only the
		// workspace so agents need no safe.directory workaround.
		git = append(git, [2]string{"safe.directory", rusuienv.WorkspaceDir})
	}
	if len(git) > 0 {
		env = append(env, "GIT_CONFIG_PARAMETERS="+gitConfigParameters(git))
	}
	return env
}

// gitConfigParameters encodes settings the way git passes `git -c` values
// to its children. They keep command-line precedence but, unlike
// GIT_CONFIG_COUNT, are not replaced when an agent exports its own
// GIT_CONFIG_COUNT/KEY/VALUE settings.
func gitConfigParameters(kvs [][2]string) string {
	parts := make([]string, len(kvs))
	for i, kv := range kvs {
		parts[i] = sqQuote(kv[0]) + "=" + sqQuote(kv[1])
	}
	return strings.Join(parts, " ")
}

// sqQuote single-quotes s as git's sq_quote_buf does.
func sqQuote(s string) string {
	r := strings.NewReplacer("'", `'\''`, "!", `'\!'`)
	return "'" + r.Replace(s) + "'"
}

func runProcess(ctx context.Context, command []string, env []string, dir string) ([]byte, error) {
	if len(command) == 0 {
		return nil, fmt.Errorf("empty driver command")
	}
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-ctx.Done():
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		<-done
		return nil, ctx.Err()
	case err := <-done:
		if err != nil {
			return nil, fmt.Errorf("%w: %s", err, stderr.String())
		}
		return stdout.Bytes(), nil
	}
}

func OneTurn(ctx context.Context, c *Client, command []string) error {
	_, err := OneTurnWithOutcome(ctx, c, command)
	return err
}

// OneTurnWithOutcome runs one claimed turn with the process driver on the
// host. A machine runner never claims for it.
func OneTurnWithOutcome(ctx context.Context, c *Client, command []string) (ClaimOutcome, error) {
	var outcome ClaimOutcome
	if c.Profile == rusuienv.KindMachine {
		return outcome, fmt.Errorf("%w the process driver: it runs on the host", ErrProfileRefused)
	}
	if err := c.Hello(); err != nil {
		return outcome, err
	}
	outcome, err := c.ClaimWithOutcome()
	if err != nil {
		return outcome, err
	}
	a := outcome.Assignment
	if a == nil {
		return outcome, nil
	}
	dir, err := os.MkdirTemp("", "rusui-turn-*")
	if err != nil {
		return outcome, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	unhook, err := PrepareCommitHooks(c.Exec, a)
	if err != nil {
		_ = c.Fail(a)
		return outcome, err
	}
	defer unhook()
	env := DriverEnv(a, dir, os.Getenv("PATH"))
	for _, e := range env {
		if strings.HasPrefix(e, "RUSUI_WORKER_SECRET=") || strings.HasPrefix(e, "RUSUI_SLACK_SECRET=") || strings.HasPrefix(e, "RUSUI_WEBHOOK_SECRET=") {
			return outcome, fmt.Errorf("plane secret leaked into driver env")
		}
	}
	runCtx := ctx
	cancel := func() {}
	if a.ExecutionDeadline != nil {
		runCtx, cancel = context.WithDeadline(ctx, a.ExecutionDeadline.UTC())
	}
	defer cancel()
	stopHB := make(chan struct{})
	defer close(stopHB)
	go func() {
		t := time.NewTicker(200 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stopHB:
				return
			case <-t.C:
				_ = c.Heartbeat(a)
			}
		}
	}()
	out, err := runProcess(runCtx, command, env, dir)
	if err != nil {
		_ = c.Fail(a)
		return outcome, err
	}
	var art engine.Artifact
	if err := json.Unmarshal(out, &art); err != nil {
		_ = c.Fail(a)
		return outcome, fmt.Errorf("driver artifact: %w", err)
	}
	return outcome, c.Complete(a, art)
}

func DriverScript(dir, artifactJSON string) (string, error) {
	out := filepath.Join(dir, "artifact.json")
	if err := os.WriteFile(out, []byte(artifactJSON), 0o600); err != nil {
		return "", err
	}
	p := filepath.Join(dir, "driver.sh")
	body := "#!/bin/sh\ncat \"$0.json\"\n"
	if err := os.WriteFile(p, []byte(body), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(p+".json", []byte(artifactJSON), 0o600); err != nil {
		return "", err
	}
	return p, nil
}
