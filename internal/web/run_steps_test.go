package web

import (
	"testing"

	"github.com/unifers/feather/internal/store"
)

func stepStates(steps []runStep) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.Label + ":" + s.State
	}
	return out
}

func TestRunStepsFollowTheRunsPhase(t *testing.T) {
	for _, tc := range []struct {
		name    string
		run     store.RunSummary
		deletes bool
		want    []string
	}{
		{"not started", store.RunSummary{}, true, []string{
			"Counting matching records:active", "Fetching & compressing:pending",
			"Uploading & verifying:pending", "Deleting from source:pending"}},
		{"uploading", store.RunSummary{Phase: store.PhaseUploading}, true, []string{
			"Counting matching records:done", "Fetching & compressing:done",
			"Uploading & verifying:active", "Deleting from source:pending"}},
		{"archive only has no delete step", store.RunSummary{Phase: store.PhaseFetching}, false, []string{
			"Counting matching records:done", "Fetching & compressing:active", "Uploading & verifying:pending"}},
		{"dry run neither uploads nor deletes", store.RunSummary{Phase: store.PhaseFetching, DryRun: true}, true, []string{
			"Counting matching records:done", "Fetching & compressing:active"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := stepStates(runSteps(tc.run, tc.deletes))
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("step %d = %s, want %s", i, got[i], tc.want[i])
				}
			}
		})
	}
}
