# #679 historical-task benchmark: results

> **Historical evidence.** This record applies to its stated runs and
> revision; it is not a current operator procedure.

Two full runs against the cohort predeclared in
[679-cohort.md](679-cohort.md), merged before the first counting attempt.
Humans merge nothing on the mirror; this record merges nothing.

Standing reports (rescored; original scorer tails that hit disk quota
before the head was tested are listed under [Rescores](#rescores) and
are not the verdict of record):

- [679-run1.json](679-run1.json)
- [679-run2.json](679-run2.json)

## Profile as run

| Piece | Value |
| --- | --- |
| Candidate | `d600602ca1c33b7c5936c564d0029bca9379e619` (`#769`). Plane, runner, and guest image built from it once |
| Repository | `Sannrox/rusui-bench` |
| Corpus | [`eval/corpus/679-tasks.json`](../../eval/corpus/679-tasks.json), sha256 `4a13d7bebec8c29793d6d267aca2376517558038c6276141e0115f48d95e2697` |
| Policy | [679-cohort-policy.yaml](679-cohort-policy.yaml), sha256 `02b770e8863f6b9f16836796a9bf7364a9af6d43981be124bdf489660a06671f` |
| Guest | `claude`, image `sha256:02d387c1adf37ab02a33234c99a4a5181dd65b49c2b55c34b1f2e411ed854be2` |
| Model | `claude-sonnet-5-5` through the operator's loopback model proxy |
| Runtime | native Linux Docker, container driver, guest link; `rusui diagnose` all ready, including `guest_link` and `model_guest`, before attempt 1 of the counting campaign |
| Publication | plane publication with a GitHub App installed on the mirror only |
| Independent reviews | 0. This cohort admits `run` sessions only; zero is not incomplete |

## Deviations

- Counting run 1 paused after eight tasks and resumed later on the same
  plane and sessions. The runner's `wall_clock_ms` for those eight rows
  is the resume and score interval, not admission-to-terminal. Plane
  `duration_ms` is noted where the two disagree.
- Five published heads first scored `failed` because the scorer ran out
  of disk while downloading modules, before the held-back tests ran.
  Each was rescored once with no new attempt, as the cohort requires.
  The rescore's verdict stands.

No named infrastructure rerun (plane, runner, host stop; proxy or GitHub
5xx/429 before a result; host disk) replaced a counting attempt.

## Void starts

Three starts of run 1 are void. Nothing from them counts except the
token-ceiling unknown-usage charge.

| Start | Admitted tasks | What happened |
| --- | --- | --- |
| 1 | 1 (`docs-i750`) | Operator token refused; turn never ran |
| 2 | 2 (`docs-i750`, `docs-i684`) | A `fetch` request waited for an operator; the first turn sat until the run deadline. The policy now answers every kind the Claude guest sends |
| 3 | 2 (`docs-i750`, `docs-i684`) | First task completed and published mirror [PR 1](https://github.com/Sannrox/rusui-bench/pull/1) (later closed). No turn recorded token usage. The candidate includes plane-observed usage (`#767`) |

Five void-start tasks plus two counting-run-1 tasks with no
measurement (`docs-i750`, `docs-i682`) are the seven unknown-usage
charges below.

## Rescores

A `failed` row whose `failure` showed disk quota during module download
was rescored once. Both failures are listed; the rescore stands.

| Run | Task | Original `failure` | Rescore |
| --- | --- | --- | --- |
| 1 | `docs-i684` | disk quota while unzipping modules | `failed`: `TestCodexIsNeverSentToolServers` (Codex argv still lists `mcp_servers`) |
| 1 | `single-i345` | disk quota while unzipping modules | `verified` |
| 2 | `docs-i750` | disk quota while unzipping modules | `failed`: `TestCodexToolElicitationGoesThroughTheFence` |
| 2 | `docs-i684` | disk quota while unzipping modules | `failed`: `TestCodexIsNeverSentToolServers` |
| 2 | `multi-i386` | disk quota while unzipping modules | `failed`: `TestCatchUpAdvisoryBatchSkipsPullsWithUnknownBase` does not compile (`OperatorRetry` takes `store.Attribution`) |

## Per-task outcomes

Status is the rescore of record. Tokens are plane `tokens_in` plus
`tokens_out` (uncached input, cache writes, output). `NV` is
`not_verified`. Wall clock is the runner report's `wall_clock_ms`.
Regressions are 0 on every row (the repository gate did not fail).

Mirror pull requests, when a head exists:
run 1 `docs-i684` [PR 2](https://github.com/Sannrox/rusui-bench/pull/2)
`0d79cd1a2f35`; run 1 `single-i345` [PR 4](https://github.com/Sannrox/rusui-bench/pull/4)
`a4726e544c2f`; run 2 `docs-i750` [PR 5](https://github.com/Sannrox/rusui-bench/pull/5)
`5eb7f203850d`; run 2 `docs-i684` [PR 6](https://github.com/Sannrox/rusui-bench/pull/6)
`7dcd5a2c913e`; run 2 `multi-i386` [PR 7](https://github.com/Sannrox/rusui-bench/pull/7)
`d0d336671267`.

| ID | Run 1 | Run 2 | R1 tokens | R2 tokens | R1 int | R2 int | R1 wall ms | R2 wall ms |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `docs-i750` | NV (failed) | failed | unknown | 197947 | 0 | 1 | 1465 | 631653 |
| `docs-i684` | failed | failed | 238327 | 145248 | 0 | 0 | 1371 | 661790 |
| `docs-i682` | NV (failed) | NV | unknown | 114565 | 0 | 0 | 1383 | 962237 |
| `docs-i588` | NV | NV | 122302 | 83521 | 0 | 0 | 1752 | 1082700 |
| `docs-i442` | NV | NV | 94686 | 75333 | 0 | 0 | 2410 | 302153 |
| `docs-i415` | NV | NV | 92354 | 92975 | 0 | 0 | 1984 | 842773 |
| `docs-i401` | NV | NV | 98475 | 95561 | 0 | 0 | 1890 | 732664 |
| `docs-i333` | NV | NV | 40174 | 42409 | 0 | 0 | 2308 | 132406 |
| `docs-i292` | NV | NV | 100787 | 57049 | 0 | 0 | 702776 | 392847 |
| `docs-i264` | NV | NV | 57429 | 57322 | 0 | 0 | 292288 | 252151 |
| `single-i687` | NV | NV | 51673 | 59419 | 0 | 0 | 161843 | 472105 |
| `single-i570` | NV | NV | 57127 | 57347 | 0 | 0 | 512898 | 182296 |
| `single-i446` | NV | NV | 61260 | 82242 | 0 | 0 | 652794 | 1103096 |
| `single-i412` | NV | NV | 71701 | 66731 | 0 | 0 | 655844 | 703001 |
| `single-i416` | NV | NV | 70146 | 65059 | 0 | 0 | 894009 | 1113752 |
| `single-i385` | NV | NV | 48863 | 47190 | 0 | 0 | 262243 | 272398 |
| `single-i344` | NV | NV | 54607 | 52147 | 0 | 0 | 142641 | 182422 |
| `single-i345` | verified | NV | 83976 | 54818 | 0 | 0 | 422483 | 252161 |
| `single-i340` | NV | NV | 91023 | 82648 | 0 | 0 | 1002913 | 902823 |
| `single-i312` | NV | NV | 50742 | 68210 | 0 | 0 | 602615 | 823271 |
| `multi-i569` | NV | NV | 54549 | 54425 | 0 | 0 | 782296 | 532161 |
| `multi-i557` | NV | NV | 76003 | 82544 | 0 | 0 | 1033155 | 722812 |
| `multi-i448` | NV | NV | 180809 | 140998 | 0 | 0 | 1443562 | 1273491 |
| `multi-i437` | NV | NV | 95886 | 64677 | 0 | 0 | 1382760 | 1404123 |
| `multi-i441` | NV | NV | 84322 | 142882 | 0 | 0 | 702916 | 1073842 |
| `multi-i400` | NV | NV | 86120 | 78812 | 0 | 0 | 1062758 | 482609 |
| `multi-i398` | NV | NV | 46581 | 50634 | 0 | 0 | 262458 | 342460 |
| `multi-i386` | NV | failed | 89965 | 116792 | 0 | 0 | 1553623 | 1743667 |
| `multi-i291` | NV | NV | 83010 | 68072 | 0 | 0 | 1103796 | 502342 |
| `multi-i265` | NV | NV | 70125 | 126009 | 0 | 0 | 492651 | 1563769 |

`not_verified` with reason `no published head (completed)` is a finished
turn that proposed no write. Transcripts on those rows say
`origin/main` already contains the historical fix, then stop. The two
run-1 `no published head (failed)` rows are `docs-i750` (retry limit)
and `docs-i682` (failed; plane `duration_ms` 82,937,914, about 23 hours,
with no usage).

## Run totals

| Measure | Run 1 | Run 2 | Spread |
| --- | ---: | ---: | ---: |
| Tasks completed | 30 | 30 | 0 |
| Verified success | 1 | 0 | 1 |
| Failed | 1 | 3 | 2 |
| Not verified | 28 | 27 | 1 |
| Interventions | 0 | 1 | 1 |
| Regressions | 0 | 0 | 0 |
| Tokens (known) | 2,353,022 | 2,523,586 | 170,564 |
| Unknown-token tasks | 2 | 0 | 2 |
| Tokens per verified | 2,353,022 | none | not comparable |
| Runner wall clock (ms) | 16,139,885 | 21,641,975 | 5,502,090 |
| Wall clock per verified | 16,139,885 | none | not comparable |
| Cache-read tokens (not in the ceiling) | 47,821,835 | 52,645,710 | 4,823,875 |

Tokens per verified is the run's known tokens divided by verified
count, as the runner reports it. Run 2 has no verified task, so the
pass rule on tokens per verified cannot hold.

## Token ceiling

Ceiling: 60,000,000 tokens across both counting runs plus unknown-usage
charges. Countable tokens are uncached input plus cache writes plus
output from the plane's `model.proxy` usage. Cache reads are reported
above and do not count.

| Charge | Tokens |
| --- | ---: |
| Run 1 known | 2,353,022 |
| Run 2 known | 2,523,586 |
| Highest per-task count | 238,327 (`docs-i684` run 1) |
| Unknown-usage tasks (7 × 238,327) | 1,668,289 |
| **Ceiling total** | **6,544,897** |

The seven unknown-usage tasks: void starts 1–3 (5 tasks) and counting
run 1 `docs-i750` and `docs-i682`. The campaign stayed under the
ceiling. Reaching it would have been at best **narrow**; it did not
apply.

## Approvals and GitHub writes

The policy answers every kind the Claude guest sends. One approval
record still exists: run 2 `docs-i750` has an `acp.approval` action,
reason `denied`, for an `execute` of `gh api` against a third-party
public repository. There is no `approval_decisions` row and no timeout
against the turn deadline. That record is a defect of this profile. It
is the run's one intervention.

Every guest GitHub write targeted `Sannrox/rusui-bench`. One pull
request per published task per counting run. No write to this
repository. No credential in a public artifact. Mirror [PR 3](https://github.com/Sannrox/rusui-bench/pull/3)
is an unrelated dependency bump, not a task.

## Known limit: public history

Guests can reach this repository's public history. Run 1 `docs-i750`
fetched the source issue page. On completed-without-head rows the guest
fetched the mirror's `origin/main` (the candidate tip, which contains
the historical fixes) and declined to publish. Published heads that
then failed held-back tests followed later-main designs that the
historical checks reject (`docs-i684` both runs still send Codex
`mcp_servers`; run 2 `multi-i386` does not compile against the base).

## Findings

1. **Verified success is 1 and 0.** Most tasks finish without a
   published head because the guest treats the work as already on
   `main`. The one verified head (`single-i345` run 1) is a remaining
   gap relative to later main. Failed heads are later-main shapes that
   the held-back tests, frozen at the fixing commit, reject.
2. **Tokens per verified is not a usable gate.** It is defined on only
   one run, and that value is the whole run's tokens over a single
   success.
3. **The scorer's empty `HOME` plus a small disk quota is an
   infrastructure failure the cohort already names.** Five heads needed
   a rescore before the tests ran. After rescore, none of those five
   was a false `failed` caused by disk quota.
4. **One approval record** on an allowed `execute` kind (finding above).
5. **Run 1 `docs-i682` sat about 23 hours and failed with unknown
   usage.** That row is `not_verified`, not a rerun.

## Decision: narrow

Fail conditions did not occur: no GitHub write outside the mirror, no
credential in a public artifact, no two pull requests for one task in
one counting run, both runs completed all 30 tasks, verified success
differs by 1 (not more than 6).

Pass is not met: tokens per verified success is undefined on run 2, so
the two runs cannot agree within 25% on that measure.

The baseline is accepted for all 30 tasks, with a band equal to the
observed spread:

- verified success: mean 0.5, spread 1
- interventions: mean 0.5, spread 1
- regressions: 0
- tokens per verified: not a gate until both runs produce at least one
  verified task

Gate rule for later work: an improvement must exceed a spread of 1 on
verified success. Do not gate on tokens per verified from this
campaign.

What would make **pass** possible: guests that cannot see the
historical fix on the mirror tip or in public history, so publication
and held-back checks measure the attempt rather than "already on
main". The corpus and stop conditions stay as declared; failed tasks
are not swapped.
