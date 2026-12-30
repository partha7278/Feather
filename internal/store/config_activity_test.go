package store

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestConfigActivityAndLatestArchiveRunsIgnoreDryRuns(t *testing.T) {
	st, ctx := testStore(t)
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	add := func(config string, started time.Time, status RunStatus, dryRun bool, docs int64) {
		t.Helper()
		finished := started.Add(time.Minute)
		if _, err := st.ImportRunHistory(ctx, RunHistory{Run: Run{
			ID: uuid.New(), ConfigName: config, Trigger: TriggerCron, Host: "test", Status: status, DryRun: dryRun,
			StartedAt: started, FinishedAt: &finished, DocsArchived: docs,
		}}); err != nil {
			t.Fatal(err)
		}
	}
	add("orders", now.AddDate(0, 0, -1), RunSuccess, false, 10)
	add("orders", now.Add(-2*time.Hour), RunPartial, false, 5)
	add("orders", now.Add(-time.Hour), RunFailed, false, 0)
	add("orders", now.Add(-time.Minute), RunDryRun, true, 900)
	add("old", now.AddDate(0, 0, -9), RunSuccess, false, 1)

	got, err := st.ConfigActivity(ctx, now, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got["orders"]) != 3 {
		t.Fatalf("got %+v, want three days of orders alone", got)
	}
	today := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	for i, want := range []ConfigDay{
		{Day: today.AddDate(0, 0, -2)},
		{Day: today.AddDate(0, 0, -1), Runs: 1, DocsArchived: 10},
		{Day: today, Runs: 2, Failed: 1, Partial: 1, DocsArchived: 5},
	} {
		if got["orders"][i] != want {
			t.Errorf("day %d is %+v, want %+v", i, got["orders"][i], want)
		}
	}

	latest, err := st.LatestArchiveRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if latest["orders"].Status != RunFailed {
		t.Errorf("latest is %q, want the failure behind the dry run", latest["orders"].Status)
	}
}
