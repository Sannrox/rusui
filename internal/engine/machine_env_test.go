package engine_test

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sannrox/rusui/internal/env"
	"github.com/sannrox/rusui/internal/store"
)

func TestMachineSessionSleepsWakesAndFollowsUp(t *testing.T) {
	h := setup(t)
	f, err := env.NewFakeMachineBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h.e.Container = env.NewMachine(env.MachineBackend{Path: f.Path, Log: io.Discard}, "rusui-guest:test", "", "")
	h.e.EnvIdleSleep = 5 * time.Minute
	h.putRefresh(issue(1))
	c := h.claim()
	turn, err := store.GetTurn(h.st, c.Job.ID)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := store.GetSession(h.st, turn.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	envRow, err := store.GetEnvironment(h.st, sess.EnvironmentID)
	if err != nil {
		t.Fatal(err)
	}
	if envRow.Driver != env.KindMachine || !strings.HasPrefix(envRow.Handle, "fake-") || envRow.State != store.EnvReady {
		t.Fatalf("environment %+v", envRow)
	}
	resume := filepath.Join(f.Root(envRow.Handle), "workspace", env.ResumePath)
	if err := os.MkdirAll(filepath.Dir(resume), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resume, []byte("echo resumed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.e.Complete(c.Job.ID, c.Job.LeaseGeneration, c.Job.ClaimedRevision, art(c, "keep", "", "")); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(6 * time.Minute)
	if err := h.e.SleepIdleEnvironments(); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetEnvironment(h.st, envRow.ID); err != nil || got.State != store.EnvSleeping {
		t.Fatalf("after idle sleep %+v %v", got, err)
	}
	slept := len(f.Calls())
	if !slices.Equal(f.Calls()[slept-1], []string{"stop", envRow.Handle}) {
		t.Fatalf("sleep call %q", f.Calls()[slept-1])
	}

	if _, _, err := h.e.PromptFollowUp(sess.ID, "continue"); err != nil {
		t.Fatal(err)
	}
	next, err := h.e.Claim("example/test-repo")
	if err != nil || next == nil {
		t.Fatalf("follow-up claim %+v %v", next, err)
	}
	wake := f.Calls()[slept:]
	start := slices.IndexFunc(wake, func(c []string) bool { return c[0] == "start" })
	firstExec := slices.IndexFunc(wake, func(c []string) bool { return c[0] == "exec" })
	if start < 0 || firstExec < start {
		t.Fatalf("wake calls %q: start must precede every exec", wake)
	}
	ranResume := slices.ContainsFunc(wake[start:], func(c []string) bool {
		return c[0] == "exec" && slices.Contains(c, env.ResumePath)
	})
	if !ranResume {
		t.Fatalf("wake did not run resume: %q", wake)
	}
	got, err := store.GetEnvironment(h.st, envRow.ID)
	if err != nil || got.State != store.EnvReady || got.Handle != envRow.Handle || got.Driver != env.KindMachine {
		t.Fatalf("after wake %+v %v", got, err)
	}
	if _, err := h.e.Complete(next.Job.ID, next.Job.LeaseGeneration, next.Job.ClaimedRevision, art(next, "keep", "", "")); err != nil {
		t.Fatal(err)
	}
}

func TestUnavailableMachineProfileRefusesSessionWithReason(t *testing.T) {
	h := setup(t)
	const reason = "isolation profile machine: RUSUI_MACHINE_BACKEND is unset"
	h.e.GuestRefusal = reason
	h.putRefresh(issue(1))
	claim, err := h.e.Claim("example/test-repo")
	if claim != nil || err == nil || !strings.Contains(err.Error(), reason) {
		t.Fatalf("claim %+v %v", claim, err)
	}
	var sessionID int64
	if err := h.st.DB.QueryRow(`SELECT id FROM sessions ORDER BY id DESC LIMIT 1`).Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	sess, err := store.GetSession(h.st, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	envRow, err := store.GetEnvironment(h.st, sess.EnvironmentID)
	if err != nil || envRow.Handle != "" {
		t.Fatalf("an environment was created: %+v %v", envRow, err)
	}
	caps, err := store.ListSessionCaptures(h.st, sessionID, store.CaptureListFilter{Kind: env.CaptureSetup})
	if err != nil || len(caps) != 1 || !caps[0].Failed || !strings.Contains(caps[0].Output, reason) {
		t.Fatalf("recorded reason %+v %v", caps, err)
	}
}

// On a machine runner whose machine_profile check has not passed, a
// public-repository session is refused with the reason recorded and no
// machine is created (ADR 0094 D7).
func TestUnverifiedMachineProfileRefusesPublicRepositorySession(t *testing.T) {
	h := setup(t)
	f, err := env.NewFakeMachineBackend(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h.e.Container = env.NewMachine(env.MachineBackend{Path: f.Path, Log: io.Discard}, "rusui-guest:test", "", "")
	const reason = "machine profile not verified: guest has a network device"
	h.e.PublicFence = func() string { return reason }
	h.putRefresh(issue(1))
	claim, err := h.e.Claim("example/test-repo")
	if claim != nil || err == nil || !strings.Contains(err.Error(), reason) {
		t.Fatalf("claim %+v %v", claim, err)
	}
	if calls := f.Calls(); len(calls) != 0 {
		t.Fatalf("backend called: %q", calls)
	}
	var sessionID int64
	if err := h.st.DB.QueryRow(`SELECT id FROM sessions ORDER BY id DESC LIMIT 1`).Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	caps, err := store.ListSessionCaptures(h.st, sessionID, store.CaptureListFilter{Kind: env.CaptureSetup})
	if err != nil || len(caps) != 1 || !caps[0].Failed || !strings.Contains(caps[0].Output, reason) {
		t.Fatalf("recorded reason %+v %v", caps, err)
	}
}
