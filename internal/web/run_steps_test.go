package web

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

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

func TestAFinishedRunShowsItsTimeByStep(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)
	started := time.Now().Add(-time.Hour)
	finished := started.Add(10 * time.Minute)
	page := func(times store.PhaseTimes) string {
		t.Helper()
		run := store.Run{ID: uuid.New(), ConfigName: "orders", Trigger: store.TriggerCron, Status: store.RunSuccess,
			StartedAt: started, FinishedAt: &finished, BatchCount: 3, PhaseTimes: times}
		if _, err := server.app.Store.ImportRunHistory(t.Context(), store.RunHistory{Run: run}); err != nil {
			t.Fatal(err)
		}
		return get(t, server, "/runs/"+run.ID.String(), session).Body.String()
	}

	body := page(store.PhaseTimes{store.PhaseFetching: 150 * time.Second, store.PhaseUploading: 7 * time.Minute})
	for _, want := range []string{"Time by step", "2m 30s", "25%", "7m 0s", "70%", "over 3 batches"} {
		if !strings.Contains(body, want) {
			t.Errorf("run page is missing %q", want)
		}
	}
	if strings.Contains(body, "Deleting from source") {
		t.Error("a stage the run never reached is listed")
	}
	if strings.Contains(page(nil), "Time by step") {
		t.Error("a run with no recorded times shows an empty section")
	}
}
