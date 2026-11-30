# Operator guide

Run rusui against a real repository. This how-to covers setup, the main
loopback path, GitHub intake, optional Slack, restart, removal, and
troubleshooting. Close stays dry-run. Live comments require `comment: true`.
on GitHub.

For a first credential-free session, start with [the tutorial](tutorial.md).
For flags, policy fields, and HTTP behavior, see [configuration](configuration.md).
For turn measurements, the review inbox, and review-result dispositions, see the
[review results reference](review-results.md).
<a id="supported-topology"></a>
For the supported unattended profile and its boundaries, see the
[supported topology explanation](supported-topology.md).
For drain, packaged upgrade, and redacted diagnostics, see [upgrade](upgrade.md).

## Optional capability guides

Read these separate procedures when you need the capability:

### Local interactive profile

<a id="local-interactive-profile"></a>
Use the [local interactive how-to](local-interactive.md).

### Container guests (trusted egress)

Use the [container guest how-to](container-guests.md).

### On-demand pull request review

Use the [pull request review how-to](pull-request-review.md).

### Implement sessions (agent publication)

Use the [implement session how-to](implement-sessions.md).

## Prerequisites

- Go 1.26 on `PATH`. `make` uses `GOTOOLCHAIN=go$(cat .go-version)`
  (currently 1.26.11).
- A **read-only** GitHub token for intake of repositories listed in policy.
  GitHub writes from implement sessions need `RUSUI_PUBLICATION=plane` and
  a GitHub App with contents and pull-request write on the bound
  repositories (ADR 0080). Guests hold no GitHub credential.
- A tunnel or webhook relay if GitHub or Slack must reach the process.
- For review turns: `-acp` (the plane's guest: Grok by default; for
  `RUSUI_GUEST=claude` the image or `PATH` needs the Claude Code CLI
  2.1.283; for `codex`, the `codex` CLI; for `shikigami`, `shikigami`
  on `PATH` speaking `shikigami --state ./state acp`) or a process
  driver command (`-driver`) that prints review JSON on stdout. There
  is no in-tree `review-driver` binary.

A project can choose its guest through `guests.default` and `guests.allowed`.
The top-level `guests` registry supplies `protocol`, `argv`, `probe`, `pin`, and
`image` for the four existing guests: Grok, Claude, Codex, and Shikigami. See
[policy.example.yaml](../policy.example.yaml). When a project omits guest
choices, `RUSUI_GUEST` remains its fallback. A request may choose an allowed
guest:

```bash
rusui run -project rusui -guest shikigami 'Inspect the project'
```

Pipe the prompt when no prompt args are given and stdin is not a terminal.
Prompt args still win when present. Empty stdin with no args is usage.

```bash
cat notes.md | rusui run -project rusui
rusui run -project rusui -file shot.png -file notes.md 'Inspect these'
rusui run -project rusui -patch ./local.patch 'Inspect the project'
rusui run -project rusui -follow 'Inspect the project'
```

`-patch` is a local git patch applied after snapshot place and setup, not part of `source_hash` (32 MiB, same cap as `rusui put`). A patch that does not apply fails the start; there is no running guest.
`-file` is repeatable on `rusui run` and `rusui prompt` and uses the same
kinds and size caps as `POST /sessions/{id}/turns` (image, PDF, plain text,
Markdown; 8 MiB per part, 16 MiB aggregate). Steer refuses attachments.
`-follow` prints the create JSON, then follows with `rusui read -follow`
until the session is completed, failed, or cancelled. Without `-follow`,
`rusui run` still returns after create.

`GET /projects/{slug}/guests` returns the default and allowed names with pins
(#631). Argv, image, and secrets stay off that response.

An unlisted guest is refused before a session or environment is created.
The session records `guest_name` and `guest_pin` and freezes the full spawn
entry. Registry edits affect new sessions; a resumed session keeps its argv,
pin, and image. Removing its guest from the project allowlist refuses further
execution. Existing sessions without a choice bind on their first claim.
An empty registry image uses the existing operator image or process driver.
The pin records the configured guest; it does not install or upgrade a binary.
Claude and Codex retain their native protocols.

Each completed turn also stores a flight record: prompt, model settings,
tool calls, retrieved context, and the ontology snapshot (object ids and
revisions) it read. `rusui replay SESSION TURN` rebuilds a Shikigami
schema-v1 manifest and re-runs that turn against the snapshot with
external effects denied. Principals without read access to an object
cannot open that part of the record. Retention follows the session.

Every protocol records the same transcript subset in the plane's existing
`acp.session.update` actions. The body is `{"update": {...}}`, with these
`sessionUpdate` variants:

| Variant | Recorded fields |
| --- | --- |
| `agent_message_chunk`, `user_message_chunk` | `content: {"type":"text", "text":"..."}` |
| `tool_call` | `toolCallId`, `title`, `kind`, `status`, `rawInput` (string summaries) |
| `tool_call_update` | `toolCallId`, `status` |

Permission requests and operator approvals keep the existing
`acp.session.request_permission` and `acp.approval` action bodies
(`toolCall`, `options`), alongside the transcript. Normalization never grants
permission. Tool results retain status only; raw outputs, binary content,
provider envelopes, and opaque update metadata are omitted. Text is redacted
before it is bounded to 16 KiB per field; tool input summaries are capped at
512 bytes per field, only for intent and location fields (`command`, `description`, `file_path`,
`notebook_path`, `path`, `pattern`, `glob`, `url`, `query`, `subagent_type`,
`skill`, `title`). File bodies, replacement text, and prompts are omitted. Turn credentials, credential environment values, known
token forms, and authorization headers are redacted for every protocol's
transcript updates. Consecutive message chunks are assembled before redaction
and recorded before the next action or at turn end. A message exceeding 32 KiB
before redaction is replaced with a limit notice. Permission receipts preserve
the original request for exact policy revalidation and remain operator-only.
Codex messages are recorded on item completion, so streamed deltas do not
repeat the final text. Unsupported update variants are omitted.

`read`, attach, and follow use the durable plane actions, including replay
from a client's stored event cursor. A resumed guest uses the session's stored
provider cursor when supported; transcript clients never read provider home
directories. Older action rows remain readable in their original shapes.

Generic ACP entries are admitted only with a container image pinned by digest
(`name@sha256:...` or an image ID `sha256:...`) and a conformance `receipt`
signed by the plane ([ADR 0082](decisions/0082-signed-conformance-receipts.md)).
After adding the entry, run `rusui acp-conformance -policy policy.yaml -guest
NAME` against the plane (`-url`, `-token` default to the worker secret). The
plane starts a throwaway container from that image, runs the version probe and
the isolated ACP subset inside it, and signs a receipt with its
`RUSUI_CONFORMANCE_KEY`; the command prints the `receipt:` block to paste into
the entry. Given a tag, the plane names the resolved image ID to pin instead. A
changed argv, probe, pin, or image digest invalidates the receipt, as does a new
conformance key, and the plane refuses to load or admit a guest whose receipt
is missing, stale, or not signed by its key. Generic ACP guests use the same
per-turn model grant and cannot broaden repository or permission policy.

All guests use the same `RUSUI_MODEL_UPSTREAM`. A gateway serving both OpenAI
and Anthropic dialects can serve both kinds of guest; the plane chooses the
credential header from the request dialect. `model.proxy` receipts record
a bounded aggregate of destination origin, path, and HTTP status, plus call
counts, a status histogram, and `usage`: the input, cache-write,
cache-read, and output tokens the forwarded responses reported.
`usage_unknown` marks a row that may miss some
([Turn measurements](review-results.md#turn-measurements)). The plane
reads usage as the bytes pass; it does not buffer an event stream or
change the response. It drops the guest's `Accept-Encoding`, so the plane
negotiates compression itself and reads the decoded response. Model responses do not wait for a SQLite write.
One aggregate per lease generation is committed with the terminal measurement,
before the follow stream ends. Follow-ups and retries reuse the turn; each lease
generation appends its own `model.proxy` row, so a turn total is the sum of its
rows, and late responses from an older execution are not accepted. Action rows
are append-only: the store refuses any rewrite except the retention prompt
scrub. Review revisions remain immutable. Counts are best-effort: a plane restart loses unfinished
summaries; at most 256 turn summaries are retained in memory, with terminal
snapshots or expired grants reclaimed first. If every slot remains active, new-turn diagnostics
are dropped and one warning is logged. Each summary retains at most 64 distinct origin/path/
status combinations; further combinations contribute to `other_calls` and
the total status histogram. Paths over 1024 bytes are marked and truncated.
No payloads, keys, or query strings are recorded. A client disconnect leaves the
turn running; another authenticated client can use the existing session SSE
stream and submit the next turn. See the
[live shared-session proof](proofs/572-shared-guest-session.md).

For shikigami HTTP prompt attachments, the compatibility check is the guest's
`initialize.agentCapabilities.promptCapabilities`: `image: true` for images,
`embeddedContext: true` for PDF and text documents. This requires the behavior
introduced in [shikigami #410](https://github.com/Sannrox/shikigami/pull/410).
The runner records that response with the session's turn actions. Until a text
turn has initialized the guest, attachments receive HTTP 400 without storing
a prompt. Missing or false capabilities also receive 400. Each subsequent
guest process checks its own response before sending attachments, including
after an image or binary downgrade. `RUSUI_GUEST_VERSION` remains measurement
metadata; it does not bypass this check. The prompt limits remain 8 MiB per
part and 16 MiB aggregate.

## Set up with `rusui setup`

`rusui setup` prepares this machine ([ADR 0018](decisions/0018-rusui-setup.md)).
Build rusui first (step 1), then:

```bash
rusui setup plan    # what would change; writes nothing
rusui setup apply   # idempotent; ends with rusui diagnose
```

`apply` creates the state directory (`0700`; `-state DIR` overrides the
platform default), plane TLS (a local CA and a certificate for
`127.0.0.1`, `localhost`, and `rusui.plane`), `rusui.env` (`0600`) with
generated worker, webhook, Slack, and operator secrets, a policy skeleton
when none exists, and, when Docker or Podman is installed, the
`rusui-trusted` network and the reference guest image. The image
(`build/guest-image`: git, `gh`, Node.js 22, Go 1.26.11, Chromium, Claude Code CLI 2.1.283, shikigami 2.0.0) is
tagged by its image ID, so the tag names the bits the guest runs (the
Dockerfile hash is only the build cache key); `-rebuild-image` rebuilds it
with `--pull --no-cache`. Setup records the tag as `RUSUI_GUEST_IMAGE`
and gives the starter `default` project a policy guest default of
`shikigami`. The policy registry records its argv, probe, and pin; setup
does not add `RUSUI_GUEST`. The plane selects OpenAI model credentials from
that shared project default; set `RUSUI_MODEL_UPSTREAM` to the admitting
gateway or CLI proxy, `OPENAI_API_KEY` (or `RUSUI_OPENAI_API_KEY`) when
the gateway needs a client key, and optionally `RUSUI_GUEST_MODEL`. Diagnose probes
the default guest binary and its selected model. Existing policy and guest
choices are kept. A preserved legacy policy without explicit project guest
defaults or `RUSUI_GUEST` keeps the previous Claude fallback for the reference
image.
`make guest-image` builds the same tag from a checkout. It never overwrites a policy or existing TLS
(`-rotate-tls` replaces TLS only) and never prints secret values.

Lines marked `needs-you` are inputs only you can supply: the GitHub token
and model access (`RUSUI_MODEL_UPSTREAM` for the admitting gateway or CLI
proxy you logged in to; a provider key alone does not admit), plus a guest
image when no container runtime is installed.
Put them in `rusui.env`, then rerun `rusui setup apply`; it starts or updates
the user service and checks readiness. Linux setup enables account-wide user
lingering so the service starts at boot and continues after logout. See
[user-service.md](user-service.md) for service behavior and removal. The
sections below describe the same setup steps by hand.

For a first pinned implement task, follow the
[implement session how-to](implement-sessions.md#first-pinned-implement-task).
The timed macOS walkthrough record is retained as
[historical evidence](proofs/operator-timed-macos-walkthrough.md).

## 1. Build and policy

```bash
git clone https://github.com/Sannrox/rusui.git
cd rusui
cp policy.example.yaml policy.yaml
# edit projects / bound repos
make all
```

Policy is version 2, keyed by **project**. `comments: true` / `close: true`
authorize **simulated** intended-action rows. `comment: true` authorizes
one live GitHub review comment per durable result and stays false here.

## 2. Secrets

Required or the server exits (unless `-allow-insecure`):

```bash
export RUSUI_GITHUB_TOKEN=ghp_...
export RUSUI_WEBHOOK_SECRET="$(openssl rand -hex 16)"
export RUSUI_WORKER_SECRET="$(openssl rand -hex 16)"
export RUSUI_SLACK_SECRET="$(openssl rand -hex 16)"   # placeholder if Slack is unused
```

Set the webhook secret to the same value GitHub stores on the webhook. Set
the worker secret on **both** the server and `rusui-runner`. A random
`RUSUI_SLACK_SECRET` is only enough to *start* the process; inbound Slack
HMAC will fail until you replace it with the Slack app signing secret and
restart. See [SECURITY.md](../SECURITY.md).

Project `secrets:` names ids the guest may hold while awake. Put each
value in `RUSUI_SECRET_<ID>` on the plane (`RUSUI_SECRET_NPM_TOKEN` for
`npm_token`). The guest sees the value at `/run/rusui/secrets/<id>` and
as `$NPM_TOKEN` during the wake. Sleep removes it. The receipt names the
id, not the value.

Project `package_registry:` names one already-granted package-registry
host. At turn start the plane mints a short-lived token from
`RUSUI_PACKAGE_REGISTRY_TOKEN` and injects it at
`/run/rusui/secrets/package_registry`. Sleep removes it. The receipt
names the audience, not the token. Overlay cannot enable it.

## 3. Run (loopback)

```bash
BIN="_output/local/bin/$(go env GOOS)/$(go env GOARCH)"
"$BIN/rusui" -addr 127.0.0.1:8080 -policy policy.yaml -db rusui.db
```

In another terminal:

```bash
BIN="_output/local/bin/$(go env GOOS)/$(go env GOARCH)"
"$BIN/rusui-runner" \
  -url http://127.0.0.1:8080 \
  -repo OWNER/REPO \
  -token "$RUSUI_WORKER_SECRET" \
  -acp
```

To serve more than one policy-bound repository, repeat `-repo`. The runner
rotates the first repository it checks on each poll, skips a repository that
is paused or at its lease budget for that poll, and keeps each turn in its own
workspace. Existing single-`-repo` commands continue to work:

```bash
"$BIN/rusui-runner" \
  -url http://127.0.0.1:8080 \
  -repo OWNER/REPO-A \
  -repo OWNER/REPO-B \
  -token "$RUSUI_WORKER_SECRET" \
  -acp
```

A project with no bound repository is claimed with `-project SLUG` instead
of `-repo` ([ADR 0048](decisions/0048-pinless-run-session.md)). `-project`
and `-repo` are exclusive.

Every listed repository must still be enabled by the plane policy. An
unconfigured repository fails closed; the runner never enumerates or claims
repositories outside its explicit `-repo` list.

`GET http://127.0.0.1:8080/healthz` must return `ok`. Then:

```bash
"$BIN/rusui" diagnose -policy policy.yaml -addr 127.0.0.1:8080
curl -fsS http://127.0.0.1:8080/readyz
"$BIN/rusui" run -project rusui -token "$RUSUI_WORKER_SECRET" "bounded session"
```

`run` creates a `run` session through the public API. Stdout is the create
JSON (`session_id`, `kind`). When stderr is a terminal, rusui also prints
that session id, the `read -follow`, `read`, and `attach` commands for it,
and `RUSUI_SESSION_URL` when that template is set. Redirected stderr stays
quiet so scripts can keep parsing stdout. Container turns still need the
guest image, plane TLS, and a runner.

List sessions and send prompts with the CLI:

```bash
"$BIN/rusui" sessions -url http://127.0.0.1:8080 -token "$RUSUI_WORKER_SECRET"
"$BIN/rusui" prompt -url http://127.0.0.1:8080 -token "$RUSUI_WORKER_SECRET" SESSION_ID "continue with this change"
"$BIN/rusui" prompt -steer -url http://127.0.0.1:8080 -token "$RUSUI_WORKER_SECRET" SESSION_ID "use the narrower fix"
"$BIN/rusui" prompt -queue -url http://127.0.0.1:8080 -token "$RUSUI_WORKER_SECRET" SESSION_ID "then update the changelog"
"$BIN/rusui" prompt -drop-queue -url http://127.0.0.1:8080 -token "$RUSUI_WORKER_SECRET" SESSION_ID
```

`-queue` stores the prompt and starts it as the next turn once the current
turn completes or fails; queued prompts run in the order sent. A plain
follow-up also waits for the live turn, but it becomes the pending revision at
once and survives cancel. A queued prompt does not: `-drop-queue` drops every
queued prompt that has not started and leaves the current turn running, and
cancelling the session drops them too. With no turn running, a queued prompt
starts at once (`"held": false` in the response).

The session console offers the same queued follow-up and **Steer running
turn** actions. A steer without a live turn becomes a queued follow-up. For a
live turn, Rusui asks the guest to cancel its current prompt before sending the
operator prompt on the same ACP session. A pending permission wait is
cancelled; steering never approves it. If the live turn ends before the steer
completes, Rusui preserves the prompt as a queued follow-up, including when
the turn is explicitly cancelled.

Guest cancellation status:

| Guest | `session/cancel` status | Evidence |
| --- | --- | --- |
| In-tree fake ACP agent | Verified for the steer integration path | `TestSteerInterruptsLiveRunnerAndKeepsGuestSession` |
| Grok | Not verified | The live Grok test does not exercise `session/cancel` |
| Claude Code CLI 2.1.283 | Not verified | The live Claude test does not exercise cancel |

The fake-agent result proves rusui's host behavior only. Validate the guest
before relying on it to stop at a safe point.

Live interruption requires the ACP runner. A process-driver turn has no guest
ACP session, so a steer targeted at it stays durable and runs as a follow-up
after the live lease ends.

## 4. GitHub webhook

Create a **repository** webhook:

- Payload URL: `https://<your-tunnel>/hooks/github`
- Content type: `application/json`
- Secret: `$RUSUI_WEBHOOK_SECRET`
- Events: `issues`, `pull_request`, `issue_comment`

The handler ACKs 2xx after committing `delivery_id` and a refresh request. It
does not fetch GitHub on that path.

Generic signed intake: `POST /hooks/events` with `X-Rusui-Signature-256`
(same secret), store, then 202.

`RUSUI_GITHUB_HOOK_IDS=owner/repo=123` is required for delivery reconcile.

## 4a. GitLab.com project issues

Bind a GitLab.com project under `projects.<slug>.gitlab`, not under `repos:`.
The store identity is `gitlab.com:{project_id}` so a GitHub `owner/name` with
the same path cannot alias it. Overlay cannot add this map.

Create a **project** webhook (Maintainer or Owner) for ordinary Issue events
only; leave confidential-issue events disabled:

- Payload URL: `https://<your-tunnel>/hooks/gitlab`
- Signing token: `$RUSUI_GITLAB_WEBHOOK_SECRET` (`whsec_` plus the Standard
  Webhooks key). Plain `X-Gitlab-Token` is refused.
- Events: Issue Hook `open`, `update`, `close`, `reopen`

The handler verifies HMAC over `{webhook-id}.{webhook-timestamp}.{raw body}`,
rejects timestamps older than five minutes, persists the namespaced delivery
id, then returns 2xx. It does not fetch GitLab on that path. Refresh uses
`RUSUI_GITLAB_TOKEN` (`read_api`, Guest). Prefer a project access token with
role Guest where the GitLab.com subscription permits one; GitLab.com Free
cannot mint project tokens, so use a dedicated account with Guest membership
on the bound project(s). Guests never receive this token.

GitHub-only remainder: merge requests, comments, close, implement, land,
repair, GitHub App reconcile (`RUSUI_GITHUB_HOOK_IDS`), and live GitHub
writes stay on the GitHub path. This profile does not replace GitHub intake,
does not accept Self-Managed origins, and does not write to GitLab.

## 5. Tunnel

GitHub and Slack cannot reach `127.0.0.1`. Point a tunnel at the process.

cloudflared (example):

```bash
cloudflared tunnel --url http://127.0.0.1:8080
# webhook:  https://<id>.trycloudflare.com/hooks/github
# Slack:    https://<id>.trycloudflare.com/hooks/slack
```

smee (example):

```bash
smee -u https://smee.io/<id> -t http://127.0.0.1:8080/hooks/github
```

## 6. Slack (optional for GitHub intake)

The Slack **signing secret** is still required at process start. GitHub
webhooks do not call Slack. If you want slash commands:

1. Slash command `/rusui` posting to `https://<tunnel>/hooks/slack`.
2. Set `RUSUI_SLACK_SECRET` to the Slack app **signing secret** (not the
   random placeholder from step 2) and restart `rusui`.
3. `export RUSUI_SLACK_USERS=U0123ABCD,U0456EFGH` — Slack **user ids**.
   An empty allowlist 403s everyone.
4. Optional outbound: `RUSUI_SLACK_BOT_TOKEN` and `RUSUI_SLACK_CHANNEL` for exceptions and run start/end. Unset is a no-op; a post error is logged and does not fail the run.

Commands: `status`, `pause [project]`, `resume [project]`, `sweep [repo]`,
`retry repo` or `retry repo#item`, `reload`. `implement` is rejected.
`pause rusui` is the project slug, not `Sannrox/rusui`.

`retry` requeues `state=failed` on unchanged content; without Slack, `rusui retry OWNER/REPO[#ITEM]` with the operator token does the same. `sweep` only enqueues
refreshes.

## 7. Images

Runtime images still bind loopback **inside the container**. Publish a host
port only after `-addr 0.0.0.0:8080` and with secrets set.
See [development.md](development.md).

## Restart, uninstall, data retention

Restart is the same command line. On start the process runs `Recover`
(expire refresh owners, strip nothing from a live DB except hung owners).
SQLite is the session truth; container dirt is not in the file.

Stop the process (SIGINT). Data that remains until you delete it:

- `rusui.db` plus `-wal`/`-shm` if present
- snapshot cache (`snapshots/` next to the database by default)
- attachment cache (`attachments/` next to the database); prompt attachment
  bytes are in the database, so a restored copy serves them without it

Secrets live in the operator environment, not in those files. Do not
embed token values in examples. Restore a copied database with
`rusui restore -db <copy>` (inventory, clear live leases, drop grants,
release guests). Move receipts and transcript metadata between
operator-controlled planes with `rusui export-session` and
`rusui import-session`. Both need `RUSUI_SESSION_EXPORT_KEY` and an
operator token. Policy `session_export_sources` must admit the source
plane id (default off). Overlay may only remove a source
(`session_export_source:<plane_id>=0`). Import mints a new session; it
does not restore leases, grants, terminals, or guest handles.
`rusui restore` stays plane recovery. On the PostgreSQL store, restore the database with the
server's own tooling, then run `rusui restore` with every instance stopped
and `RUSUI_STORE_URL` set to it; the inventory names only the server and
database, never credentials. Guest
containers named `rusui-*` are not in the backup; destroy them with the
container CLI if any are left. New container names carry the database's
plane id (`rusui-<plane id>-<environment name>`), so two planes or a replaced database on
one host do not collide. Restore rotates the plane id and expires every
managed environment, so a restored copy beside its source provisions new
guests on the next turn instead of attaching the source's.

Uninstall: stop the process, delete the database and snapshot directory,
unset the env vars listed in [configuration.md](configuration.md).

## Troubleshooting

| Symptom | Check |
| --- | --- |
| Server exits immediately | Missing GitHub token or webhook/worker/Slack secret; or use `-allow-insecure` locally |
| `GET /healthz` fails | Process not listening; wrong `-addr` |
| `GET /readyz` 503 / `diagnose` exit 1 | Read the JSON checks: missing runtime or a store that does not answer is `unavailable`; bad policy/TLS/CA is `misconfigured` |
| GitHub webhook 401 | Secret mismatch, or tunnel not hitting `/hooks/github` |
| GitLab webhook 401 | Signing token mismatch, stale `webhook-timestamp`, or missing Standard Webhooks headers |
| GitLab webhook 404 | Project id not bound under `gitlab:` (not `repos:`) |
| Runner `auth` / 401 | Secret mismatch between processes |
| Slack 403 `user` | `RUSUI_SLACK_USERS` missing that user id, or empty |
| Slack 401 | Signing secret / timestamp skew > 5 minutes |
| Claim never returns work | Repo not bound in policy, paused, or daily budget exhausted |
| Reconcile skipped | `RUSUI_GITHUB_HOOK_IDS` unset |
| No GitHub comment appeared | Live comments need `comment: true`; otherwise look at intended-actions in SQLite |
| Policy change ignored | Slack `reload` or restart |
