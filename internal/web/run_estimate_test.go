package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/unifers/feather/internal/config"
	"github.com/unifers/feather/internal/store"
)

func TestTimeLeft(t *testing.T) {
	perDoc := float64(time.Second)
	for _, tc := range []struct {
		name    string
		run     store.RunSummary
		total   int64
		elapsed time.Duration
		perDoc  float64
		want    time.Duration
	}{
		{"own speed", store.RunSummary{DocsScanned: 250, DocsArchived: 250}, 1000, 10 * time.Minute, perDoc, 30 * time.Minute},
		{"batch in progress is half done", store.RunSummary{DocsScanned: 300, DocsArchived: 200}, 1000, 10 * time.Minute, 0, 30 * time.Minute},
		{"past speed before the first batch", store.RunSummary{DocsScanned: 50}, 600, time.Minute, perDoc, 9 * time.Minute},
		{"slower than past runs", store.RunSummary{}, 60, time.Hour, perDoc, 0},
		{"nothing to go by", store.RunSummary{DocsScanned: 50}, 600, time.Minute, 0, 0},
		{"everything archived", store.RunSummary{DocsScanned: 600, DocsArchived: 600}, 600, time.Minute, perDoc, 0},
	} {
		if got := timeLeft(tc.run, tc.total, tc.elapsed, tc.perDoc); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestEstimateText(t *testing.T) {
	for d, want := range map[time.Duration]string{
		20 * time.Second:                "less than a minute",
		61 * time.Second:                "2m",
		59*time.Minute + 30*time.Second: "1h 0m",
		90 * time.Minute:                "1h 30m",
	} {
		if got := estimateText(d); got != want {
			t.Errorf("%s: %q, want %q", d, got, want)
		}
	}
}

func TestMatchEstimateUsesPastRunsAndLimits(t *testing.T) {
	server := testServer(t)
	ctx := context.Background()
	job := &config.JobConfig{Name: "orders"}
	if got := server.matchEstimate(ctx, job, 1000); got != "" {
		t.Errorf("estimate with no past runs: %q", got)
	}

	// 100 documents a minute; the failed run must not count.
	for status, docs := range map[store.RunStatus]int64{store.RunSuccess: 100, store.RunFailed: 9000} {
		at := time.Now().Add(-time.Hour)
		finished := at.Add(time.Minute)
		if _, err := server.app.Store.ImportRunHistory(ctx, store.RunHistory{Run: store.Run{
			ID: uuid.New(), ConfigName: "orders", Trigger: store.TriggerCron, Status: status,
			StartedAt: at, FinishedAt: &finished, DocsArchived: docs}}); err != nil {
			t.Fatal(err)
		}
	}
	if got := server.matchEstimate(ctx, job, 1000); !strings.Contains(got, "about 10m.") {
		t.Errorf("1,000 documents: %q", got)
	}
	job.Limits.MaxRuntime = config.Duration(5 * time.Minute)
	if got := server.matchEstimate(ctx, job, 1000); !strings.Contains(got, "longer than the 5m 0s a run is allowed") {
		t.Errorf("over the runtime limit: %q", got)
	}
	job.Limits.MaxDocsPerRun = 300
	if got := server.matchEstimate(ctx, job, 1000); !strings.Contains(got, "about 3m.") {
		t.Errorf("capped at 300 documents: %q", got)
	}
}

func TestRunPageShowsTimeLeftOnlyWhenKnown(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)
	ctx := context.Background()
	run := &store.Run{ID: uuid.New(), ConfigName: "orders", Trigger: store.TriggerManual,
		Status: store.RunRunning, StartedAt: time.Now().Add(-10 * time.Minute)}
	if err := server.app.Store.StartRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	page := func() string {
		t.Helper()
		run.DocsMatched = 1000
		if err := server.app.Store.UpdateRunProgress(ctx, run); err != nil {
			t.Fatal(err)
		}
		response := get(t, server, "/runs/"+run.ID.String(), session)
		if response.Code != http.StatusOK {
			t.Fatalf("status %d", response.Code)
		}
		return response.Body.String()
	}
	if strings.Contains(page(), "run-estimate") {
		t.Error("an estimate with nothing to base it on")
	}
	run.DocsScanned, run.DocsArchived = 500, 500
	if body := page(); !strings.Contains(body, `<strong class="run-estimate">`) || !strings.Contains(body, " left</strong>") {
		t.Error("a half-done run shows no time left")
	}
}
