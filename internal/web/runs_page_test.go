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
