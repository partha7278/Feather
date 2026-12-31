package store

import (
	"testing"
	"time"
)

func TestPhaseTimesAddUpOverBatchesAndSurviveAnExport(t *testing.T) {
	st, ctx := testStore(t)
	run := &Run{ConfigName: "orders", Database: "shop", Collection: "orders", FilterJSON: "{}",
		Trigger: TriggerUI, Host: "test"}
	if err := st.StartRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	// Each stage is made to have begun a while ago instead of waiting for it.
	spend := func(phase RunPhase, d time.Duration) {
		t.Helper()
		if err := st.UpdateRunPhase(ctx, run, phase); err != nil {
			t.Fatal(err)
		}
		began := run.PhaseStartedAt.Add(-d)
		run.PhaseStartedAt = &began
	}
	near := func(got, want time.Duration) bool { return got >= want && got < want+30*time.Second }

	spend(PhaseFetching, time.Minute)
	spend(PhaseUploading, 10*time.Minute)
	spend(PhaseFetching, 2*time.Minute)
	if err := st.UpdateRunPhase(ctx, run, PhaseUploading); err != nil {
		t.Fatal(err)
	}
	live, err := st.Run(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !near(live.PhaseTime(PhaseFetching), 3*time.Minute) || live.PhaseStartedAt == nil {
		t.Errorf("in flight: %v, stage began %v", live.PhaseTimes, live.PhaseStartedAt)
	}
	began := time.Now().Add(-5 * time.Minute)
	live.PhaseStartedAt = &began
	if got := live.PhaseTime(PhaseUploading); !near(got, 15*time.Minute) {
		t.Errorf("the stage in progress reads %s, want about 15m", got)
	}

	run.Status = RunSuccess
	if err := st.FinishRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	history, err := st.FinishedRunHistory(ctx)
	if err != nil || len(history) != 1 {
		t.Fatalf("%d runs, %v", len(history), err)
	}
	other, otherCtx := testStore(t)
	if _, err := other.ImportRunHistory(otherCtx, history[0]); err != nil {
		t.Fatal(err)
	}
	got, err := other.Run(otherCtx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !near(got.PhaseTime(PhaseFetching), 3*time.Minute) || !near(got.PhaseTime(PhaseUploading), 10*time.Minute) {
		t.Errorf("after the import: %v", got.PhaseTimes)
	}
}
