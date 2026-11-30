package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sannrox/rusui/internal/core"
	"github.com/sannrox/rusui/internal/engine"
	envpkg "github.com/sannrox/rusui/internal/env"
	"github.com/sannrox/rusui/internal/gh"
	"github.com/sannrox/rusui/internal/gl"
	"github.com/sannrox/rusui/internal/guest"
	"github.com/sannrox/rusui/internal/oidc"
	"github.com/sannrox/rusui/internal/ops"
	"github.com/sannrox/rusui/internal/policy"
	"github.com/sannrox/rusui/internal/server"
	"github.com/sannrox/rusui/internal/sessionexport"
	slackpkg "github.com/sannrox/rusui/internal/slack"
	"github.com/sannrox/rusui/internal/store"
)

var (
	Version      = "dev"
	GitCommit    = "unknown"
	BuildTime    = "unknown"
	GitMajor     = ""
	GitMinor     = ""
	PlatformName = ""
	BuildArch    = ""
	BuildOs      = ""
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "login":
			os.Exit(loginMain(os.Args[2:], os.Stdout, os.Stderr))
		case "logout":
			os.Exit(logoutMain(os.Args[2:], os.Stdout, os.Stderr))
		case "run":
			runCLI(os.Args[2:])
			return
		case "review":
			reviewCLI(os.Args[2:])
			return
		case "receipt":
			receiptCLI(os.Args[2:])
			return
		case "export-session":
			exportSessionCLI(os.Args[2:])
			return
		case "import-session":
			importSessionCLI(os.Args[2:])
			return
		case "acp":
			acpCLI(os.Args[2:])
			return
		case "acp-conformance":
			acpConformanceCLI(os.Args[2:])
			return
		case "compat-conformance":
			compatConformanceCLI(os.Args[2:])
			return
		case "sessions":
			sessionsCLI(os.Args[2:])
			return
		case "top":
			topCLI(os.Args[2:])
			return
		case "attach":
			attachCLI(os.Args[2:])
			return
		case "prompt":
			promptCLI(os.Args[2:])
			return
		case "logs":
			logsCLI(os.Args[2:])
			return
		case "envlog":
			envlogCLI(os.Args[2:])
			return
		case "read":
			readCLI(os.Args[2:])
			return
		case "sync":
			syncCLI(os.Args[2:])
			return
		case "put":
			putCLI(os.Args[2:])
			return
		case "get":
			getCLI(os.Args[2:])
			return
		case "ls":
			lsCLI(os.Args[2:])
			return
		case "preview":
			previewCLI(os.Args[2:])
			return
		case "share":
			shareCLI(os.Args[2:])
			return
		case "approve":
			approveCLI(os.Args[2:])
			return
		case "inbox":
			inboxCLI(os.Args[2:])
			return
		case "disposition":
			dispositionCLI(os.Args[2:])
			return
		case "retry":
			retryCLI(os.Args[2:])
			return
		case "diagnose":
			diagnoseCLI(os.Args[2:])
			return
		case "policy":
			policyCLI(os.Args[2:])
			return
		case "setup":
			setupCLI(os.Args[2:])
			return
		case "demo":
			demoCLI(os.Args[2:])
			return
		case "drain":
			drainCLI(os.Args[2:])
			return
		case "halt":
			haltCLI(os.Args[2:])
			return
		case "unhalt":
			unhaltCLI(os.Args[2:])
			return
		case "archive":
			archiveCLI(os.Args[2:])
			return
		case "unarchive":
			unarchiveCLI(os.Args[2:])
			return
		case "pin":
			pinCLI(os.Args[2:])
			return
		case "unpin":
			unpinCLI(os.Args[2:])
			return
		case "resume":
			resumeCLI(os.Args[2:])
			return
		case "restore":
			restoreCLI(os.Args[2:])
			return
		case "diagnostics":
			diagnosticsCLI(os.Args[2:])
			return
		case "eval":
			evalCLI(os.Args[2:])
			return
		case "replay":
			replayCLI(os.Args[2:])
			return
		}
	}
	addr := flag.String("addr", "127.0.0.1:8080", "listen")
	db := flag.String("db", "rusui.db", "sqlite path; RUSUI_STORE_URL overrides it")
	pol := flag.String("policy", "policy.yaml", "policy file")
	envIdleSleep := flag.Duration("env-idle-sleep", 5*time.Minute, "sleep managed container environments after this idle period (0 disables)")
	printVersion := flag.Bool("version", false, "print version and exit")
	allowInsecure := flag.Bool("allow-insecure", false, "start without webhook, worker, and Slack secrets")
	flag.Parse()
	if *printVersion {
		fmt.Printf("rusui %s commit=%s time=%s\n", Version, GitCommit, BuildTime)
		return
	}
	missing := missingRequiredSecrets(os.Getenv)
	if len(missing) > 0 && !*allowInsecure {
		log.Fatalf("set %s (or pass -allow-insecure)", strings.Join(missing, ", "))
	}
	if *allowInsecure && len(missing) > 0 {
		log.Printf("WARNING: insecure start; unset %s", strings.Join(missing, ", "))
	}
	st, err := openPlaneStore(*db, os.Getenv("RUSUI_STORE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	p, err := policy.Load(*pol)
	if err != nil {
		log.Fatal(err)
	}
	conformanceKey, err := guest.ParseConformanceKey(os.Getenv(guest.ConformanceKeyEnv))
	if err != nil {
		log.Fatal(err)
	}
	if err := p.VerifyConformance(conformanceKey); err != nil {
		log.Fatal(err)
	}
	sessionExportKey, err := sessionexport.ParseKey(os.Getenv(sessionexport.KeyEnv))
	if err != nil {
		log.Fatal(err)
	}
	token := os.Getenv("RUSUI_GITHUB_TOKEN")
	if token == "" {
		token = os.Getenv("GITHUB_TOKEN")
	}
	var tokens gh.TokenSource
	if os.Getenv("RUSUI_GITHUB_APP_ID") != "" {
		app, err := gh.LoadAppFromEnv(os.Getenv)
		if err != nil {
			log.Fatal(err)
		}
		tokens = app
	} else if token != "" {
		tokens = gh.StaticToken(token)
	} else {
		log.Fatal("set RUSUI_GITHUB_TOKEN or GITHUB_TOKEN, or GitHub App credentials")
	}
	api := gh.NewAPI(token, gh.ParseHookIDs(os.Getenv("RUSUI_GITHUB_HOOK_IDS")))
	api.Tokens = tokens
	if u := os.Getenv("RUSUI_GITHUB_API"); u != "" {
		api.BaseURL = u
	}
	// Lease and deadline times sit on the store's clock (ADR 0089 D4).
	clk := engine.NewStoreClock(st)
	if err := clk.Sync(); err != nil {
		log.Fatal("store clock: ", err)
	}
	eng := engine.New(st, p, api, clk)
	if p.HasGitLab() {
		glTok := os.Getenv("RUSUI_GITLAB_TOKEN")
		glSec := os.Getenv("RUSUI_GITLAB_WEBHOOK_SECRET")
		if glTok == "" {
			log.Fatal("policy binds a GitLab.com project; set RUSUI_GITLAB_TOKEN (read_api)")
		}
		if glSec == "" {
			log.Fatal("policy binds a GitLab.com project; set RUSUI_GITLAB_WEBHOOK_SECRET (signing token)")
		}
		eng.GitLab = gl.NewAPI(glTok)
	}
	eng.Secrets = engine.SecretsFromEnv(os.Environ())
	eng.PackageRegistryIssuer = engine.HTTPPackageRegistryIssuer{Durable: os.Getenv("RUSUI_PACKAGE_REGISTRY_TOKEN")}
	if pre, setup, err := engine.ReadPlaneHooks(filepath.Join(filepath.Dir(*pol), "hooks")); err != nil {
		log.Fatal(err)
	} else {
		eng.PreCloneHooks, eng.PreSetupHooks = pre, setup
	}
	if admit, err := engine.ReadAdmitHooks(filepath.Join(filepath.Dir(*pol), "hooks")); err != nil {
		log.Fatal(err)
	} else {
		eng.AdmitHooks = admit
	}
	// Plane publication (ADR 0044) needs the App: implement guests hold no
	// GitHub credential, so the plane is the only publisher.
	var repoTokens *gh.InstallationTokens
	switch os.Getenv("RUSUI_PUBLICATION") {
	case "", "agent":
	case "plane":
		app, ok := tokens.(*gh.InstallationTokens)
		if !ok {
			log.Fatal("RUSUI_PUBLICATION=plane requires GitHub App credentials")
		}
		repoTokens = app
		eng.Publisher = &gh.Publisher{Tokens: app, BaseURL: api.BaseURL, HTTP: api.HTTP}
	default:
		log.Fatal("RUSUI_PUBLICATION must be agent or plane")
	}
	if app, ok := tokens.(*gh.InstallationTokens); ok {
		if p, ok := eng.Publisher.(*gh.Publisher); ok {
			eng.Comments = p
		} else {
			eng.Comments = &gh.Publisher{Tokens: app, BaseURL: api.BaseURL, HTTP: api.HTTP}
		}
	}
	if u := os.Getenv("RUSUI_CORE_URL"); u != "" {
		tok := os.Getenv("RUSUI_CORE_TOKEN")
		if tok == "" {
			log.Fatal("RUSUI_CORE_URL requires RUSUI_CORE_TOKEN")
		}
		eng.Core = core.NewHTTP(u, tok)
	}
	eng.EnvIdleSleep = *envIdleSleep
	eng.HookIDs = api.HookIDs
	eng.SnapshotRoot = filepath.Join(filepath.Dir(*db), "snapshots")
	tlsCert := os.Getenv("RUSUI_TLS_CERT")
	tlsKey := os.Getenv("RUSUI_TLS_KEY")
	planeCA := os.Getenv("RUSUI_PLANE_CA")
	profile, err := envpkg.Profile(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	var machineProfile *ops.MachineProfile
	if profile == envpkg.KindMachine {
		scope, err := store.PlaneID(st)
		if err != nil {
			log.Fatal(err)
		}
		m, reason := machineDriver(os.Getenv, planeCA, scope)
		machineProfile = ops.NewMachineProfile(os.Getenv(envpkg.MachineBackendEnv), reason)
		if reason != "" {
			log.Printf("env: %s; no guest driver configured, sessions are refused", reason)
			eng.GuestRefusal = reason
		} else {
			eng.Container = m
			eng.PublicFence = machineProfile.Refusal
			go machineProfile.Run(ops.MachineProbe{Driver: m, PlaneURL: ops.PlaneBaseURL(*addr, os.Getenv)}, machineProfileRetry)
		}
	} else if rt, err := envpkg.LookRuntime(); err == nil {
		if tlsCert == "" || tlsKey == "" {
			log.Printf("env: container runtime present but RUSUI_TLS_CERT and RUSUI_TLS_KEY unset; container driver disabled")
		} else {
			if d, ok := rt.(envpkg.DockerCLI); ok {
				d.CAFile = planeCA
				rt = d
			}
			scope, err := store.PlaneID(st)
			if err != nil {
				log.Fatal(err)
			}
			eng.Container = envpkg.Container{RT: rt, Image: os.Getenv("RUSUI_GUEST_IMAGE"), CAFile: planeCA, Scope: scope}
		}
	}
	if tlsCert != "" && tlsKey != "" && planeCA == "" {
		log.Fatal("set RUSUI_PLANE_CA with RUSUI_TLS_CERT and RUSUI_TLS_KEY")
	}
	getenv := os.Getenv
	eng.Tree = engine.GitFetcher{
		ProxyURL: ops.GitProxyURL(*addr, getenv),
		CAFile:   planeCA,
		GrantFn: func(repo string) (string, error) {
			tok, _, err := eng.IssuePrepareGrant(repo)
			return tok, err
		},
	}
	eng.ConformanceKey = conformanceKey
	eng.SessionExportKey = sessionExportKey
	eng.ReloadPolicy(p)
	poster := &slackpkg.Poster{
		Token:   os.Getenv("RUSUI_SLACK_BOT_TOKEN"),
		Channel: os.Getenv("RUSUI_SLACK_CHANNEL"),
	}
	logNotify := eng.Notify
	slackQuiet := &slackpkg.Throttle{Window: slackpkg.ExceptionQuiet}
	eng.Notify = func(msg string) {
		logNotify(msg)
		if !slackQuiet.Allow(msg) {
			return
		}
		if err := poster.Exception(msg); err != nil {
			slackQuiet.Forget(msg)
			log.Printf("slack exception: %v", err)
		}
	}
	eng.NotifyRunStart = func(id int64, project string) {
		if err := poster.RunStarted(id, project); err != nil {
			log.Printf("slack run start: %v", err)
		}
	}
	eng.NotifyRunEnd = func(id int64, state string) {
		if err := poster.RunEnded(id, state); err != nil {
			log.Printf("slack run end: %v", err)
		}
	}
	model, err := server.ModelConfigFromEnv(server.PolicyModelEnv(os.Getenv, p))
	if err != nil {
		log.Fatal(err)
	}
	srv := &server.Server{
		Eng:               eng,
		WebhookSec:        os.Getenv("RUSUI_WEBHOOK_SECRET"),
		WorkerSec:         os.Getenv("RUSUI_WORKER_SECRET"),
		OperatorTok:       os.Getenv("RUSUI_OPERATOR_TOKEN"),
		SlackSec:          os.Getenv("RUSUI_SLACK_SECRET"),
		SlackUsers:        slackpkg.ParseUsers(os.Getenv("RUSUI_SLACK_USERS")),
		PolicyPath:        *pol,
		Addr:              *addr,
		Guest:             model.Guest,
		GuestVersion:      os.Getenv("RUSUI_GUEST_VERSION"),
		OTelEndpoint:      os.Getenv("RUSUI_OTEL_ENDPOINT"),
		GuestModel:        model.GuestModel,
		ModelProvider:     model.Provider,
		ModelKey:          model.Key,
		ModelOrigin:       model.Origin,
		MCPGatewayKey:     os.Getenv("RUSUI_MCP_GATEWAY_KEY"),
		GitHubToken:       token,
		GitHubTokens:      tokens,
		AgentGitHubToken:  os.Getenv("RUSUI_AGENT_GITHUB_TOKEN"),
		GitLabWebhookSec:  os.Getenv("RUSUI_GITLAB_WEBHOOK_SECRET"),
		GitLabToken:       os.Getenv("RUSUI_GITLAB_TOKEN"),
		NoCoauthorTrailer: os.Getenv("RUSUI_DISABLE_COAUTHOR_TRAILER") == "1",
		NoSessionTrailer:  os.Getenv("RUSUI_DISABLE_SESSION_TRAILER") == "1",
		GuestHTTPSOnly:    tlsCert != "" && tlsKey != "",
		PreviewBase:       os.Getenv("RUSUI_PREVIEW_BASE"),
		GitCommit:         GitCommit,
		MachineProfile:    machineProfile,
	}
	sessionURL, err := server.ParseSessionURL(os.Getenv("RUSUI_SESSION_URL"))
	if err != nil {
		log.Fatal(err)
	}
	srv.SessionURL = sessionURL
	tenantToks, members, actors, err := server.LoadTenantTokens(os.Getenv("RUSUI_TENANT_TOKENS"))
	if err != nil {
		log.Fatal(err)
	}
	srv.TenantToks = tenantToks
	srv.MemberToks = members
	srv.ActorToks = actors
	if err := srv.CheckTenantTokenOverlap(); err != nil {
		log.Fatal(err)
	}
	oidcConfig, err := oidc.ConfigFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	srv.OIDCSubjects, err = server.LoadOIDCSubjects(os.Getenv("RUSUI_OIDC_SUBJECTS"), oidcConfig.Subject)
	if err != nil {
		log.Fatal(err)
	}
	if err := srv.CheckOIDCSubjectOverlap(); err != nil {
		log.Fatal(err)
	}
	if oidcConfig.Issuer != "" {
		srv.OIDC, err = oidc.NewVerifier(context.Background(), oidcConfig)
		if err != nil {
			log.Fatal(err)
		}
	}
	for _, v := range srv.OIDCSubjects {
		log.Printf("OIDC: issuer vouches for actor %s/%s", v.Tenant, v.Actor)
	}
	if repoTokens != nil {
		srv.RepoTokens = repoTokens
	}
	if err := eng.Recover(); err != nil {
		log.Printf("recover: %v", err)
	}
	if err := srv.FenceOperatorToken(); err != nil {
		log.Fatal(err)
	}
	previewAddr, previewHandler, err := srv.PreviewListener()
	if err != nil {
		log.Fatal(err)
	}
	if previewHandler != nil {
		go func() {
			log.Printf("preview origin %s listen %s", srv.PreviewBase, previewAddr)
			log.Fatal(http.ListenAndServe(previewAddr, previewHandler))
		}()
	}
	go runScheduler(eng, clk)
	log.Printf("rusui %s listen %s api=%s reconcile=%s catch-up=%s apply=%s", Version, *addr, api.BaseURL, engine.ReconcileEvery, engine.CatchUpEvery, engine.ApplyRetryEvery)
	if srv.GuestHTTPSOnly {
		log.Fatal(http.ListenAndServeTLS(*addr, tlsCert, tlsKey, srv.Handler()))
	}
	log.Fatal(http.ListenAndServe(*addr, srv.Handler()))
}

// runScheduler runs the plane-wide timers while this instance holds the
// scheduler lease. Other instances keep trying to claim it each renewal, so
// one of them takes over within a lease length after the holder stops.
// attachmentCacheEvery is how often an instance drops cached attachment
// files whose rows retention removed, possibly on another instance.
const attachmentCacheEvery = 10 * time.Minute

func runScheduler(eng *engine.Engine, clk *engine.StoreClock) {
	lease := engine.NewSchedulerLease(eng.Store)
	// renewLease resyncs the store clock and renews the lease. Gaining the lease
	// retries apply attempts at once, so a new holder reconciles writes a
	// stopped instance left in flight.
	renewLease := func() {
		if err := clk.Sync(); err != nil {
			eng.Notify("store clock: " + err.Error())
		}
		_, had := lease.Held()
		if err := lease.Renew(); err != nil {
			eng.Notify("scheduler lease: " + err.Error())
		}
		if fence, held := lease.Held(); held && !had {
			if err := eng.RetryApplyAttempts(fence); err != nil {
				eng.Notify("apply retry: " + err.Error())
			}
		}
	}
	renewLease()
	renew := time.NewTicker(engine.SchedulerRenewEvery)
	defer renew.Stop()
	refresh := time.NewTicker(engine.RefreshTick)
	reconcile := time.NewTicker(engine.ReconcileEvery)
	catchup := time.NewTicker(engine.CatchUpEvery)
	apply := time.NewTicker(engine.ApplyRetryEvery)
	sched := time.NewTicker(time.Minute)
	sumikaReconcile := time.NewTicker(engine.SumikaReconcileEvery)
	// The attachment cache is per instance, so it syncs without the lease.
	if err := store.SyncAttachmentCache(eng.Store); err != nil {
		eng.Notify("attachment cache: " + err.Error())
	}
	attachCache := time.NewTicker(attachmentCacheEvery)
	defer attachCache.Stop()
	defer refresh.Stop()
	defer reconcile.Stop()
	defer catchup.Stop()
	defer apply.Stop()
	defer sched.Stop()
	defer sumikaReconcile.Stop()
	for {
		var tick <-chan time.Time
		select {
		case <-renew.C:
			renewLease()
			continue
		case <-attachCache.C:
			if err := store.SyncAttachmentCache(eng.Store); err != nil {
				eng.Notify("attachment cache: " + err.Error())
			}
			continue
		case <-refresh.C:
			tick = refresh.C
		case <-reconcile.C:
			tick = reconcile.C
		case <-catchup.C:
			tick = catchup.C
		case <-apply.C:
			tick = apply.C
		case <-sched.C:
			tick = sched.C
		case <-sumikaReconcile.C:
			tick = sumikaReconcile.C
		}
		// Every timer runs only under the lease; a lost lease skips the tick.
		fence, held := lease.Held()
		if !held {
			continue
		}
		switch tick {
		case refresh.C:
			if err := eng.ExpireRefreshOwners(); err != nil {
				eng.Notify("expire owners: " + err.Error())
			}
			if err := eng.ExpireOverdueLeases(); err != nil {
				eng.Notify("expire leases: " + err.Error())
			}
			if _, err := eng.StepRefresh(); err != nil {
				eng.Notify("step refresh: " + err.Error())
			}
		case reconcile.C:
			if err := eng.ReconcileConfigured(); err != nil {
				eng.Notify("reconcile: " + err.Error())
			}
		case catchup.C:
			if err := eng.CatchUpConfigured(); err != nil {
				eng.Notify("catch-up: " + err.Error())
			}
		case apply.C:
			if err := eng.RetryApplyAttempts(fence); err != nil {
				eng.Notify("apply retry: " + err.Error())
			}
		case sched.C:
			if err := eng.StepSchedules(time.Now(), fence); err != nil {
				eng.Notify("schedules: " + err.Error())
			}
			if err := eng.SleepIdleEnvironments(); err != nil {
				eng.Notify("sleep idle environments: " + err.Error())
			}
			if err := eng.ExpireRetainedSessions(); err != nil {
				eng.Notify("expire retained sessions: " + err.Error())
			}
		case sumikaReconcile.C:
			if err := eng.ReconcileSumika(); err != nil {
				eng.Notify("Sumika reconcile: " + err.Error())
			}
		}
	}
}

func missingRequiredSecrets(getenv func(string) string) []string {
	var miss []string
	for _, k := range []string{"RUSUI_WEBHOOK_SECRET", "RUSUI_WORKER_SECRET", "RUSUI_SLACK_SECRET"} {
		if getenv(k) == "" {
			miss = append(miss, k)
		}
	}
	return miss
}

// openPlaneStore opens RUSUI_STORE_URL when set (PostgreSQL, ADR 0089 D2),
// else the SQLite file at dbPath. Attachment files stay beside dbPath.
func openPlaneStore(dbPath, storeURL string) (*store.Store, error) {
	if storeURL == "" {
		return store.Open(dbPath)
	}
	if !store.IsPostgresURL(storeURL) {
		return nil, fmt.Errorf("RUSUI_STORE_URL must be a postgres:// or postgresql:// URL")
	}
	st, err := store.Open(storeURL)
	if err != nil {
		return nil, err
	}
	st.Dir = filepath.Dir(dbPath)
	return st, nil
}

// machineProfileRetry is the wait between machine_profile runs until one
// passes; until then /readyz is not ready and public work is refused.
const machineProfileRetry = 2 * time.Minute

// machineDriver is the machine profile's driver (ADR 0094), or why the
// runner cannot provide the profile. There is no fallback to container.
func machineDriver(getenv func(string) string, planeCA, scope string) (envpkg.Machine, string) {
	if getenv("RUSUI_TLS_CERT") == "" || getenv("RUSUI_TLS_KEY") == "" {
		return envpkg.Machine{}, "isolation profile machine: RUSUI_TLS_CERT and RUSUI_TLS_KEY are unset"
	}
	b, err := envpkg.LookMachineBackend(getenv(envpkg.MachineBackendEnv))
	if err != nil {
		return envpkg.Machine{}, "isolation profile machine: " + err.Error()
	}
	return envpkg.NewMachine(b, getenv("RUSUI_GUEST_IMAGE"), planeCA, scope), ""
}
