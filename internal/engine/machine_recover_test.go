package engine_test

import (
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sannrox/rusui/internal/clock"
	"github.com/sannrox/rusui/internal/engine"
	"github.com/sannrox/rusui/internal/env"
	"github.com/sannrox/rusui/internal/gh"
	"github.com/sannrox/rusui/internal/policy"
	"github.com/sannrox/rusui/internal/store"
)

// guestHost is one isolation profile over a fake runtime that outlives a
// runner process, as the host's machines and containers do.
type guestHost struct {
	driver env.Driver
	// running reports whether the guest of handle is running.
	running func(handle string) bool
	// lifecycle counts the stop, start and remove calls for handle.
	lifecycle func(handle string) int
	// touched reports whether any call named handle.
	touched func(handle string) bool
	// backend is the machine profile's fake backend.
	backend env.FakeMachineBackend
}

func machineHost(t *testing.T) guestHost {
	t.Helper()
	f, err := env.NewFakeMachineBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return guestHost{
		backend: f,
		driver:  env.NewMachine(env.MachineBackend{Path: f.Path, Log: io.Discard}, "rusui-guest:test", "", ""),
		running: func(h string) bool {
			b, _ := os.ReadFile(filepath.Join(filepath.Dir(f.Root(h)), "state"))
			return strings.TrimSpace(string(b)) == "running"
		},
		lifecycle: func(h string) int {
			n := 0
			for _, c := range f.Calls() {
				if len(c) > 1 && c[1] == h && c[0] != "exec" {
					n++
				}
			}
			return n
		},
		touched: func(h string) bool {
			return slices.ContainsFunc(f.Calls(), func(c []string) bool { return slices.Contains(c[1:], h) })
		},
	}
}

func containerHost() guestHost {
	rt := &env.FakeRuntime{}
	count := func(ids []string, h string) int {
		n := 0
		for _, id := range ids {
			if id == h {
				n++
			}
		}
		return n
	}
	return guestHost{
		driver: env.Container{RT: rt, Image: "rusui-guest:test"},
		running: func(h string) bool {
			return count(rt.Started, h) == count(rt.Stopped, h) && count(rt.Removed, h) == 0
		},
		lifecycle: func(h string) int {
			return count(rt.Stopped, h) + count(rt.Started, h) + count(rt.Removed, h)
		},
		touched: func(h string) bool {
			return slices.Contains(rt.Stopped, h) || slices.Contains(rt.Started, h) || slices.Contains(rt.Removed, h) ||
				slices.ContainsFunc(rt.Execs, func(c []string) bool { return slices.Contains(c, h) }) ||
				slices.ContainsFunc(rt.Stdio, func(c env.StdioCall) bool { return c.Handle == h })
		},
	}
}

// runners opens n runner processes in turn over one store, one clock and
// one guest host. A runner dies by closing its store handle.
func runners(t *testing.T, n int, host guestHost) ([]instance, *clock.Fake) {
	t.Helper()
	pol, err := policy.Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock.Fake{T: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)}
	f := gh.NewFake()
	var out []instance
	for _, st := range engine.OpenSharedTestStores(t, n) {
		e := engine.New(st, pol, f, clk)
		e.Log = log.New(io.Discard, "", 0)
		e.ReloadPolicy(pol)
		e.Container = host.driver
		out = append(out, instance{e: e, st: st})
	}
	return out, clk
}

func sessionEnv(t *testing.T, st *store.Store, turnID int64) (*store.Session, *store.Environment) {
	t.Helper()
	turn, err := store.GetTurn(st, turnID)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := store.GetSession(st, turn.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	envRow, err := store.GetEnvironment(st, sess.EnvironmentID)
	if err != nil {
		t.Fatal(err)
	}
	return sess, envRow
}

// A runner killed mid-turn leaves its lease held and its guest running.
// After a restart, recovery stops the guest before it requeues the turn;
// the turn runs again once, waking the same guest, and completes. A second
// restart stops nothing and retries nothing (#849).
func TestRunnerRestartStopsLostGuestAndRetriesTurnOnce(t *testing.T) {
	for name, newHost := range map[string]func(*testing.T) guestHost{
		"machine":   machineHost,
		"container": func(*testing.T) guestHost { return containerHost() },
	} {
		t.Run(name, func(t *testing.T) {
			host := newHost(t)
			rs, clk := runners(t, 3, host)
			killed, restarted, again := rs[0], rs[1], rs[2]
			if _, err := killed.e.StartRun("test", "do the thing", ""); err != nil {
				t.Fatal(err)
			}
			lost, err := killed.e.Claim("example/test-repo")
			if err != nil || lost == nil {
				t.Fatalf("claim %+v %v", lost, err)
			}
			_, envRow := sessionEnv(t, killed.st, lost.Job.ID)
			if envRow.Driver != name || !host.running(envRow.Handle) {
				t.Fatalf("guest before the kill %+v", envRow)
			}
			if err := killed.st.Close(); err != nil {
				t.Fatal(err)
			}

			clk.Advance(engine.Liveness + time.Second)
			for range 2 { // recovery twice stops the guest once
				if err := restarted.e.Recover(); err != nil {
					t.Fatal(err)
				}
			}
			if host.running(envRow.Handle) {
				t.Fatal("a guest runs without a live owner after recovery")
			}
			if n := host.lifecycle(envRow.Handle); n != 1 {
				t.Fatalf("recovery made %d lifecycle calls, want one stop", n)
			}
			if _, got := sessionEnv(t, restarted.st, lost.Job.ID); got.State != store.EnvSleeping || got.Handle != envRow.Handle {
				t.Fatalf("environment after recovery %+v", got)
			}

			retry, err := restarted.e.Claim("example/test-repo")
			if err != nil || retry == nil || retry.Job.ID != lost.Job.ID || retry.Job.LeaseGeneration <= lost.Job.LeaseGeneration {
				t.Fatalf("retry %+v %v", retry, err)
			}
			if _, got := sessionEnv(t, restarted.st, retry.Job.ID); got.State != store.EnvReady || got.Handle != envRow.Handle || !host.running(got.Handle) {
				t.Fatalf("retry did not wake the same guest %+v", got)
			}
			if _, err := restarted.e.Complete(retry.Job.ID, retry.Job.LeaseGeneration, retry.Job.ClaimedRevision, runArt(retry)); err != nil {
				t.Fatal(err)
			}
			if err := restarted.st.Close(); err != nil {
				t.Fatal(err)
			}

			before := host.lifecycle(envRow.Handle)
			clk.Advance(engine.Liveness + time.Second)
			if err := again.e.Recover(); err != nil {
				t.Fatal(err)
			}
			if c, err := again.e.Claim("example/test-repo"); err != nil || c != nil {
				t.Fatalf("second restart retried %+v %v", c, err)
			}
			if after := host.lifecycle(envRow.Handle); after != before || !host.running(envRow.Handle) {
				t.Fatalf("second restart touched the completed turn's guest: %d lifecycle calls, was %d", after, before)
			}
			var completes int
			if err := again.st.DB.QueryRow(`SELECT COUNT(*) FROM receipts WHERE job_id=? AND kind='complete'`, lost.Job.ID).Scan(&completes); err != nil {
				t.Fatal(err)
			}
			if completes != 1 {
				t.Fatalf("complete receipts %d, want 1", completes)
			}
		})
	}
}

// expireReceipt is the recorded reason environment id expired.
func expireReceipt(t *testing.T, st *store.Store, id int64) string {
	t.Helper()
	var detail string
	if err := st.DB.QueryRow(`SELECT detail FROM environment_receipts WHERE environment_id=? AND kind='expire'`, id).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	return detail
}

// followUpOnNewEnvironment completes the first turn, asks for a follow-up
// after fn ran, and returns the old environment and the follow-up's.
func followUpOnNewEnvironment(t *testing.T, h *harn, fn func(old *store.Environment)) (old, next *store.Environment) {
	t.Helper()
	if _, err := h.e.StartRun("test", "do the thing", ""); err != nil {
		t.Fatal(err)
	}
	c := h.claim()
	sess, old := sessionEnv(t, h.st, c.Job.ID)
	if _, err := h.e.Complete(c.Job.ID, c.Job.LeaseGeneration, c.Job.ClaimedRevision, runArt(c)); err != nil {
		t.Fatal(err)
	}
	fn(old)
	if _, _, err := h.e.PromptFollowUp(sess.ID, "continue"); err != nil {
		t.Fatal(err)
	}
	f := h.claim()
	_, next = sessionEnv(t, h.st, f.Job.ID)
	if next.ID == old.ID || next.State != store.EnvReady {
		t.Fatalf("follow-up environment %+v, old %+v", next, old)
	}
	if old, _ = store.GetEnvironment(h.st, old.ID); old.State != store.EnvExpired {
		t.Fatalf("old environment %+v", old)
	}
	return old, next
}

// A runner restarted on the other isolation profile expires a row of the
// old kind with the reason, without calling either driver for it, and
// materializes a new environment of its own kind (ADR 0094 D6).
func TestDriverKindMismatchExpiresWithoutDriverCall(t *testing.T) {
	for _, tc := range []struct{ old, now string }{{env.KindContainer, env.KindMachine}, {env.KindMachine, env.KindContainer}} {
		t.Run(tc.old+" row on "+tc.now, func(t *testing.T) {
			hosts := map[string]guestHost{env.KindMachine: machineHost(t), env.KindContainer: containerHost()}
			h := setup(t)
			h.e.Container = hosts[tc.old].driver
			var handle string
			old, next := followUpOnNewEnvironment(t, h, func(old *store.Environment) {
				handle = old.Handle
				h.e.Container = hosts[tc.now].driver
			})
			if old.Driver != tc.old || next.Driver != tc.now {
				t.Fatalf("drivers old %s next %s", old.Driver, next.Driver)
			}
			if hosts[tc.now].touched(handle) {
				t.Fatalf("the %s driver was called for %s handle %s", tc.now, tc.old, handle)
			}
			want := "driver kind " + tc.old + " does not match isolation profile " + tc.now
			if got := expireReceipt(t, h.st, old.ID); !strings.Contains(got, want) || !strings.Contains(got, handle) {
				t.Fatalf("expire reason %q", got)
			}
		})
	}
}

// A sleeping machine whose handle the backend refuses with status 3 on
// start expires with the reason, and the turn materializes a new
// environment from the snapshot.
func TestRefusedMachineHandleExpiresAndRematerializes(t *testing.T) {
	host := machineHost(t)
	h := setup(t)
	h.e.Container = host.driver
	const foreign = "other-backend-1"
	old, next := followUpOnNewEnvironment(t, h, func(old *store.Environment) {
		if _, err := h.e.SleepEnvironment(old.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := h.st.DB.Exec(`UPDATE environments SET handle=? WHERE id=?`, foreign, old.ID); err != nil {
			t.Fatal(err)
		}
	})
	var calls [][]string
	for _, c := range host.backend.Calls() {
		if slices.Contains(c[1:], foreign) {
			calls = append(calls, c)
		}
	}
	if len(calls) != 1 || !slices.Equal(calls[0], []string{"start", foreign}) {
		t.Fatalf("calls for the refused handle %q, want only start", calls)
	}
	if !strings.HasPrefix(next.Handle, "fake-") || next.Driver != env.KindMachine {
		t.Fatalf("new environment %+v", next)
	}
	if got := expireReceipt(t, h.st, old.ID); !strings.Contains(got, "did not issue this handle") || !strings.Contains(got, foreign) {
		t.Fatalf("expire reason %q", got)
	}
}

// A guest that recovery cannot stop keeps its lost lease leased, so the
// turn is not retried beside the lost holder's processes; once the stop
// succeeds the lease is expired and the turn requeued.
func TestLostLeaseWaitsForItsGuestToStop(t *testing.T) {
	host := containerHost()
	rt := host.driver.(env.Container).RT.(*env.FakeRuntime)
	rs, clk := runners(t, 2, host)
	killed, restarted := rs[0], rs[1]
	if _, err := killed.e.StartRun("test", "do the thing", ""); err != nil {
		t.Fatal(err)
	}
	lost, err := killed.e.Claim("example/test-repo")
	if err != nil || lost == nil {
		t.Fatalf("claim %+v %v", lost, err)
	}
	if err := killed.st.Close(); err != nil {
		t.Fatal(err)
	}
	clk.Advance(engine.Liveness + time.Second)
	rt.StopHook = func(string) error { return errors.New("runtime unavailable") }
	if err := restarted.e.Recover(); err != nil {
		t.Fatal(err)
	}
	if c, err := restarted.e.Claim("example/test-repo"); err != nil || c != nil {
		t.Fatalf("turn retried while its guest still runs: %+v %v", c, err)
	}
	turnState := func() string {
		var state string
		if err := restarted.st.DB.QueryRow(`SELECT state FROM turns WHERE id=?`, lost.Job.ID).Scan(&state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	if s := turnState(); s != "leased" {
		t.Fatalf("turn %s after a failed stop, want leased", s)
	}
	rt.StopHook = nil
	if err := restarted.e.Recover(); err != nil {
		t.Fatal(err)
	}
	if s := turnState(); s != "queued" {
		t.Fatalf("turn %s after the stop, want queued", s)
	}
	if _, envRow := sessionEnv(t, restarted.st, lost.Job.ID); envRow.State != store.EnvSleeping || envRow.SleptAt == nil {
		t.Fatalf("environment after the stop %+v", envRow)
	}
}

// A recovery pass that dies after reserving a lost guest's stop owns it
// until the reservation is stale: a second pass neither stops the guest
// beside it nor expires the lease, and then takes the stop over.
func TestInterruptedLostGuestStopIsTakenOverOnce(t *testing.T) {
	host := machineHost(t)
	rs, clk := runners(t, 2, host)
	killed, restarted := rs[0], rs[1]
	if _, err := killed.e.StartRun("test", "do the thing", ""); err != nil {
		t.Fatal(err)
	}
	lost, err := killed.e.Claim("example/test-repo")
	if err != nil || lost == nil {
		t.Fatalf("claim %+v %v", lost, err)
	}
	_, envRow := sessionEnv(t, killed.st, lost.Job.ID)
	clk.Advance(engine.Liveness + time.Second)
	// The dying pass reserved the stop and then lost its process.
	if ok, err := store.ReserveLostGuestSleep(killed.st, envRow.ID, clk.Now(), clk.Now().Add(-time.Hour)); err != nil || !ok {
		t.Fatalf("reserve %v %v", ok, err)
	}
	if err := killed.st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := restarted.e.Recover(); err != nil {
		t.Fatal(err)
	}
	if !host.running(envRow.Handle) || host.lifecycle(envRow.Handle) != 0 {
		t.Fatal("a second pass stopped a guest whose stop another pass owns")
	}
	if c, err := restarted.e.Claim("example/test-repo"); err != nil || c != nil {
		t.Fatalf("turn retried before its guest stopped: %+v %v", c, err)
	}
	clk.Advance(20 * time.Minute) // past the reservation fence, within the turn's deadline
	if err := restarted.e.Recover(); err != nil {
		t.Fatal(err)
	}
	if host.running(envRow.Handle) || host.lifecycle(envRow.Handle) != 1 {
		t.Fatalf("takeover: running %v, %d lifecycle calls", host.running(envRow.Handle), host.lifecycle(envRow.Handle))
	}
	retry, err := restarted.e.Claim("example/test-repo")
	if err != nil || retry == nil || retry.Job.ID != lost.Job.ID {
		t.Fatalf("retry %+v %v", retry, err)
	}
}
