package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDailyActivityGroupsByTheCallersOwnDay(t *testing.T) {
	st, ctx := testStore(t)
	india, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 2, 9, 0, 0, 0, india)

	add := func(started time.Time, status RunStatus, dryRun bool, docs int64) {
		t.Helper()
		finished := started.Add(time.Minute)
		if _, err := st.ImportRunHistory(ctx, RunHistory{Run: Run{
			ID: uuid.New(), ConfigName: "orders", Trigger: TriggerCron, Host: "test", Status: status, DryRun: dryRun,
			StartedAt: started, FinishedAt: &finished, DocsArchived: docs, DocsDeleted: docs / 2, BytesCompressed: docs * 10,
		}}); err != nil {
			t.Fatal(err)
		}
	}
	// 01:00 on 2 March in India is still 1 March in UTC.
	add(time.Date(2026, 3, 2, 1, 0, 0, 0, india), RunSuccess, false, 100)
	add(time.Date(2026, 3, 2, 2, 0, 0, 0, india), RunPartial, false, 20)
	add(time.Date(2026, 3, 2, 3, 0, 0, 0, india), RunDryRun, true, 5000)
	add(time.Date(2026, 2, 28, 0, 0, 0, 0, india), RunFailed, false, 0)
	add(time.Date(2026, 2, 27, 23, 59, 0, 0, india), RunSuccess, false, 7000) // before the window

	days, err := st.DailyActivity(ctx, now, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 3 {
		t.Fatalf("got %d days, want 3", len(days))
	}
	for i, want := range []DayActivity{
		{Runs: 1, FailedRuns: 1},
		{},
		{Runs: 2, FailedRuns: 1, DocsArchived: 120, DocsDeleted: 60, BytesStored: 1200},
	} {
		want.Day = time.Date(2026, 2, 28+i, 0, 0, 0, 0, india)
		got := days[i]
		if !got.Day.Equal(want.Day) {
			t.Errorf("day %d is %s, want %s", i, got.Day, want.Day)
		}
		got.Day = want.Day
		if got != want {
			t.Errorf("%s: got %+v, want %+v", want.Day.Format(time.DateOnly), got, want)
		}
	}
}

// The overview and the archive listing are the pages opened most, over tables
// that only grow. This fails if a change to either query stops it using its
// index, which nothing else would notice until the catalogue was large.
func TestCatalogueQueriesUseTheirIndexes(t *testing.T) {
	st, _ := testStore(t)
	for name, tc := range map[string]struct{ query, index, never string }{
		"archive listing": {
			`SELECT ` + artifactColumns + ` FROM feather_artifacts WHERE 1=1 ORDER BY created_at DESC, batch_seq DESC LIMIT 50 OFFSET 0`,
			"feather_artifacts_created_idx", "TEMP B-TREE"},
		"totals": {
			`SELECT COUNT(*), SUM(doc_count), SUM(deleted_count), SUM(bytes_compressed) FROM feather_artifacts`,
			"COVERING INDEX feather_artifacts_created_idx", "TEMP B-TREE"},
		"storage by destination": {
			`SELECT destination_alias, provider, bucket, COUNT(*), SUM(size_bytes), SUM(status = 'failed'), MAX(uploaded_at)
			 FROM feather_artifact_destinations GROUP BY destination_alias, provider, bucket ORDER BY destination_alias`,
			// Sorting the few groups that come out is fine; sorting every copy is not.
			"COVERING INDEX feather_artifact_destinations_usage_idx", "TEMP B-TREE FOR GROUP BY"},
	} {
		text := queryPlan(t, st, tc.query)
		if !strings.Contains(text, tc.index) || strings.Contains(text, tc.never) {
			t.Errorf("%s: plan is %q, want %s and no %s", name, text, tc.index, tc.never)
		}
	}
}

func queryPlan(t *testing.T, st *Store, query string) string {
	t.Helper()
	rows, err := st.DB().QueryContext(context.Background(), `EXPLAIN QUERY PLAN `+query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(plan, "; ")
}
