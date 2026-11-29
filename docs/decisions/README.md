# Architecture decision records

Decisions that must outlive a single pull request.

> **Historical decision record.** Read each status before applying a decision.
> Superseded records preserve the earlier reasoning; they do not define the
> current contract. [ARCHITECTURE.md](../../ARCHITECTURE.md) remains the
> product contract. Proposed direction remains proposed until accepted.

The table below is generated from each record's heading and `- Status:` line
by `scripts/adr-index`. Do not edit it by hand; `make validate` fails when it
is stale.

<!-- adr-index:start -->
| ADR | Title | Status |
| --- | --- | --- |
| [0001](0001-environment-plane.md) | rusui becomes the environment plane for coding agents | Accepted; amended by 0089, 0091 |
| [0002](0002-grok-acp-agent-set.md) | P1 agent set is Grok CLI over ACP | Accepted; amended by 0025, 0060 |
| [0003](0003-operator-surface.md) | Operator surfaces are views of one object API | Accepted |
| [0004](0004-rusui-services-yaml.md) | services.yaml is `.rusui/services.yaml` only | Accepted |
| [0005](0005-policy-v2-project.md) | Policy v2 is keyed by project | Accepted; amended by 0076 |
| [0006](0006-session-start.md) | How review, run, and schedule sessions start | Accepted; amended by 0069, 0071, 0072 |
| [0007](0007-environment-snapshot.md) | P1 environment snapshot identity | Accepted; amended by 0048, 0049, 0054, 0063, 0067, 0094 |
| [0008](0008-p1-isolation-split.md) | P1 isolation split | Accepted; amended by 0094 |
| [0009](0009-credential-broker.md) | P1 credential broker | Accepted; amended by 0053, 0066, 0075, 0084, 0097 |
| [0010](0010-hybrid-roadmap-sequence.md) | Hybrid core-1.0 sequence and earlier gate mapping | Accepted; amended by 0046 |
| [0011](0011-unattended-session-contract.md) | Recoverable unattended-session contract | Accepted |
| [0012](0012-operator-access.md) | Single-operator access for terminal and preview | Accepted; amended by 0032, 0036, 0039, 0059, 0074, 0075, 0076, 0077, 0088, 0096, 0099 |
| [0013](0013-publication-authority.md) | Exact-artifact verification and plane-owned publication | Superseded by 0015 |
| [0014](0014-pilot-evaluation-deferred.md) | Ten-task pilot evaluation is deferred pending live plane-owned publication | Superseded by 0023 |
| [0015](0015-agent-publication.md) | The agent publishes its own pull requests | Accepted; amended by 0055, 0068, 0080 |
| [0016](0016-local-interactive-runtime.md) | Local interactive runtime boundary with Sumika | Accepted; amended by 0086 |
| [0017](0017-claude-guest-and-model-upstream.md) | Claude Code guest, operator model upstream, and a fenced self-test | Accepted |
| [0018](0018-rusui-setup.md) | `rusui setup` provisions a host; `rusui diagnose` verifies it | Accepted |
| [0019](0019-rusui-attach-client.md) | One Rusui attach command selects the runtime-owned transport | Accepted; amended by 0052, 0065 |
| [0020](0020-turn-scoped-github-publication.md) | Turn-scoped GitHub publication stays behind the plane | Accepted |
| [0021](0021-gitlab-intake.md) | First GitLab intake is GitLab.com project issues only | Accepted |
| [0022](0022-public-repo-isolation.md) | Public-repository unattended sessions default to the container driver | Accepted; amended by 0094 |
| [0023](0023-p8-pilot-narrow.md) | P8 ten-task live pilot is narrow | Accepted |
| [0024](0024-session-surface.md) | The CLI and the console open a session | Accepted |
| [0025](0025-provider-boundary.md) | One Go provider boundary for Grok, Claude, and Codex | Accepted; amended by 0073 |
| [0026](0026-harness-model-upstream.md) | Harness, model, and upstream are independent | Accepted; amended by 0061 |
| [0027](0027-guest-reachability-ask.md) | The guest image does not declare reachability yet | Accepted |
| [0028](0028-container-isolation-profile.md) | The supported machine isolation profile remains the container | Accepted; amended by 0094 |
| [0029](0029-single-host-runner.md) | The supported runner topology remains one host | Accepted; amended by 0064, 0089 |
| [0030](0030-schedule-new-session.md) | A schedule fire starts a new session | Accepted; amended by 0056, 0069 |
| [0031](0031-cli-command-tree.md) | The rusui CLI stays a flat verb list | Accepted |
| [0032](0032-named-services.md) | Named services declare a port and a health path | Accepted |
| [0033](0033-third-party-identity-deferred.md) | Plane-minted third-party identity is deferred | Superseded by 0097 |
| [0034](0034-operator-host-location-deferred.md) | A registered operator host is not a session location yet | Accepted |
| [0035](0035-live-environment-fork-deferred.md) | Live environment fork is deferred | Accepted; amended by 0098 |
| [0036](0036-environment-desktop-deferred.md) | A graphical desktop in the environment is deferred | Accepted; amended by 0101 |
| [0037](0037-shared-preview-deferred.md) | Sharing a preview without operator authentication is deferred | Superseded by 0096 |
| [0038](0038-maintenance-eligibility-and-promotion.md) | Maintenance eligibility and separate action-promotion gates | Accepted |
| [0039](0039-shared-operator-governance-deferred.md) | Shared-operator governance is deferred | Accepted; amended by 0059, 0074, 0083, 0088, 0099 |
| [0040](0040-child-session-delegation-deferred.md) | Child-session delegation is deferred | Superseded by 0071 |
| [0041](0041-ha-plane-deferred.md) | An HA plane is deferred | Superseded by 0089 |
| [0042](0042-disconnected-execution-deferred.md) | Disconnected execution is deferred | Accepted |
| [0043](0043-extension-contract-deferred.md) | An extension contract is deferred | Accepted |
| [0044](0044-plane-publishes-from-turn-result.md) | The plane publishes from the turn result | Accepted; amended by 0080 |
| [0045](0045-local-unattended-promotion-deferred.md) | Local unattended promotion is deferred | Accepted; amended by 0086 |
| [0046](0046-workspace-first-sequence.md) | Terminal-first remote workspace sequence | Accepted; amended by 0085, 0086 |
| [0047](0047-guest-link.md) | Container guests reach the plane only through a stdio guest link | Accepted; amended by 0050, 0062, 0093 |
| [0048](0048-pinless-run-session.md) | A project without a repository runs pinless sessions claimed by project key | Accepted |
| [0049](0049-idle-environment-expiry-retained.md) | Idle environment expiry remains 72 hours | Superseded by 0063 |
| [0050](0050-guest-toolchain-in-image.md) | Bake guest toolchain into the image; add no destinations | Accepted; amended by 0091 |
| [0051](0051-fail-on-full-lease-budget-retained.md) | Admission still fails when the lease budget is full | Superseded by 0064 |
| [0052](0052-separate-attach-and-guest-shells.md) | Attach and the guest keep separate shells | Superseded by 0065 |
| [0053](0053-wake-secret-injection-refused.md) | The guest still holds only the per-turn grant | Superseded by 0066 |
| [0054](0054-repository-hooks-only.md) | Setup and resume stay repository hooks | Superseded by 0067 |
| [0055](0055-implement-publication-is-pull-request.md) | Implement publication stays a pull request | Superseded by 0068 |
| [0056](0056-schedule-still-mints-a-new-session.md) | A schedule fire still mints a new session | Superseded by 0069 |
| [0057](0057-github-intake-stays-review.md) | GitHub intake stays issues, pull requests, and comments | Superseded by 0070 |
| [0058](0058-child-session-delegation-retained.md) | Child-session delegation stays deferred | Superseded by 0071 |
| [0059](0059-unattributed-operator-retained.md) | Plane calls stay one unattributed operator | Accepted; amended by 0074, 0088 |
| [0060](0060-shikigami-acp-guest-pin.md) | Pin shikigami acp as a supported guest | Accepted; amended by 0073, 0087 |
| [0061](0061-one-model-upstream-retained.md) | One model upstream retained | Accepted |
| [0062](0062-guest-link-desktop-podman-deferred.md) | Docker Desktop and Podman stay unverified for the guest link | Accepted |
| [0063](0063-keep-environment-until-archive.md) | Keep the environment until the operator archives it | Accepted |
| [0064](0064-session-size-and-admission-queue.md) | Session size and a wait when the lease budget is full | Accepted |
| [0065](0065-one-environment-terminal.md) | One terminal session inside the environment | Accepted |
| [0066](0066-inject-secret-at-wake.md) | Inject a short-lived secret at wake | Accepted |
| [0067](0067-plane-stored-pre-hooks.md) | Plane-stored pre-clone and pre-setup hooks | Accepted |
| [0068](0068-project-ship-behavior.md) | Project ship behavior is pull-request or push-base | Accepted |
| [0069](0069-schedule-binds-a-session.md) | A schedule may bind to one session | Accepted |
| [0070](0070-session-owned-webhook.md) | A session may own a signed webhook | Accepted |
| [0071](0071-bounded-child-session.md) | Bounded child-session delegation | Accepted; amended by 0072, 0073 |
| [0072](0072-cross-project-child-session.md) | Bounded cross-project child sessions | Accepted |
| [0073](0073-session-plane-guest-registry.md) | The session is the product; the guest is chosen per session | Accepted |
| [0074](0074-single-operator-oidc-cli.md) | Optional OIDC CLI authentication for one operator | Accepted; amended by 0088 |
| [0075](0075-split-guest-grant-from-runner.md) | Guest grant is model and git only; runner token records actions | Accepted |
| [0076](0076-tenant-isolation.md) | Tenant isolation on the session plane | Accepted; amended by 0077, 0078 |
| [0077](0077-session-access-grants.md) | Sessions are tenant-owned; cross-tenant access is an audited grant | Accepted; amended by 0078, 0099 |
| [0078](0078-session-execution-modes.md) | Session execution modes: user vs space | Accepted; amended by 0079, 0081 |
| [0079](0079-space-mode-read-only-tools.md) | Space-mode sessions default to read-only tools | Accepted |
| [0080](0080-turns-propose-writes-go-through-actions.md) | Agent turns only propose; writes go through governed Actions | Accepted; amended by 0084 |
| [0081](0081-session-retention.md) | Session retention: short-lived vs indefinite | Accepted |
| [0082](0082-signed-conformance-receipts.md) | Signed ACP conformance receipts | Accepted |
| [0083](0083-retain-single-operator-access.md) | Retain single-operator access for shared sessions | Accepted on merge; amended by 0088, 0099 |
| [0084](0084-core-draft-actions.md) | Definition drafts are operator-applied core Actions | Accepted |
| [0085](0085-freeze-on-author-validated-journey.md) | The stable-core freeze starts on the author-validated journey | Accepted; amended by 0086 |
| [0086](0086-supported-1.0-core-contract.md) | Freeze the supported 1.0 core contract | Superseded by 0095 |
| [0087](0087-acp-guest-session-load.md) | Resume ACP guests with session/load | Accepted |
| [0088](0088-issuer-vouched-subjects.md) | A configured issuer vouches for several subjects | Proposed |
| [0089](0089-redundant-plane.md) | The plane survives the loss of its host | Accepted |
| [0090](0090-receipt-evidence-and-policy-binding.md) | Review receipts count evidence by class and cite the claim-time policy | Accepted |
| [0091](0091-egress-classes.md) | Enforce egress classes none, trusted and custom | Accepted; amended by 0093 |
| [0092](0092-plane-admit-hook.md) | Plane-stored admit hook | Accepted |
| [0093](0093-egress-full-proxy.md) | Egress class full forwards HTTP(S) through a link proxy | Accepted |
| [0094](0094-guest-kernel-isolation-profile.md) | A verified operator backend gives each environment its own guest kernel | Accepted |
| [0095](0095-drop-1.0-freeze-as-product-goal.md) | Drop the 1.0 freeze as the product goal | Accepted |
| [0096](0096-operator-invited-viewer-preview.md) | Operator-invited viewer preview grants | Accepted |
| [0097](0097-package-registry-guest-identity.md) | Plane-minted package-registry identity for one guest audience | Accepted |
| [0098](0098-snapshot-only-clone-retained.md) | Snapshot-only clone retained | Accepted |
| [0099](0099-two-attributed-humans-space-mode.md) | Two attributed humans on one space-mode session | Accepted |
| [0100](0100-signed-portable-session-export.md) | Signed operator session export and import | Accepted |
| [0101](0101-environment-desktop-deferral-retained.md) | Environment desktop deferral retained | Accepted |
<!-- adr-index:end -->

## When to write an ADR

Add an ADR when a choice:

- changes a durable boundary (policy schema, worker or runner contract,
  persistence strategy, trust model, public API);
- chooses among durable alternatives;
- would be expensive to reverse without a migration story.

Small bug fixes and local refactors do not need ADRs. Capture them in code,
tests, and the pull request description instead.

## Lifecycle

- **Proposed**: investigation recorded (open or merged pull request).
  `ARCHITECTURE.md` remains the product contract until acceptance.
- **Accepted**: merged with status updated; follow-up Issues may reference the
  ADR as a delivered dependency.
- **Superseded**: a newer ADR links here and this file links forward. Historical
  text is retained.

To add or change a record, edit the record and run `scripts/adr-index`. The
`- Status:` line is the index status: keep it short (`Accepted`,
`Accepted; amended by NNNN`, `Superseded by NNNN`) and put any prose in a
`- Status notes:` line below it.

Template: [template.md](template.md). Title, status block, context, decision,
consequences, rejected alternatives, validation and reversal, sources. See
0001 for style. An accepted ADR does not change
[ARCHITECTURE.md](../../ARCHITECTURE.md) until that file is rewritten.
