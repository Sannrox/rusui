# Configuration reference

Authoritative behavior is `cmd/rusui`, `cmd/rusui-runner`, `internal/policy`,
and `internal/server`. Intent: [ARCHITECTURE.md](../ARCHITECTURE.md).

## `rusui` flags

| Flag | Default | Meaning |
| --- | --- | --- |
| `-addr` | `127.0.0.1:8080` | Listen address. Not restricted to loopback. |
| `-db` | `rusui.db` | SQLite path. `RUSUI_STORE_URL` overrides it. |
| `-policy` | `policy.yaml` | Policy file. Reloaded by Slack `reload` or process restart. |
| `-env-idle-sleep` | `5m` | Sleep managed container environments after this idle period; `0` disables automatic sleep. A live terminal write lease, preview grant, queued turn, or operator pin (`rusui pin`) keeps the environment awake. Unpin restores idle sleep. Pin is a state on the same environment, not a second environment kind. Opening the terminal, minting or using a preview, or sending a prompt wakes the same environment. |
| `-allow-insecure` | false | Start without webhook, worker, and Slack secrets (warns). |
| `-version` | false | Print version and exit. |

Subcommand `rusui diagnose [-policy PATH] [-addr ADDR] [-url URL]` prints a
JSON topology report (`ready` / `misconfigured` / `unavailable`) and exits
0 only when every blocking check is ready. It checks the configured model
provider with an authenticated no-op `GET /v1/models` request; it does not
generate a response or print secret values. Unattended work on a public
repository uses the container driver; a missing Docker or Podman CLI makes
the `runtime` check `unavailable` and the report not ready
([ADR 0022](decisions/0022-public-repo-isolation.md)).

Policy tools run locally and do not start the server:

```bash
rusui policy init [-file policy.yaml]
rusui policy explain -repo OWNER/REPO [-policy policy.yaml] [-db rusui.db]
rusui policy simulate review -repo OWNER/REPO -item NUMBER [-policy policy.yaml] [-db rusui.db]
```

`policy init` creates the conservative operator starter file and refuses to
overwrite an existing file. `policy explain` prints effective repository and
project values with their source, plus global and project pauses and the
current UTC-day review count. `policy simulate review` applies the same pure
policy and pause and budget checks used by the server to a prospective review.
It reads the SQLite database in read-only mode. It does not contact GitHub,
admit a job, or start a guest. It does not inspect whether the item is already
queued or whether another turn holds the project lease cap. If the database
path does not exist, the explanation reports an empty pause and count state;
pass the server's actual `-db` path to include durable state.

`rusui demo [-dir DIR] [-keep]` runs a disposable sample session and prints
a labeled sample receipt. It uses an isolated state directory, a fixture
issue, and a deterministic process driver. It does not read GitHub, Slack,
or model credentials, and it does not use the operator's working
repository. Default state is a unique temp directory. `-dir PATH` creates
a unique `rusui-sample-demo-*` child under PATH and never deletes PATH.
The owned directory is removed unless `-keep`. Walkthrough:
[tutorial.md](tutorial.md#sample-demo-no-github-no-model).

`rusui drain -url URL -token TOKEN` POSTs `/drain` (worker auth), pauses new
claims, and lists leased turns. `rusui resume [-project P]` POSTs `/resume`
(worker auth) and lifts that pause. `rusui top` lists session id, environment
state, declared size, and one live CPU and memory sample for ready managed
container environments the operator can read. Sleeping, archived, and process
environments show that state without a live sample. `rusui archive SESSION`
sleeps that session's environment, clears a pin, and refuses prompts until `rusui unarchive SESSION`.
`rusui pin SESSION` keeps the same environment awake across idle sleep until `rusui unpin SESSION`; it is not a second environment kind.
`rusui preview SESSION_ID -service NAME` mints a preview-origin URL (`?g=` grant)
for a declared service when it is healthy. `-port PORT` is the operator-only
raw mint and records no service name. The flags are mutually exclusive. Unset
preview origin, unknown session, environment not ready after wake, undeclared
or portless or unhealthy service, and port out of range are explicit errors
and mint nothing. `.rusui/services.yaml` may declare `port` (1024–65535) and
`health` (an absolute HTTP path). Unknown keys fail closed. A missing file is
an empty list.
`rusui share SESSION_ID -service NAME` mints an operator-invited share grant
for one declared service when project `share` is true. `-ttl` is `1h` (default),
`4h`, or `24h`. The command prints a preview-origin URL. `-list` prints live
grants (token hash, service, port, expiry; secret omitted). `-revoke HASH`
ends one live grant. Overlay cannot enable sharing. Guest, worker, and turn
cannot mint. Raw `-port` stays operator-grant-only. Rotation of
`RUSUI_OPERATOR_TOKEN` ends outstanding share grants.
`rusui restore -db PATH` restores a copied
database offline and prints its inventory. On PostgreSQL, set
`RUSUI_STORE_URL` instead of `-db`; setting both fails. Do not open `rusui.db` while the
plane holds it.
`rusui diagnostics` writes a redacted bundle (`diagnostics.json`).
`rusui receipt [-url URL] [-token TOKEN] [-format md|json] [-out DIR] SESSION_ID`
writes a versioned JSON and Markdown copy of that session's latest completed
review. Default stdout is Markdown for pasting onto a pull request. `-out DIR`
writes `r{id}.json` and `r{id}.md`. The files are regenerated from SQLite; they
are not recovery inputs and do not authorize GitHub writes. They are unsigned.
`rusui export-session [-url URL] [-token TOKEN] [-ttl 24h] [-out FILE] SESSION_ID`
writes a signed operator session bundle of receipts and transcript metadata
([ADR 0100](decisions/0100-signed-portable-session-export.md)). Default stdout
is JSON. `-out FILE` writes mode 0600. Prompt bodies, live grants, tokens,
workspace bytes, guest handles, and terminal leases stay off the bundle.
`rusui import-session [-url URL] [-token TOKEN] -project SLUG FILE`
posts that bundle and prints the minted session id. Import verifies MAC,
expiry, and policy admit of the source plane, then mints a new session. It
does not keep the source session id or restore leases, grants, terminals, or
guest handles. `rusui restore` stays plane recovery.
`rusui compat-conformance [-dir DIR]` runs the 1.0 compatibility checks
and prints JSON bound to this binary's commit and schema. `-list-tests`
prints the `go test -run` pattern for the tests the surfaces map to.
Upgrade procedure: [upgrade.md](upgrade.md).
Compatibility contract: [compatibility.md](compatibility.md).
Independent HTTP+SSE client: [independent-client.md](independent-client.md).

`rusui replay SESSION_ID TURN_ID` rebuilds a Shikigami schema-v1 replay
manifest from that turn's flight record, re-runs against the recorded
snapshot with external effects denied, and prints the comparison
(`POST /sessions/{id}/turns/{tid}/replay`). Object parts the caller cannot
read stay omitted. Retention follows the session.

## `rusui-runner` flags

| Flag | Default | Meaning |
| --- | --- | --- |
| `-url` | `http://127.0.0.1:8080` | Plane base URL. |
| `-repo` | (required) | `owner/name` to claim. |
| `-token` | `$RUSUI_WORKER_SECRET` | Bootstrap bearer token. |
| `-name` | `local` | Runner name. |
| `-driver` | (required unless `-acp`) | Process driver command (space-separated). |
| `-acp` | false | Host one ACP turn with the plane's guest (Grok or Claude Code) instead of the process driver. |
| `-ca` | `$RUSUI_PLANE_CA` | Plane CA; required for an `https` plane URL (setup-generated TLS). |
| `-once` | false | Claim at most one turn and exit. |
| `-version` | false | Print version and exit. |

Need `-repo` and `-driver`, or `-repo` and `-acp`.

The runner logs claimed session/turn IDs and, when there is no assignment,
reports `no queued turn`, a policy/lane restriction, pause, or lease/review
budget. With `-once`, claim and turn errors exit non-zero; an empty queue is
reported and exits successfully.

## Environment variables

| Variable | Required | Notes |
| --- | --- | --- |
| `RUSUI_GITHUB_TOKEN` or `GITHUB_TOKEN` | **Yes** unless App env is set | Server exits if both empty and App id is unset |
| `RUSUI_GITHUB_APP_ID` | GitHub App intake | Installation tokens instead of a PAT |
| `RUSUI_GITHUB_APP_PRIVATE_KEY` or `RUSUI_GITHUB_APP_PRIVATE_KEY_FILE` | GitHub App intake | PEM; never commit |
| `RUSUI_GITHUB_APP_INSTALLATION_ID` | GitHub App intake | Installation on the bound repository |
| `RUSUI_WEBHOOK_SECRET` | **Yes** unless `-allow-insecure` | GitHub + generic event HMAC |
| `RUSUI_WORKER_SECRET` | **Yes** unless `-allow-insecure` | Runner / job bearer |
| `RUSUI_CONFORMANCE_KEY` | for generic ACP guests | Hex HMAC key, generated by `rusui setup`, that signs and verifies ACP conformance receipts ([ADR 0082](decisions/0082-signed-conformance-receipts.md)). Unset admits no generic ACP guest. Replacing it invalidates every receipt. |
| `RUSUI_SESSION_EXPORT_KEY` | for operator session export/import | Hex HMAC key, generated by `rusui setup`, that signs and verifies portable session bundles ([ADR 0100](decisions/0100-signed-portable-session-export.md)). Unset refuses both verbs. Distinct from `RUSUI_CONFORMANCE_KEY`, the operator token, the worker secret, and TLS. Replacing it invalidates outstanding bundles. The key is never written into the bundle, diagnostics, hook logs, or transcripts. |
| `RUSUI_OPERATOR_TOKEN` | static operator token for console and CLI break-glass access | Distinct from worker; unset keeps console HTML and attachment disabled ([ADR 0012](decisions/0012-operator-access.md)). Binds to tenant `default` ([ADR 0076](decisions/0076-tenant-isolation.md)). |
| `RUSUI_TENANT_TOKENS` | no | JSON object of `tenant_id` to operator bearer, or of `tenant_id` to a map of actor id to bearer, or a path to that file. Each token lists, decides, reviews, retries, dispositions, and measurements only for that tenant. User-mode transcripts are visible only to the creating actor. The `default` key is refused; duplicate token values and overlap with the operator token or worker secret fail closed. |
| `RUSUI_OIDC_ISSUER` | no | Optional OIDC issuer for CLI operator tokens; HTTPS required except loopback HTTP. Requires audience, client ID, subject, and optional space-separated scopes. |
| `RUSUI_OIDC_AUDIENCE` | no | OIDC API audience validated on every bearer. |
| `RUSUI_OIDC_CLIENT_ID` | no | Public OIDC client ID used by `rusui login`. |
| `RUSUI_OIDC_SUBJECT` | no | Exact OIDC subject bound to the single rusui operator. |
| `RUSUI_OIDC_SUBJECTS` | no | JSON object, or a path to one, mapping each further OIDC `sub` to `{"tenant": "<tenant_id>", "actor": "<actor id>"}` ([ADR 0088](decisions/0088-issuer-vouched-subjects.md)). Requires the OIDC settings above. A mapped subject is an operator for that tenant and actor only; its approval decisions, retries, and dispositions record the actor and the token's `act` service, never the `sub`. Its tokens must carry `iat` and `exp` at most one hour apart, and are refused once the issuer's keys go one hour without a successful fetch. A subject equal to `RUSUI_OIDC_SUBJECT`, two subjects on one tenant and actor, or the `default`/`default` pair fail closed at start. |
| `RUSUI_OIDC_SCOPES` | `openid` | Space-separated scopes requested by `rusui login`. |
| `RUSUI_SLACK_SECRET` | **Yes** unless `-allow-insecure` | Slack HMAC |
| `RUSUI_STORE_URL` | no | A `postgres://` or `postgresql://` URL. Overrides `-db` and opens PostgreSQL for the redundant topology ([upgrade.md](upgrade.md#postgresql-store)). Unset keeps SQLite at `-db`. |
| `RUSUI_GITHUB_API` | no | Default `https://api.github.com` |
| `RUSUI_GITHUB_HOOK_IDS` | for reconcile | `owner/repo=hookid`, comma-separated |
| `RUSUI_GITLAB_TOKEN` | when policy binds `gitlab:` | `read_api` Issues API; Guest project access token or dedicated Guest account. Required to start if any GitLab.com project is bound. Never given to guests. |
| `RUSUI_GITLAB_WEBHOOK_SECRET` | when policy binds `gitlab:` | GitLab signing token (`whsec_…`). Required to start if any GitLab.com project is bound. No `X-Gitlab-Token` fallback. |
| `RUSUI_SLACK_USERS` | for inbound Slack | Empty allowlist → 403 |
| `RUSUI_SLACK_BOT_TOKEN` | optional outbound | Exception and run-session `chat.postMessage` |
| `RUSUI_SLACK_CHANNEL` | optional outbound | Exception and run-session channel |
| `RUSUI_TLS_CERT` / `RUSUI_TLS_KEY` | container and machine guests | Plane TLS identity. Unset disables the container driver; on the machine profile it refuses every session. |
| `RUSUI_PLANE_CA` | container and machine guests | CA file mounted at `/usr/local/share/ca-certificates/rusui-plane.crt` in a container, and passed to the machine backend's `create`. |
| `RUSUI_GUEST_IMAGE` | container and machine guests | Guest image identity. Empty fails closed. |
| `RUSUI_ISOLATION_PROFILE` | no | `container` (default) or `machine` ([ADR 0094](decisions/0094-guest-kernel-isolation-profile.md)). Read by `rusui` and `rusui-runner`; any other value exits. `machine` runs each environment in its own virtual machine through `RUSUI_MACHINE_BACKEND` and never falls back to `container` or `process`: `rusui-runner` refuses `-driver` at start and fails any turn that is not a machine guest before it starts. Change it only by the ADR 0094 D6 procedure: drain, expire every environment, restart. |
| `RUSUI_MACHINE_BACKEND` | with `machine` | Path of the operator backend program ([Machine backend](#machine-backend)). Unset, missing, or not executable: the runner logs why, configures no guest driver, and refuses every session with that reason in its setup output. |
| `XAI_API_KEY` or `RUSUI_XAI_API_KEY` | model proxy (Grok) | Plane secret; never copied into the guest. |
| `RUSUI_ANTHROPIC_API_KEY` or `ANTHROPIC_API_KEY` | model proxy (Claude Code) | Plane secret, sent upstream as `x-api-key`; never copied into the guest. |
| `RUSUI_GUEST` | no | `grok` (legacy default), `claude`, `codex`, or `shikigami` ([ADR 0025](decisions/0025-provider-boundary.md), [ADR 0060](decisions/0060-shikigami-acp-guest-pin.md)). `shikigami` runs ACP with a per-session state store outside the workspace; the binary must be on `PATH`. |
| `RUSUI_GUEST_VERSION` | no | Pinned guest version recorded on a Turn measurement when set. Unset stays unknown. |
| `RUSUI_OTEL_ENDPOINT` | no | Optional collector URL. Unset: measurements stay on the plane and nothing is exported. A collector that is down does not fail the Turn. An exported `turn` span joins a valid inbound `traceparent` when one was present at admit. |
| `RUSUI_GUEST_MODEL` | Claude or shikigami guest | Claude sends the id as `ANTHROPIC_MODEL` and requires it for readiness. Shikigami uses the id in its HTTP configuration; omitted or `auto` selects `gpt-4.1-mini` in the pinned adapter. A model list does not prove this id can prompt. The Grok harness does not take this id. |
| `RUSUI_MODEL_UPSTREAM` | for model calls | http(s) URL of the admitting gateway or CLI proxy. Unset refuses model calls (HTTP 503); a provider key does not fall through to a provider default. With it set, the provider key may be empty. |
| `RUSUI_AGENT_GITHUB_TOKEN` | ignored | Guests never receive a GitHub credential ([ADR 0080](decisions/0080-turns-propose-writes-go-through-actions.md)). Kept so existing configs start. |
| `RUSUI_PUBLICATION` | no | `plane` is required for GitHub writes ([ADR 0044](decisions/0044-plane-publishes-from-turn-result.md), [ADR 0080](decisions/0080-turns-propose-writes-go-through-actions.md)). It needs GitHub App credentials or the plane exits. Implement guests hold no credential; Complete records `write.propose`; `POST /sessions/{id}/write-actions` applies it as the App. `agent` records proposals that cannot be applied. |
| `RUSUI_CORE_URL` | no | Core HTTP/JSON base URL for definition drafts ([ADR 0084](decisions/0084-core-draft-actions.md)). Draft RPCs are experimental on core (`SEKAI_EXPERIMENTAL_RPCS`). Unset: Complete still records `core.draft`; apply refuses. The guest never receives this URL. |
| `RUSUI_CORE_TOKEN` | with `RUSUI_CORE_URL` | Plane-held bearer for `RUSUI_CORE_URL`. Required when the URL is set. Never injected into the guest. |
| `RUSUI_PACKAGE_REGISTRY_TOKEN` | when `package_registry` is named | Plane-held durable issuer credential ([ADR 0097](decisions/0097-package-registry-guest-identity.md)). The guest receives only a minted token. Unset fails the turn closed if the audience is named. Never injected into the guest. |
| `RUSUI_MCP_GATEWAY_KEY` | when `defaults.mcp_gateway` is set | HMAC secret the plane MCP proxy uses to sign the subject token it presents to the gateway. Unset refuses gateway-mode calls (HTTP 503). Never injected into the guest. |
| `RUSUI_DISABLE_COAUTHOR_TRAILER` | no | `1` drops `Co-authored-by: rusui <noreply@rusui.invalid>` from agent commits. |
| `RUSUI_DISABLE_SESSION_TRAILER` | no | `1` drops `Rusui-Session: <session id>` from agent commits. |
| `RUSUI_SESSION_URL` | no | Template that makes the `Rusui-Session` trailer a link: an absolute `https` URL with exactly one `{session}` in its path, replaced by the session id, for example `https://<plane origin>/console/sessions/{session}`. Userinfo, a query or a fragment fail startup. Unset, the trailer is the session id. Attribution only; the URL grants no access. |
| `SUMIKA_SOCK` | local interactive profile | Optional same-user Unix socket path; otherwise Sumika's per-user default path is used. |
| `RUSUI_PREVIEW_BASE` | no | Absolute preview origin, e.g. `http://127.0.0.1:8090`. Must be a different loopback origin from `-addr` ([ADR 0012](decisions/0012-operator-access.md) D5). Unset: mint refuses. When set, `rusui` serves `PreviewHandler` on that host:port beside the plane; it is never mounted on the plane mux. |

### Machine backend

On the `machine` profile, `rusui` and `rusui-runner` run `RUSUI_MACHINE_BACKEND` once per operation, by argv and never through a shell ([ADR 0094](decisions/0094-guest-kernel-isolation-profile.md) D2). rusui ships no backend.

| Invocation | Input | Must |
| --- | --- | --- |
| `create` | spec JSON on stdin: `name`, `image`, `cpu_millis`, `memory_bytes`, `ca_file`, `hosts` (`[{"name","address"}]`) | Boot a machine with no network device, the CA mounted, and the host names resolved; print the handle. A second `create` of a name prints the same handle. |
| `stop HANDLE` | | Stop the machine, keep its disk. A stopped machine succeeds. |
| `start HANDLE` | | Boot the same machine and disk. |
| `remove HANDLE` | | Delete the machine and disk. A missing machine succeeds. |
| `exec HANDLE ARGV...` | guest stdin | Run `ARGV` in the guest with stdin and stdout attached; exit with its status. Each guest environment value `NAME=V` arrives as `RUSUI_GUEST_ENV_NAME=V` in the backend's environment, never on argv. |

`stop`, `start`, and `remove` exit 3 for a handle this backend did not issue. When `start` does, or an environment row's driver kind is not the runner's profile, the environment expires without another driver call, its receipt records why and names the handle, and the old machine or container is left for the operator to remove; the session's next turn materializes a new environment. When a turn's lease holder stops heartbeating, its container or machine guest is stopped before the turn is requeued; the turn stays leased until that stop succeeds, one recovery pass owns each stop, and the retried turn wakes the guest. Every operation except `exec` is killed after five minutes. The backend's stderr, and the guest command's under `exec`, go to the runner log; `exec`'s stdout is the guest stream. The guest image needs `/bin/sh` and `tar`.

The `machine_profile` check verifies these machines on this host (ADR 0094 D4). It creates two throwaway machines and is ready only when, for each, a guest link fetches the plane `/healthz` over TLS verified against the mounted CA; `/sys/class/net` lists only `lo`; direct dials to a public address, cloud metadata, the host's addresses and default gateway, and the other machine all fail; a process named with a marker sent over `exec` stdin is absent from the host's `/proc` while PID 1 and another user's process are readable; the boot id differs from the host's and the other machine's; and `stop`, `start`, and `remove` succeed twice with a file kept across `stop`. Both machines are removed either way. Each guest probe is bounded by 30 seconds. The guest image needs `node` for the probes. `rusui diagnose` runs the check; the plane runs it at start and every two minutes until it passes, and `GET /readyz` reports its latest result with the backend's path and `sha256:` digest, not ready until it passes. Until then a session on a `visibility: public` repository is refused with the reason in its setup output, and no environment is created.

On a `machine` environment the workspace list, file read, export, upload, diff, preview, port-forward, and terminal surfaces answer `409 not available on the machine isolation profile`.

### Model upstream

The guest only ever holds its guest grant; the plane model proxy strips
it and sends the operator's credential upstream. Model calls leave only
through `RUSUI_MODEL_UPSTREAM`: an admitting gateway or a **CLI proxy**
that uses your own CLI login on the plane host, such as
[CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI). The provider
key, if set, is forwarded as the gateway credential. Unset, or a
gateway that is stopped or refuses, is a refusal, not a provider
completion. A provider key alone does not admit.

Upstream failures answer 502 and are logged without the provider key, the
guest grant, or `RUSUI_MODEL_UPSTREAM` itself, which may carry a gateway
credential.

```bash
RUSUI_GUEST=claude
RUSUI_GUEST_MODEL=grok-4.6                     # id the guest puts in the body
RUSUI_MODEL_UPSTREAM=http://127.0.0.1:8317     # CLI proxy on the plane host
RUSUI_ANTHROPIC_API_KEY=<the proxy's client key>
```

`RUSUI_GUEST` names the provider (`grok`, `claude`, `codex`, or
`shikigami`). The runner creates a private temporary guest home outside the
workspace for each turn and removes it after the guest stops, for process
and container drivers. `HOME`, Codex's `CODEX_HOME`, and Claude's
`CLAUDE_CONFIG_DIR` use that home, so configuration a guest writes there
never reaches a later turn. Provider credentials and state are not part of
the repository or its snapshots.
Codex refuses a workspace containing `.codex` before spawning; for process
workspaces, the check also covers ancestors through the repository root.
Claude loads only the fresh user settings and the plane's explicit settings;
project/local settings and repository MCP configuration are excluded.
An unavailable or unconfirmed home refuses the guest start.

Shikigami's `--state` conversation store is kept per session, so a
follow-up turn loads the stored conversation. Its configuration is passed
per turn with `--config`, so the store holds no configuration the guest
runs. A process workspace keeps it beside the workspace in
`<workspace>.guest/<session>`; a container keeps `/tmp/rusui-state-s<session>`
inside the guest. Both are removed with the environment, not on archive, so
an unarchived session continues its conversation. A linked or foreign store
refuses the guest start. A turn without a session environment keeps state
in its temporary home. Grok and Codex keep their stores in the temporary
home and do not retain conversation history between turns.

When a session has a stored cursor, the turn records a `resume` action:
`succeeded` when Codex or an ACP guest loaded the stored conversation, and
`refused` when it started a new provider conversation with only the current
plane prompt. The turn measurement keeps the same outcome. Claude does not
resume ([ADR 0025](decisions/0025-provider-boundary.md)).

The pinned CLIs are Grok `agent` at ACP protocolVersion 1, Claude Code
2.1.283 over `stream-json`, `codex app-server` at
`app-server-2026-04-15`, and shikigami ACP. The runner replaces shikigami's
registry `--state ./state` argument with the session state path. It also
writes explicit shikigami HTTP configuration to the temporary home, using the
plane model URL, `RUSUI_GUEST_MODEL` (or `auto` when omitted), and an
allowlist containing only the plane model host. Local governance parks mutating tools for the plane
permission decision. The turn grant stays in the process environment.
The reference image builds pinned shikigami 2.0.0 source with a small HTTP
client patch to add the mounted plane CA through `SHIKIGAMI_EXTRA_CA_CERTS`;
public WebPKI roots remain available.

An explicit `RUSUI_GUEST` selects the model proxy dialect. When it is unset
and every project has the same explicit built-in guest default, the plane uses that
guest for model credentials and proxy dialect. Mixed, generic ACP, or legacy project
defaults retain the legacy environment selection. Fresh setup therefore uses
shikigami with OpenAI credentials without adding `RUSUI_GUEST`.

`RUSUI_GUEST` names the legacy harness (the guest process and the proxy
protocol). `RUSUI_GUEST_MODEL` names the model id. `RUSUI_MODEL_UPSTREAM`
names where the plane forwards the body. Those three are independent:
naming a model does not change the harness, and changing the harness
does not invent a model id. For Claude, the plane copies the id into
`ANTHROPIC_MODEL` and into `ANTHROPIC_DEFAULT_OPUS_MODEL`,
`ANTHROPIC_DEFAULT_SONNET_MODEL`, and `ANTHROPIC_DEFAULT_HAIKU_MODEL`.
Without the tier variables, Claude's own compaction and subagent calls
pick a default model on the gateway. `rusui diagnose` can report
`model_upstream: ready` from `GET /v1/models` while `model_guest` is
`unavailable` because that id returned HTTP 429. A model list is not
proof the guest can prompt. Do not start unattended Claude work until
`model_guest` is ready.

Run a CLI proxy on loopback with its own client key; rusui does not ship
or manage it. Whether a subscription may be used this way for automated
work is set by the provider's terms, not by rusui.

With plane TLS, every client of an `https` plane URL (`rusui-runner`, `rusui run`, `rusui review`, `rusui receipt`, `rusui export-session`, `rusui import-session`, `sessions`, `logs`, `approvals`, `approve`, `prompt`, `drain`) trusts `RUSUI_PLANE_CA`.

GitHub token: read-only. Do not give it to the runner or the model.
Guest `XAI_API_KEY` and git HTTP auth are the guest grant. Implement
sessions also use the grant for git, limited to `rusui/<session>/*`.
GitHub writes are operator `POST /sessions/{id}/write-actions`
([ADR 0080](decisions/0080-turns-propose-writes-go-through-actions.md)).
Definition drafts are operator `POST /sessions/{id}/draft-actions`
([ADR 0084](decisions/0084-core-draft-actions.md)).

Agent commits in `run` and `scheduled` sessions carry both trailers
([ADR 0015](decisions/0015-agent-publication.md) D3). The runner installs a
`commit-msg` hook through `core.hooksPath` that first runs the repository's
own hooks, then adds any trailer not already present. Trailers are
attribution only; a commit made with `--no-verify` or outside the session
will not carry them.

### Run turn results

The runner gives each run-turn guest `RUSUI_RESULT`, a file path. The
agent writes one JSON object there: `{"pull_request": N}`,
`{"draft": {...}}`, or `{"blocked_reason": "..."}`. Prose is not a
result; a turn without one fails closed. The plane records its own
outcome: `published` only when GitHub shows pull request N at the
workspace `HEAD`, `proposed` when the turn asked to write or draft,
otherwise `unconfirmed` for a claimed pull request or `blocked` for a
reported reason. See [ARCHITECTURE.md](../ARCHITECTURE.md#process-boundary).

## HTTP

| Method | Path | Auth |
| --- | --- | --- |
| `GET` | `/healthz` | none; body `ok` |
| `GET` | `/readyz` | none; JSON topology report, including a `store` check that fails when the store does not answer within 2s, and on the `machine` profile the latest `machine_profile` check with the backend path and digest; 200 ready / 503 not ready |
| `GET` | `/auth/oidc` | public OIDC client metadata; 404 when disabled |
| `GET` | `/auth/oidc/session` | validate operator bearer; 204 when accepted, 401 when refused |
| `POST` | `/projects/{slug}/sessions` | operator or worker token; JSON `kind` `run` (prompt) or `local`; optional `attachments` `[{name, content}]` as base64 on `run`, same kinds and caps as follow-up turns; optional `patch` as base64 git patch on `run` (32 MiB, applied after snapshot prepare, not in `source_hash`); optional `Idempotency-Key`; 201 `{session_id, kind}` for `local`, `{session_id, kind, snapshot_hit, source_hash}` for `run` (`snapshot_hit` is whether workspace prepare reused a snapshot); unknown `kind` is 400 |
| `GET` | `/sessions` | operator or worker token; session list (`rusui sessions`); optional `project` and `limit`; `include=stats` adds `usage.cpu_millis` and `usage.memory_bytes` from one container-runtime sample for each ready managed environment (`rusui top`); sleeping, archived, and process environments omit `usage` |
| `GET` | `/sessions/{id}` | operator or worker token; session detail without environment receipt history; `cancelled`, `pinned`, `execution_mode`, `act`, `tools` (active ACP kinds), `services` (name, port, starting/healthy/unhealthy/exited), `services_error` when `.rusui/services.yaml` is invalid, and `publication` (repo, pull request, SHA) once a turn published (`rusui sync`); 404 unknown, foreign-tenant, revoked grant, or another member's user-mode session |
| `GET` | `/sessions/{id}/read` | operator token; durable transcript, console file diff, and declared services; no terminal |
| `GET` | `/sessions/{id}/read/follow` | operator token; SSE of the transcript then live `entry` / `state` / `turn` / `service` until completed, failed, or cancelled; query `after=<seq>` resumes without a gap or a repeat; worker token is 401 |
| `GET` | `/sessions/{id}/logs` | operator or worker token; action receipts for the session |
| `GET` | `/sessions/{id}/turns/{tid}/flight` | operator or worker token; flight record for that turn with snapshot parts the caller cannot read omitted (`rusui replay` uses the replay route) |
| `POST` | `/sessions/{id}/turns/{tid}/replay` | operator or worker token; rebuild a Shikigami schema-v1 manifest and re-run the turn against the recorded snapshot (optional JSON `snapshot` override); external effects are denied; reports object-revision divergence |
| `GET` | `/sessions/{id}/terminal` | operator, worker, or turn token; current environment terminal output; not the transcript |
| `GET` | `/sessions/{id}/envlog` | operator token; last pre-clone, pre-setup, setup, resume, and service output of the session's environment (`rusui envlog`); each capture keeps its last 1 MiB; optional `kind` (`pre-clone`/`pre-setup`/`setup`/`resume`/`service`), `name`, and `omit-body=1` so a list does not materialize bodies |
| `GET` | `/sessions/{id}/receipt` | operator or worker token; versioned JSON review receipt (`rusui receipt`); includes `workspace.put`, `preview.mint`, `preview.share`, and `preview.comment` session actions; Markdown when `Accept: text/markdown` or `?format=md`; 404 unknown session or no completed review |
| `GET` | `/sessions/{id}/export-session` | operator token; signed session bundle (`rusui export-session`); optional `ttl` duration (default 24h); 409 when `RUSUI_SESSION_EXPORT_KEY` is unset; 404 unknown session |
| `POST` | `/import-session` | operator token; body is a signed bundle; query `project` required; mints a new session (`rusui import-session`); does not restore leases, grants, or guest handles; 409 when the key is unset or the source plane is not admitted; 400 bad MAC, missing/expired expiry, or malformed bundle |
| `POST` | `/sessions/{id}/workspace` | operator token; multipart `file` plus `path` query; 32 MiB cap; workspace-relative only; appends a `workspace.put` action receipt with the destination path, not the file bytes |
| `GET` | `/sessions/{id}/workspace` | operator token; JSON `{names}` for one workspace directory (`rusui ls`); file bytes (`application/octet-stream`, 32 MiB cap) when `path` is a regular file (`rusui get`); optional `path` query; omitted `path` is the top level; path escape is 400; replaced `/workspace` and a missing environment are 409 |
| `GET` | `/sessions/{id}/workspace/export` | operator token; tar of environment git HEAD plus uncommitted files (`rusui sync -workspace`, and the same command with `-follow`); 404 unknown; 409 cancelled, archived, unpublished, or environment missing |
| `POST` | `/sessions/{id}/preview` | operator token; JSON `service` (declared name) or `port` (1024-65535), mutually exclusive; wakes the environment; named mint requires a healthy declared port; raw `-port` records no service name; 200 `{url}` on the preview origin with `?g=` (`rusui preview`); appends a `preview.mint` action receipt with session, port or service, and expiry, not the grant token; 404 unknown session; 409 not ready, undeclared/portless/unhealthy service, or preview origin unset/not isolated |
| `POST` | `/sessions/{id}/share` | operator token; project `share: true`; JSON `service` (declared name) and optional `ttl` (`1h`, `4h`, `24h`, default `1h`); wakes the environment; named mint requires a healthy declared port; raw `port` is operator-grant-only (400); 200 `{url}` on the preview origin with `?g=` (`rusui share`); appends a `preview.share` action receipt with session, service, port, class, and expiry, not the grant token; 404 unknown session; 409 sharing disabled, not ready, undeclared/portless/unhealthy service, or preview origin unset/not isolated |
| `GET` | `/sessions/{id}/share` | operator token; live unexpired unrevoked share grants as JSON `[{token_hash,service,port,expires_at}]`; secret omitted |
| `DELETE` | `/sessions/{id}/share/{hash}` | operator token; revoke one live share grant; 204; 404 unknown, already revoked, or operator-class hash |
| `GET` | `/sessions/{id}?include=receipts[&receipt_after_id={id}][&process_receipt_after_id={id}]` | operator or worker token; up to 100 environment and 100 local process receipts in ID order; follow `environment_receipts_next_after_id` and `process_receipts_next_after_id` when present |
| `GET` | `/sessions/{id}?view=review-status&turn_id={turn}` | operator or worker token; compact turn state and revisions for polling |
| `POST` | `/reviews` | operator or worker token; request one bound pull-request review (`rusui review`); tenant operators only for repositories of their tenant |
| `POST` | `/results/{id}/dispositions` | operator token; JSON `disposition` (`useful`/`neutral`/`harmful`), optional `wrong_finding`, `note` (4 KiB), and `seconds` (non-negative integer; omit means unknown) for review result `{id}` (`rusui disposition`); 404 unknown or foreign-tenant result |
| `GET` | `/dispositions/comment-gate` | operator token; trailing 20 disposed shadow results against the ADR 0038 D6 comment thresholds, plus known supervision seconds per repository and deciding actor, scoped to the caller's tenant |
| `GET` | `/inbox` | operator token; latest result of each review session for the caller's tenant with state, latest disposition, and per-repository review budget (`rusui inbox`); only results needing a disposition unless `all=1`; 400 for another `all` value |
| `POST` | `/retry` | operator token; JSON `target` `OWNER/REPO` (every failed review job) or `OWNER/REPO#ITEM` (one); same as Slack `retry` (`rusui retry`); 409 when the item has no failed review job; tenant operators only for repositories of their tenant |
| `POST` | `/drain` | worker secret; pause claims and list live turns |
| `POST` | `/hooks/github` | `X-Hub-Signature-256`; 25 MiB body cap (GitHub's payload cap), 413 above it |
| `POST` | `/hooks/gitlab` | Standard Webhooks `webhook-id`, `webhook-timestamp`, `webhook-signature`; GitLab.com Issue Hook only; 25 MiB body cap, 413 above it; 401 bad or stale signature; 400 confidential or unsupported; 404 unbound project |
| `POST` | `/hooks/events` | `X-Rusui-Signature-256` (same webhook secret); 202; 1 MiB body cap, 413 above it |
| `GET`/`POST` | `/sessions/{id}/webhook` | operator or worker token; mint or return the session webhook path and signing secret |
| `POST` | `/hooks/sessions/{id}` | per-session `X-Rusui-Signature-256`; 202 valid, 401 bad signature (stored refusal), 404 missing or archived; 1 MiB body cap, 413 above it (not stored) |
| `POST` | `/hooks/slack` | Slack HMAC + user allowlist; 1 MiB body cap, 413 above it |
| `POST` | `/runners/hello` | worker secret |
| `POST` | `/sessions/{id}/events` | turn/session auth |
| `POST` | `/turns/{id}/actions` | runner turn token or worker secret; guest grant refused; 64 KiB body; type allow-list; per-turn row and byte budget |
| `POST` | `/turns/{id}/schedule` | turn or worker token; guest set, replace, or clear of this session's bound schedule; 202 receipt |
| `POST` | `/jobs/claim` | `Authorization: Bearer` or `X-Worker-Token` |
| `POST` | `/jobs/{id}/heartbeat` | same |
| `POST` | `/jobs/{id}/complete` | same |
| `POST` | `/jobs/{id}/fail` | same |
| `POST` | `/sessions/{id}/turns` | operator or worker token; follow-up prompt, steer (`steer`), or queued prompt (`queued`) that starts after the current turn ends (`rusui prompt`); optional `attachments` `[{name, content}]` as base64. Image and PDF (plus plain text / Markdown) only; 8 MiB per part including the prompt, 16 MiB aggregate with the prompt, at most 31 files, subject to the protocol capability table below. Bytes are kept in the plane store, with a per-instance file cache beside it |
| `POST` | `/sessions/{id}/children` | operator or worker token; start one child run. Optional `guest` names a guest allowed by the child project; omission chooses that project's default. The guest name, pin, and configuration are frozen when the child is created, before its environment starts. Omitted `project` stays on the parent project and the parent's repo pin (ADR 0071). Named `project` must already exist in policy; the child is admitted under that project's policy, repo pin, size, and `ship` and does not inherit the parent's grants (ADR 0072). Depth 1. Fan-out and live leases on the parent tree are capped by the parent's `max_concurrent_leases`, including children on another project. Uncommitted parent files are not copied; attach on the child if it needs bytes. Parent cancel cancels children. A child result is a receipt on the parent, not an atomic success across repositories |
| `DELETE` | `/sessions/{id}/queued` | operator or worker token; drops queued prompts that have not started and returns `dropped`; the current turn keeps running (`rusui prompt -drop-queue`) |
| `POST` | `/sessions/{id}/cancel` | operator or worker token; ends the turn, drops queued prompts, and stops the guest's processes |
| `POST` | `/sessions/{id}/archive` | operator or worker token; sleeps the environment, refuses prompts, and keeps the session row (`rusui archive`) |
| `POST` | `/sessions/{id}/unarchive` | operator or worker token; allows prompts again on the same environment (`rusui unarchive`); tenant operators may reopen a foreign session only with a live access grant |
| `POST` | `/sessions/{id}/pin` | operator or worker token; keeps the environment awake across idle sleep (`rusui pin`); not a second environment kind; 409 archived |
| `POST` | `/sessions/{id}/unpin` | operator or worker token; restores idle sleep (`rusui unpin`) |
| `GET` | `/sessions/{id}/grants` | operator token; live cross-tenant access grants for a session the caller owns; 404 unknown or foreign-owned |
| `POST` | `/sessions/{id}/grants` | operator token; JSON `tenant` of the grantee; owning tenant only; 201 created, 409 duplicate live grant |
| `DELETE` | `/sessions/{id}/grants/{tenant}` | operator token; revoke a live grant; owning tenant only; 204; 404 unknown grant |
| `PUT` | `/sessions/{id}/execution-mode` | operator token; always 409 — execution mode is immutable after create |
| `GET` | `/sessions/{id}/tools` | operator or worker token; active tool set for the session (`read` kinds plus live write grants); space-mode sessions start read-only |
| `GET` | `/sessions/{id}/tool-grants` | operator token; live write-tool grants the caller owns |
| `POST` | `/sessions/{id}/tool-grants` | operator token; JSON `tool` (`write`, `execute`, `edit`, `delete`, `move`, `other`); owning tenant only; 201 created, 409 duplicate or user-mode |
| `DELETE` | `/sessions/{id}/tool-grants/{tool}` | operator token; revoke a live tool grant; 204; 404 unknown grant |
| `PUT` | `/sessions/{id}/retention` | operator token; JSON `class` (`short` or `indefinite`); owning tenant only; short-lived sessions expire after 72h |
| `POST` | `/sessions/{id}/retention/write-override` | operator token; JSON `reason`; audited override so an indefinite session may use write-capable tools; 201; 409 unless indefinite and unset |
| `POST` | `/sessions/{id}/retention/delete` | operator token; remove session data, archive, and record a deletion receipt; 204 |
| `POST` | `/sessions/{id}/write-actions` | operator token; apply the session's latest `write.propose`; 200 receipt, 409 no proposal or publication off |
| `POST` | `/sessions/{id}/draft-actions` | operator token; apply the session's latest `core.draft`; 200 receipt (including a recorded PermissionDenied), 409 no proposal or core client off |
| `GET` | `/approvals` | operator or worker token; pending approvals (JSON uses exported Go field names) |
| `GET` | `/approvals/{id}` | operator, worker, or turn token |
| `POST` | `/approvals/{id}` | operator or worker token; JSON `decision` `allow` or `deny`; 204 |
| `*` | `/model-proxy/` | guest grant (HTTPS for container guests); runner turn token refused |
| `*` | `/git-proxy/github.com/` | prepare or guest grant; push only with a guest grant on the session ref prefix |
| `*` | `/mcp-proxy` | guest grant (HTTPS for container guests); runner turn token refused. The proxy presents a subject JWT (`sub` is the user who started the session, `act` is the guest principal) to `defaults.mcp_gateway`. A missing gateway or signing key is 503. |

Follow-up attachments are checked before the prompt or files are stored:

| Guest protocol | Accepted attachment kinds | HTTP 400 refusal |
| --- | --- | --- |
| ACP (shikigami, Grok, or generic) | Images when the latest observed `promptCapabilities.image` is true; PDF, plain text, and Markdown when `embeddedContext` is true | `guest attachment capabilities not observed` before initialization or for a mismatched receipt; `guest does not support attachment kind` for unsupported kinds |
| Claude stream-json | None | `native Claude attachments unsupported` |
| Codex app-server | None | `native Codex attachments unsupported` |

ACP capability receipts come from the current runner's `initialize` response.
Existing Grok sessions need one turn on the updated runner before attachments
can be admitted. The runner rechecks capabilities on each guest start, so a
capability downgrade refuses delivery. Attachments cannot accompany a steer.

GitHub webhook events: `issues`, `pull_request`, `issue_comment`.
Forward the tunnel to `http://127.0.0.1:8080/hooks/github`.

GitLab.com Issue Hook: `open`, `update`, `close`, `reopen` to
`http://127.0.0.1:8080/hooks/gitlab`. Merge requests, comments, confidential
issues, Self-Managed origins, and live GitLab writes are out of this profile.

A two-project plan is one parent prompt plus an independent review of
each repository's pull request or blocked reason. Private context stays
in the session that loaded it. Recovery is cancel on the parent, which
fails live children, then start a new child on the repository that still
needs work. Live merge and close stay unauthorized. Live comments require `comment: true`.

## Preview origin

`RUSUI_PREVIEW_BASE` is a second listener, not a path on `-addr`. The plane
mux never serves these routes. Reach the origin through SSH local-forward
or a tailnet; do not bind it off loopback.

| Method | Path | Auth |
| --- | --- | --- |
| `*` | `/` | preview grant (`?g=` or `Authorization: Bearer`); reverse-proxies the granted environment port |
| `POST` | `/comment` | operator preview grant (`?g=` or `Authorization: Bearer`) and `Origin` matching `RUSUI_PREVIEW_BASE`; 8 KiB form `text`, `url`, `selector`; appends a `preview.comment` action receipt with url, selector, and text, not the grant token; follow-up prompt stays `preview comment` plus those fields; share grant is 403 |

Every response sets `X-Robots-Tag: noindex` and `Referrer-Policy: no-referrer`.
A `text/html` response for an operator grant includes a plane-owned comment
control that POSTs `/comment` with the grant query (`text`, `url`, `selector`).
Share grants are read-only: no comment control, no terminal, no plane routes.
Non-HTML responses are unchanged. The operator cookie is not used on this
origin. A guest Content-Security-Policy may hide the control.

The grant is a separate secret from the operator cookie. An operator cookie
on this origin is refused. Minting requires the origin to be set and
isolated from the plane host; otherwise the console returns 409.

## Policy schema

`policy.yaml` is the only executable baseline. Unknown fields fail closed.
Policy v2 is keyed by **project** ([ADR 0005](decisions/0005-policy-v2-project.md)).

Operator default: [policy.example.yaml](../policy.example.yaml). Tests that
need eligible dry-run comments/close load [policy.fixture.yaml](../policy.fixture.yaml).

The current operator starter is the managed policy v2 profile: review, run,
and scheduled session kinds, with review enabled and comments, comment, close,
implement, land, and repair disabled. `comments` and `close` authorize dry-run
intended-actions only. `comment: true` authorizes one live GitHub review
comment per durable result; it stays false in the starter.
`advisory_digest` (default off) groups routine inbox completions once a
repository has more than 10 actionable items on a UTC day
([ADR 0038](decisions/0038-maintenance-eligibility-and-promotion.md) D6).
Overlay cannot enable it. Three consecutive days over the limit with it
on stop `comment` and `repair` for that repository; advisory keeps
running. Urgent items (failures, proposed actions, exhausted budgets)
stay listed. The
`implement` field is an opt-in for the accepted agent-publication path and
requires the configured agent GitHub credential; it is off in the starter.
`repair` is a category name or empty (off). `repair: docs` admits
`rusui:repair` documentation issues through the same implement path;
it also requires `implement: true`. Overlay cannot enable it. Project
`share` (default off) admits operator-invited viewer preview grants for
one declared service (`rusui share`); TTL is `1h`, `4h`, or `24h`. Overlay
cannot enable it. `land`
remains unauthorized by the current contract and should stay false.
The test fixture's comments/close settings are for dry-run coverage, not an
operator profile. The `local` session kind is experimental, default-off, and
outside the supported unattended topology; enabling it requires the
explicit `local_runtime` configuration below.

```yaml
version: 2
defaults:
  never_release: true
  never_leak_private_to_public: true
  session_kinds: [review, run, scheduled]
  egress: trusted
  review: true
  comments: false
  comment: false
  advisory_digest: false
  close: false
  implement: false
  land: false
  repair: ""
  protected_labels: [rusui:hold, security]
  max_reviews_per_repo_per_utc_day: 50
  max_repairs_per_repo_per_utc_day: 1
projects:
  rusui:
    share: false
    repos:
      owner/name:
        visibility: public
        review: true
        comments: false
        comment: false
        advisory_digest: false
        close: false
        implement: false
        land: false
        repair: ""
```

`visibility` is a policy attribute of the **bound GitHub repository**, not of
this source repo. Use `private` when that bound repo is private.

The experimental `local` session kind is absent from defaults. Enable it per
Project and configure the exact command and working directory in
`local_runtime`; both fields are required, `cwd` must be an absolute clean
path, and session-create requests cannot override them.

```yaml
projects:
  local:
    session_kinds: [local]
    local_runtime:
      argv: ["claude", "--continue"]
      cwd: "/path/to/project"
    repos: {}
```

The Rusui server and Sumika daemon must run as the same OS user on macOS or
Linux. Rusui connects to Sumika's local Unix socket and never injects managed
credentials into the local process. See [the local interactive how-to](local-interactive.md).

Project `budgets` may set `max_concurrent_leases` (integer ≥ 1, default 1).
Any other budget key fails closed at parse. A session past that cap waits
instead of failing with 409. `rusui sessions` shows `"wait":"lease"` until
a lease frees or the operator cancels the waiting session.

Project `size` is `small`, `medium`, or `large` (default medium): 1 CPU / 2
GiB, 2 CPU / 4 GiB, or 4 CPU / 8 GiB. A run may override it with
`{"size":"large"}` or `rusui run -size large`. The container runtime
enforces those limits.

Optional session `mode` is `low`, `medium`, `high`, or `ultra`. A run may
set it with `{"mode":"high"}` or `rusui run -mode high`. The plane forwards
it on ACP `session/new`. Omit keeps today's spawn. Any other name is a
create error.

Project `ship` is `pull-request` (default when omitted) or `push-base`
([ADR 0068](decisions/0068-project-ship-behavior.md)). Omitted and
`pull-request` keep today's implement publication: open or update one
pull request and do not push the default branch. `push-base` fast-forwards
only that default branch and does not open a pull request. Any other
value is a policy load error. Review and ordinary run still have no
GitHub write credential. This repository does not set `push-base`. Live
merge, comment, and close stay unauthorized.

Project `task_base` is `tip` (default when omitted) or `ancestor`. Under
`tip`, a pinned run is admitted only at the live default-branch tip.
Under `ancestor`, it is also admitted at a full 40-character commit SHA
that GitHub's compare places under that tip, so a historical task (for
example a benchmark task) starts from its own base. A base that is not an
ancestor, a branch name, or a failed tip or compare lookup is refused as a
stale source. Nothing rewrites the default branch. Any other value is a
policy load error, and an older plane rejects the key, so set it only
after every plane runs a version that knows it. The
[task runner](../eval/set.md#task-runs) relies on it.

Project `secrets` is an allowlist of plane secret ids (`^[a-z][a-z0-9_]{0,31}$`).
At wake the plane injects ids that also have a `RUSUI_SECRET_<ID>` value
into `/run/rusui/secrets/<id>` and the guest environment as uppercase
`ID`. On sleep those values are removed. A requested id outside the
allowlist is refused before the turn starts. Durable values stay on the
plane ([ADR 0009](decisions/0009-credential-broker.md),
[ADR 0066](decisions/0066-inject-secret-at-wake.md)). The receipt names
the id, not the value.

`session_export_sources` is a plane-wide list of source plane ids admitted
for `rusui import-session` ([ADR 0100](decisions/0100-signed-portable-session-export.md)).
Empty or omitted is off. Overlay may only remove a source
(`session_export_source:<plane_id>` value `0`); it cannot add one.

Project `package_registry` names one package-registry host for a
plane-minted guest identity ([ADR 0097](decisions/0097-package-registry-guest-identity.md)).
Empty (the default) is off. Overlay cannot enable it and may only
remove it (`overlay` key `package_registry:<project>` value `0`).
`custom` requires that host in `egress_allow`; `full` already grants
public HTTPS and still requires the host to be named; `trusted` and
`none` that name the audience are a load error. Mint is at turn start,
renewed on heartbeat with the per-turn grant, and stripped on sleep.
The durable issuer credential is `RUSUI_PACKAGE_REGISTRY_TOKEN` on the
plane. The guest sees only the minted token at
`/run/rusui/secrets/package_registry`. The receipt names audience,
subject, expiry, and turn, never the token. If the registry cannot
issue a shorter-lived token, or the issuer is unavailable, the turn
fails closed. Git and model proxies are unchanged.

Project `mcp_servers` lists remote MCP tool servers (Streamable HTTP) the
guest connects to: `name` (`^[a-z0-9][a-z0-9_-]{0,31}$`, not `gateway`)
and an `http` or `https` `url` without userinfo. No plane credential is
sent to them. Every call to a listed server is a `tool` permission
request: a rule decides it or it waits for an operator approval, and an
allow covers that call's arguments only. The native Codex guest gets every
server in approval mode `prompt`, so Codex asks before each call; the plane
decides it as tool `mcp__<server>__<tool>`, the name Claude uses. Other
server elicitations are declined.

Defaults `mcp_gateway` turns on gateway mode (off when omitted). Every
session then sees one MCP server, `gateway`, at the plane MCP proxy
(`/mcp-proxy`), and the guest authenticates with its short-lived
turn credential. The native Claude and Codex guests reference it as
`RUSUI_TURN_TOKEN` rather than receiving the value in argv or a file.
The proxy redeems the grant and presents a signed subject token to the
gateway (`sub` is the session's starting user, `act` is the guest
principal). `RUSUI_MCP_GATEWAY_KEY` is the HMAC secret; unset refuses
the call. The guest never holds the gateway URL or that key.
Third-party tool credentials stay in the gateway. A project that still
names `mcp_servers` is a policy load error, and the runner refuses any
assignment naming a direct server before the guest starts. A call that
sends the raw grant straight at the gateway is refused there (non-JWT
bearer).

```yaml
defaults:
  mcp_gateway: https://tools-gateway.example/mcp
```

Plane-stored hooks live next to `policy.yaml` in
`hooks/<project-slug>/pre-clone` and `hooks/<project-slug>/pre-setup`.
Pre-clone runs before the git pin is placed. Pre-setup runs immediately
before `.agents/setup`. A non-zero exit leaves no environment. Output is
in `rusui envlog`. The hook environment does not receive
`RUSUI_OPERATOR_TOKEN` or a model-provider key. A snapshot hit skips
both hooks and setup. Wake still runs `.agents/resume` only
([ADR 0067](decisions/0067-plane-stored-pre-hooks.md)).

A project may also store an executable `hooks/<project-slug>/admit`. The
plane runs it before every run, task, child, scheduled, or local session
starts, with only `PATH` in its environment and one JSON object on stdin
(`project`, `kind`, `repo`, `base_sha`, `actor`, `prompt_sha256`; never
the prompt). Exit 0 admits and records the first stdout line as
`admit.allow`. Exit 2 refuses with the first stdout line as the reason,
recorded as `admit.refuse`; the start request fails with HTTP 409. Any
other exit, a crash, or 10 seconds without an answer refuses. Review
sessions are not gated
([ADR 0092](decisions/0092-plane-admit-hook.md)).

```yaml
projects:
  rusui:
    secrets: [npm_token]
```

Project `egress` (default `trusted`) decides what a container guest's
link forwards each turn. `none` and `trusted` forward only the plane.
`custom` also forwards each destination in the project's `egress_allow`:
`host` or `host:port` (port 443 when omitted), at most 32. The guest
reaches it by that name; the container still has no network. An IP
literal, a wildcard, a `localhost` name, a single label, `rusui.plane`, a
duplicate, or a port outside 1 to 65535 is a policy load error, as is
`egress_allow` under another class and `custom` with an empty list
([ADR 0091](decisions/0091-egress-classes.md)).

`full` grants a container guest HTTPS (port 443) and plain HTTP to any
public address through a per-turn proxy on its guest link; the guest gets
`HTTPS_PROXY` and `HTTP_PROXY`, and still has no network. After resolving
each name, the proxy refuses loopback, private, link-local (cloud
metadata included), and other non-public ranges, and every address of the
runner's host. SSH, UDP, and clients that ignore proxy settings have no
route. Process guests get nothing beyond the plane
([ADR 0093](decisions/0093-egress-full-proxy.md)).

```yaml
projects:
  rusui:
    egress: custom
    egress_allow: [registry.npmjs.org, proxy.golang.org]
```

Project `permissions` answer the guest's `session/request_permission`
(the tool fence). A rule matches on `tool`, `kind`, and `command`; empty
fields are wildcards. `action` is `allow` (the default) or `reject`. Any
matching reject rule wins over allow rules; a reject rule must name at
least one field. Unmatched requests wait for an operator approval.

`command` is a list of words, compared case-insensitively with the
request's command line after it is lexed like the implement fence below
(quotes and escapes removed; `;`, `&&`, `||`, `|`, `&`, newlines,
subshells, and `$(…)` or backtick substitutions split it into separate
commands). Command rules allow a line only if every command in it starts
with the words of some matching allow rule, and none redirects output
(`>`). A reject rule matches if any command in the line has its first word
(or a path ending in it) followed, in order, by its other words, so
`npm --tag x publish` and `env CI=1 npm publish` still match `npm publish`.

`kind` is the ACP tool kind: `read`, `edit`, `search`, `execute`, `fetch`,
`think`, `switch_mode`, or `other`. Claude Code tools are classified by
effect: subagents and todos are `think`, plan mode is `switch_mode`, and
MCP tools (`mcp__*`) and tools that act beyond the turn are `other`, so
allow those by `tool` name.

```yaml
projects:
  rusui:
    permissions:
      - command: npm
      - command: npm publish
        action: reject
```

Here `npm test && npm run lint` is allowed, `npm test; rm -rf .git` and
`npm test > log` wait for approval, and `npm  publish`, `'npm' publish`,
and `npm test && npm publish` are rejected.

Implement sessions also apply a built-in reject set, whatever policy
allows ([ADR 0017](decisions/0017-claude-guest-and-model-upstream.md) D3):
`gh pr merge|close|review`, `gh pr ready --undo`,
`gh release|repo|workflow|secret|variable|ruleset`, `gh api` with `-X`,
`--method`, `-f`, `--field`, `--raw-field`, or `--input`, and `git push`
naming `main`/`master`, forcing (`-f`, `--force*`, `+ref`), deleting
(`--delete`, `-d`, `:ref`), `--mirror`, `--all`, or `--prune`. Creating
`gh` aliases or extensions and git aliases (`git config alias.*`,
`git -c alias.*`) is rejected too. The command line is lexed like a shell:
quotes and escapes are removed, `;`, `&&`, `|`, subshells, and command
substitutions (also inside double quotes) are checked separately, and
`sh|bash|zsh|dash|ksh -c` and `eval` payloads are checked recursively.
Approvals in implement sessions are re-checked against the fence.

The Claude guest asks before every shell command, including ones Claude
Code would otherwise run without asking because it considers them
read-only (`ls`, `cat`, `uname`): rusui starts it with an ask rule for
`Bash`. Allow such commands with a rule, for example `kind: execute`
with `command: ls` (which allows `ls -la` but not `ls; rm -rf .git` or
`lsblk`), or approve them.

These rules see only the permission requests the guest makes. A bare
`git push` while the current branch is `main`, a command inside a script
file, a subcommand built from shell variables (`X=merge; gh pr $X 1`),
and an alias defined before the session are not caught; they are
workflow control, not a security boundary.

Overlay pause may only **narrow**. Slack `reload` or process restart re-reads
the file.

## Slack commands

Slash command `/rusui` → `POST /hooks/slack`.

| Text | Effect |
| --- | --- |
| `status` | Queue / lease summary |
| `pause [project]` | Stop new claims and apply inserts (project slug) |
| `resume [project]` | Clear overlay pause |
| `sweep [repo]` | Enqueue refresh requests (`owner/name`) |
| `retry repo` or `retry repo#item` | Requeue `state=failed` |
| `reload` | Re-read the policy file |
| `implement` | Rejected |

If the Slack bot token is unset, exceptions stay in the process log. An identical exception message posts to Slack at most once an hour; the process log keeps every occurrence, and a different message posts at once.

Operator API credentials may be the static token or a configured OIDC access
token ([OIDC CLI guide](oidc-cli.md)). Browser console, worker-only, and
turn-only routes do not accept the saved OIDC login.
