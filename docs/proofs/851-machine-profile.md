# #851 Machine profile live acceptance

- Status: measured on one host. Every #851 criterion holds. Two #695
  criteria do not; see [Findings](#findings).
- Feeds: [#851](https://github.com/Sannrox/rusui/issues/851), slice 4 of
  [#695](https://github.com/Sannrox/rusui/issues/695).
- Candidate: `32f894f` plus the live suite change in this record's pull
  request.
- Contract: [ADR 0094](../decisions/0094-guest-kernel-isolation-profile.md).

## Setup

- Host: x86-64 with hardware virtualization, used as an unprivileged
  user. No step needed root.
- Monitor: a statically linked virtual machine monitor release, run per
  guest with 1 vCPU and the memory the spec asks for (at most 1 GiB).
- Guest kernel: a prebuilt 7.2.8 kernel for that monitor, with no IPv6.
  The host runs a different kernel release.
- Guest image: `rusui-guest:02d387c1adf37ab0`, exported once to a raw
  root filesystem. Each machine gets its own copy-on-write disk.
- Backend: a reference program that implements the D2 contract. It
  stays outside the repository (ADR 0094 D2). sha256
  `4682e40cc571dc9736b8fbc5d3069c1caed80b87dde1403771d26d00ad019b75`.
  It gives the guest no network device, only a serial console and a
  virtual socket for `exec`. A small init in the guest restores the
  image's environment and working directory and returns `exec`'s exit
  status out of band.
- Model: a local fake upstream that is compatible with the model API. It
  asks the guest's shell tool to write the turn result, then answers.

Every command touching a guest ran under `timeout`. After each step, a
process listing checked that no monitor or backend process and no
machine directory was left behind.

## Results

### Live suite on `machine` (criteria 1 and 4)

```
RUSUI_ISOLATION_PROFILE=machine RUSUI_MACHINE_BACKEND=<backend> \
RUSUI_GUEST_IMAGE=rusui-guest:02d387c1adf37ab0 \
go test ./internal/env -run '^TestLive(TrustedGuest|CustomGuest|FullGuest|GuestCannotReach)' -count=1 -v
```

| Test | `machine` | `container` (same host) |
| --- | --- | --- |
| `TestLiveTrustedGuestReachesOnlyLinkTargets` | PASS 1.41s | SKIP (gateway control unproven on a rootless runtime, unchanged) |
| `TestLiveCustomGuestReachesListedDestinationOnly` | PASS 1.38s | PASS 1.57s |
| `TestLiveFullGuestReachesPublicThroughProxyOnly` | PASS 1.46s | PASS 1.84s |
| `TestLiveGuestCannotReachAnotherGuest` | PASS 3.72s | PASS 3.47s |

`TestLiveGuestCannotReachAnotherGuest` is new. One guest listens on a
port and leaves a marker in its workspace. A second guest probes every
address of the first on that port and looks for the marker path. The
listener answers inside its own guest (the control), and the second
guest reaches none of its addresses and does not see the marker. As a
negative control, the same test was pointed at a backend that runs
guests as host-network processes on the host kernel. It fails with
`guest reached its peer` on seven addresses.

### `rusui diagnose` (criterion 2)

```
rusui diagnose -policy <policy> -addr 127.0.0.1:<port>
```

| Backend | Exit | `machine_profile` |
| --- | --- | --- |
| Reference backend | 0 | ready: "two machines: no network but loopback, plane reached over TLS with the mounted CA, own kernels, lifecycle repeatable" |
| Host-kernel runtime (positive control) | 1 | misconfigured: "a guest process is visible on the host: the guest shares the host kernel" |

The check takes 4 to 6s. Ten repeated runs were all ready.

### Live session (criterion 3)

One `run` session in space mode, with the shell tool granted and idle
sleep set to 30s:

| Step | Time |
| --- | --- |
| Turn 1: session created to turn completed (includes machine create and boot) | 1960ms |
| Sleep: turn 1 completed to environment sleeping | 58.4s |
| Wake: follow-up submitted to environment ready | 12ms |
| Follow-up: submitted to turn completed | 693ms |

Backend operations: create about 230ms, start about 715ms, stop about
400ms, remove about 430ms. The guest reported `turns=1` and then
`turns=2` from a file in its kept workspace, with a different boot id
each time and only `lo` as its interface.

### Cleanup (criterion 5)

Every machine started for this record was removed. No monitor or
backend process was left.

## Findings

These are the #695 criteria that this host could exercise and that did
not hold. Neither is specific to the `machine` profile.

1. **A retried turn cannot prompt again.** Killing the runner mid-turn
   leaves no orphaned guest: after restart, recovery stopped the guest
   181s after the kill (the 3m lease) and requeued the turn. The retry
   woke the same guest, but `session/prompt` failed with "session run is
   not waiting for a prompt". The two retries after it failed the same
   way, and the turn ended failed after three attempts. The same failure
   follows any guest run that breaks mid-request, for example when the
   model upstream drops the connection, on both profiles. The runner
   loads the stored guest session (`internal/runner/acp.go`, the
   `session/load` path) and has no fallback when the guest refuses the
   prompt. The guest's session state persists across turns in the guest
   home (`internal/runner/guest_home.go`).
2. **A failed environment create is not recorded on the session.** With
   the backend unable to boot a machine, `GET /readyz` returns 503 and
   diagnose exits 1. Both report `machine_profile` unavailable: "cannot
   create a machine through the backend". No session runs on a weaker
   profile. However, the claim fails with 409 "environment setup failed",
   the turn fails after three attempts, and the session records no
   environment receipt and still reports `environment_state` "ready"
   (`internal/engine/engine.go`, the claim's environment setup branch).
   Refusals for other reasons go through `refuseSessionEnvironment` and
   are recorded.

One boot in about forty failed early with the monitor exiting during
boot. It did not recur in twenty serial boots or ten diagnose runs.
