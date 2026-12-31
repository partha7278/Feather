package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/unifers/feather/internal/store"
)

// The runs page used to stop at the newest hundred without saying so.
func TestRunsPageIsPagedAndFiltersByStatus(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)

	ctx := context.Background()
	base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	for i := range runsPageSize + 3 {
		run := store.Run{ID: uuid.New(), ConfigName: "gone-config", Trigger: store.TriggerCron,
			Status: store.RunRunning, StartedAt: base.Add(time.Duration(i) * time.Hour)}
		if err := server.app.Store.StartRun(ctx, &run); err != nil {
			t.Fatal(err)
		}
		run.Status = store.RunSuccess
		if i == 0 {
			run.Status = store.RunFailed
		}
		if err := server.app.Store.FinishRun(ctx, &run); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		path string
		rows int
		want string
	}{
		{"/runs", runsPageSize, "53 runs · page 1 of 2"},
		{"/runs?page=2", 3, "page 2 of 2"},
		{"/runs?page=999", 3, "page 2 of 2"},
		{"/runs?page=-1", runsPageSize, "page 1 of 2"},
		{"/runs?status=failed", 1, "1 run<"},
		{"/runs?status=nonsense", runsPageSize, "page 1 of 2"},
		{"/runs?config=gone-config", runsPageSize, "gone-config (removed)"},
		{"/runs?status=skipped", 0, "No runs match these filters"},
	}
	for _, tc := range cases {
		response := get(t, server, tc.path, session)
		body := response.Body.String()
		if response.Code != http.StatusOK || !strings.Contains(body, tc.want) {
			t.Errorf("GET %s: status %d, missing %q", tc.path, response.Code, tc.want)
		}
		if rows := strings.Count(body, ", run started "); rows != tc.rows {
			t.Errorf("GET %s: %d rows, want %d", tc.path, rows, tc.rows)
		}
	}
}

// recordRunAt records a finished run that started at a given time. StartRun
// always stamps the present, so this goes through the history import.
func recordRunAt(t *testing.T, server *Server, config string, at time.Time) {
	t.Helper()
	finished := at.Add(time.Minute)
	run := store.Run{ID: uuid.New(), ConfigName: config, Trigger: store.TriggerCron,
		Status: store.RunSuccess, StartedAt: at, FinishedAt: &finished}
	if _, err := server.app.Store.ImportRunHistory(context.Background(), store.RunHistory{Run: run}); err != nil {
		t.Fatal(err)
	}
}

// Dates are whole local days, both ends included, and either may be left out.
func TestRunsPageFiltersByConfigAndDateRange(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)

	start := func(config string, at time.Time) { t.Helper(); recordRunAt(t, server, config, at) }
	start("orders", time.Date(2026, 5, 1, 23, 59, 59, 0, time.Local))
	start("orders", time.Date(2026, 5, 2, 0, 0, 0, 0, time.Local))
	start("orders", time.Date(2026, 5, 3, 23, 59, 59, 0, time.Local))
	start("orders", time.Date(2026, 5, 4, 0, 0, 0, 0, time.Local))
	start("events", time.Date(2026, 5, 2, 12, 0, 0, 0, time.Local))

	for query, want := range map[string]int{
		"config=orders":                               4,
		"config=orders&from=&to=":                     4,
		"config=orders&from=2026-05-02&to=2026-05-03": 2,
		"config=orders&from=2026-05-02":               3,
		"config=orders&to=2026-05-01":                 1,
		"from=2026-05-02&to=2026-05-02":               2,
		"config=orders&from=nonsense":                 4,
		"from=2027-01-01":                             0,
	} {
		response := get(t, server, "/runs?"+query, session)
		body := response.Body.String()
		if rows := strings.Count(body, ", run started "); response.Code != http.StatusOK || rows != want {
			t.Errorf("%s: status %d, %d rows, want %d", query, response.Code, rows, want)
		}
		if want == 0 && (!strings.Contains(body, "No runs match these filters") || !strings.Contains(body, `value="2027-01-01"`)) {
			t.Errorf("%s: the empty page lost its filters", query)
		}
	}
}

func TestRunsPagerKeepsTheDateRange(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)
	for i := range runsPageSize + 1 {
		recordRunAt(t, server, "orders", time.Date(2026, 5, 2, 1, i, 0, 0, time.Local))
	}
	body := get(t, server, "/runs?config=orders&from=2026-05-02&to=2026-05-02", session).Body.String()
	if !strings.Contains(body, "config=orders&amp;from=2026-05-02&amp;page=2&amp;to=2026-05-02") {
		t.Error("the next page link drops the filters")
	}
}

func TestConfigPagesLinkToTheirRuns(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)
	_, _, jobID := seedData(t, server)
	runs, err := server.app.Store.RecentRuns(context.Background(), "orders-archive", 1)
	if err != nil || len(runs) != 1 {
		t.Fatalf("%d runs, %v", len(runs), err)
	}
	for path, key := range map[string]string{"/configs": jobID, "/configs/" + jobID: jobID,
		"/runs/" + runs[0].RunID.String(): "orders-archive"} {
		if !strings.Contains(get(t, server, path, session).Body.String(), `href="/runs?config=`+key+`"`) {
			t.Errorf("%s does not link to the config's runs", path)
		}
	}
}

func TestRenamingAConfigKeepsItsRuns(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)
	_, _, jobID := seedData(t, server)
	recordRunAt(t, server, "other", time.Date(2026, 5, 2, 0, 0, 0, 0, time.Local))
	ctx := context.Background()

	rename := func(name string) string {
		t.Helper()
		form := validConfigForm()
		form.Set("name", name)
		return post(t, server, "/configs/"+jobID, form, session).Body.String()
	}

	// Not while it runs: the run's claim is on the old name.
	lock, ok, err := server.app.Store.TryLockJob(ctx, "orders-archive")
	if err != nil || !ok {
		t.Fatalf("locked %v, %v", ok, err)
	}
	body := rename("orders-v2")
	if !strings.Contains(body, "cannot be renamed yet") {
		t.Error("a rename during a run was not refused")
	}
	if runs, _ := server.app.Store.RecentRuns(ctx, "orders-archive", 5); len(runs) != 1 {
		t.Errorf("the refused rename moved the history: %d runs left", len(runs))
	}
	lock.Release(ctx)

	// The same link, made from the config's ID, shows the same run either side.
	link := "/runs?config=" + jobID
	before := get(t, server, link, session).Body.String()
	rename("orders-v2")
	after := get(t, server, link, session).Body.String()
	if !strings.Contains(before, `aria-label="orders-archive, run started`) {
		t.Error("the config's ID does not find its runs before the rename")
	}
	if !strings.Contains(after, `aria-label="orders-v2, run started`) ||
		!strings.Contains(after, `<option value="`+jobID+`" selected>orders-v2`) {
		t.Error("the config's ID does not find its runs after the rename")
	}
	for path, want := range map[string]int{"/runs?config=orders-v2": 1, "/runs?config=orders-archive": 0, "/runs?config=other": 1} {
		if rows := strings.Count(get(t, server, path, session).Body.String(), ", run started "); rows != want {
			t.Errorf("%s: %d rows, want %d", path, rows, want)
		}
	}
	files, _, err := server.app.Store.Artifacts(ctx, store.ArtifactQuery{ConfigName: "orders-v2"})
	if err != nil || len(files) != 1 {
		t.Errorf("%d archives under the new name, %v", len(files), err)
	}
	if _, found, err := server.app.Store.LastSuccessAt(ctx, "orders-v2"); err != nil || !found {
		t.Errorf("the schedule lost its last run: %v, %v", found, err)
	}

	// A name already taken changes nothing.
	form := validConfigForm()
	form.Set("name", "taken")
	post(t, server, "/configs", form, session)
	if body := rename("taken"); !strings.Contains(body, "already exists") {
		t.Error("renaming onto another config was not refused")
	}
	if runs, _ := server.app.Store.RecentRuns(ctx, "orders-v2", 5); len(runs) != 1 {
		t.Errorf("the refused rename moved the history: %d runs left", len(runs))
	}
}

// An id alone says nothing once the account it named is gone.
func TestRemovingAnAccountRecordsItsName(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)
	sourceID, _ := seedAccountsOnly(t, server)
	record, err := server.app.Store.MongoSourceByID(context.Background(), sourceID)
	if err != nil {
		t.Fatal(err)
	}

	post(t, server, "/mongo/"+sourceID+"/delete", url.Values{}, session)
	events, _, err := server.app.Store.AuditEvents(context.Background(), store.AuditQuery{Action: store.AuditSourceDeleted})
	if err != nil || len(events) != 1 {
		t.Fatalf("%d events, %v", len(events), err)
	}
	if events[0].Detail != record.Alias {
		t.Errorf("detail %q, want the account's name %q", events[0].Detail, record.Alias)
	}
}

func TestSavingADeletingConfigIsMarkedDestructive(t *testing.T) {
	deletes := store.AuditEvent{Action: store.AuditConfigSaved, Detail: store.AuditDeletesMarker + "MongoDB after archiving"}
	keeps := store.AuditEvent{Action: store.AuditConfigSaved, Detail: "archive only"}
	if !deletes.Destructive() || keeps.Destructive() {
		t.Error("only a config saved with deletion on should be marked destructive")
	}
}
