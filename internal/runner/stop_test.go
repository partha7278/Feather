package runner

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/unifers/feather/internal/config"
	"github.com/unifers/feather/internal/mongox"
	"github.com/unifers/feather/internal/store"
)

// blockingSource parks in MaxID until the run's context ends, the way a real
// driver call does when its context is cancelled.
type blockingSource struct {
	*fakeSource
	entered chan struct{}
}

func (b *blockingSource) MaxID(ctx context.Context) (bson.RawValue, bool, error) {
	close(b.entered)
	<-ctx.Done()
	return bson.RawValue{}, false, ctx.Err()
}

func TestStoppingARunUnwindsWithoutDeletingAnything(t *testing.T) {
	rig := newRig(t, 25)
	rig.job.Retention.DeleteAfterArchive = true

	src := &blockingSource{fakeSource: rig.source, entered: make(chan struct{})}
	rig.runner.sourceFor = func(context.Context, *config.JobConfig) (mongox.Source, error) { return src, nil }

	if rig.runner.Stop(rig.job.Name) {
		t.Fatal("Stop reported a run before any had started")
	}

	type result struct {
		outcome *Outcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		outcome, err := rig.runner.Run(context.Background(), rig.job, store.TriggerManual)
		done <- result{outcome, err}
	}()

	select {
	case <-src.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the run never reached the source")
	}

	runID, ok := rig.runner.ActiveRun(rig.job.Name)
	if !ok {
		t.Fatal("the in-flight run is not registered")
	}
	if rig.runner.StopRun(uuid.New()) {
		t.Fatal("StopRun stopped a run it was not asked to")
	}
	if !rig.runner.StopRun(runID) {
		t.Fatal("StopRun did not find the in-flight run")
	}

	var got result
	select {
	case got = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the run did not stop")
	}
	if !errors.Is(got.err, ErrStopped) {
		t.Fatalf("err = %v, want ErrStopped", got.err)
	}
	if got.outcome.Status != store.RunFailed {
		t.Errorf("status = %s, want failed", got.outcome.Status)
	}
	if rig.source.deleted != 0 {
		t.Errorf("a stopped run deleted %d documents", rig.source.deleted)
	}

	row, err := rig.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if row.FinishedAt == nil || !strings.Contains(row.Error, ErrStopped.Error()) {
		t.Errorf("run row not closed as stopped: finished=%v error=%q", row.FinishedAt, row.Error)
	}

	if row.Phase != store.PhaseCounting {
		t.Errorf("phase = %q, want the stage it was stopped in (%q)", row.Phase, store.PhaseCounting)
	}

	if _, ok := rig.runner.ActiveRun(rig.job.Name); ok {
		t.Error("the stopped run is still registered")
	}
	if rig.runner.Stop(rig.job.Name) {
		t.Error("Stop found a run after it finished")
	}
}

func TestARunRecordsTheLastStageItReached(t *testing.T) {
	for _, tc := range []struct {
		name    string
		deletes bool
		dryRun  bool
		want    store.RunPhase
	}{
		{"archive and delete", true, false, store.PhaseDeleting},
		{"archive only", false, false, store.PhaseUploading},
		{"dry run", true, true, store.PhaseFetching},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRig(t, 10)
			rig.job.Retention.DeleteAfterArchive = tc.deletes
			rig.job.DryRun = tc.dryRun
			outcome, err := rig.runner.Run(t.Context(), rig.job, store.TriggerManual)
			if err != nil {
				t.Fatal(err)
			}
			row, err := rig.store.Run(t.Context(), outcome.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if row.Phase != tc.want {
				t.Errorf("phase = %q, want %q", row.Phase, tc.want)
			}
			// Every stage it went through is timed, and only those.
			for phase, want := range map[store.RunPhase]bool{
				store.PhaseCounting: true, store.PhaseFetching: true,
				store.PhaseUploading: !tc.dryRun, store.PhaseDeleting: tc.deletes && !tc.dryRun,
			} {
				if _, got := row.PhaseTimes[phase]; got != want {
					t.Errorf("%s timed = %v, want %v", phase, got, want)
				}
			}
		})
	}
}
