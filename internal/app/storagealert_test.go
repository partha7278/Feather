package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/unifers/feather/internal/notify"
)

// discordStub records the messages it receives and answers with status.
type discordStub struct {
	client   *notify.Discord
	status   int
	messages []string
}

func newDiscordStub(t *testing.T) *discordStub {
	t.Helper()
	stub := &discordStub{status: http.StatusNoContent}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Content string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("the message is not JSON: %v", err)
		}
		stub.messages = append(stub.messages, body.Content)
		w.WriteHeader(stub.status)
	}))
	t.Cleanup(server.Close)
	stub.client = notify.NewDiscord(server.URL)
	return stub
}

// diskAt reports every path as one filesystem that is percent full.
func diskAt(percent int64) func(string) (DiskUsage, error) {
	return func(string) (DiskUsage, error) {
		return DiskUsage{Device: "disk", Used: percent << 30, Free: (100 - percent) << 30}, nil
	}
}

func TestStorageAlertIsSentAtTheLimitAndNotBelowIt(t *testing.T) {
	for _, tc := range []struct {
		percent int64
		want    int
	}{{79, 0}, {80, 1}, {95, 1}} {
		a, stub := testApp(t), newDiscordStub(t)
		if err := a.checkStorage(context.Background(), stub.client, diskAt(tc.percent), time.Now()); err != nil {
			t.Fatal(err)
		}
		// The database and the spool share this disk, so it is listed once.
		if len(stub.messages) != tc.want {
			t.Fatalf("at %d%%: %d messages, want %d", tc.percent, len(stub.messages), tc.want)
		}
		if tc.want == 1 && strings.Count(stub.messages[0], "% full") != 1 {
			t.Errorf("one disk was not listed exactly once: %s", stub.messages[0])
		}
	}
}

func TestStorageAlertIsSentOncePerDay(t *testing.T) {
	a, stub := testApp(t), newDiscordStub(t)
	morning := time.Date(2026, 3, 1, 9, 0, 0, 0, time.Local)
	for _, step := range []struct {
		at   time.Time
		want int
	}{
		{morning, 1},
		{morning.Add(time.Hour), 1},
		{morning.AddDate(0, 0, 1), 2},
	} {
		if err := a.checkStorage(context.Background(), stub.client, diskAt(90), step.at); err != nil {
			t.Fatal(err)
		}
		if len(stub.messages) != step.want {
			t.Fatalf("at %s: %d messages so far, want %d", step.at, len(stub.messages), step.want)
		}
	}
}

// The limit saved in the control panel is the one the alert uses.
func TestStorageAlertUsesTheSavedLimit(t *testing.T) {
	a, stub := testApp(t), newDiscordStub(t)
	ctx := context.Background()
	for _, step := range []struct {
		limit string
		want  int
	}{{"95", 0}, {"60", 1}} {
		if err := a.Store.SetMeta(ctx, MetaStorageAlertPercent, step.limit); err != nil {
			t.Fatal(err)
		}
		if err := a.checkStorage(ctx, stub.client, diskAt(90), time.Now()); err != nil {
			t.Fatal(err)
		}
		if len(stub.messages) != step.want {
			t.Fatalf("limit %s: %d messages, want %d", step.limit, len(stub.messages), step.want)
		}
	}
	if !strings.Contains(stub.messages[0], "60% limit") {
		t.Errorf("the message names another limit: %s", stub.messages[0])
	}
}

// An alert Discord refused has reached nobody, so it must not use up the day.
func TestStorageAlertIsRetriedAfterAFailedDelivery(t *testing.T) {
	a, stub := testApp(t), newDiscordStub(t)
	now := time.Now()

	stub.status = http.StatusInternalServerError
	if err := a.checkStorage(context.Background(), stub.client, diskAt(90), now); err == nil {
		t.Fatal("a refused alert was not reported")
	}
	stub.status = http.StatusNoContent
	if err := a.checkStorage(context.Background(), stub.client, diskAt(90), now); err != nil {
		t.Fatal(err)
	}
	if len(stub.messages) != 2 {
		t.Errorf("%d deliveries attempted, want 2", len(stub.messages))
	}
}

// A disk that cannot be measured must not hide a full one.
func TestStorageAlertChecksEveryDisk(t *testing.T) {
	a, stub := testApp(t), newDiscordStub(t)
	a.Env.SpoolDir = t.TempDir()
	measure := func(path string) (DiskUsage, error) {
		if path == a.Env.SpoolDir {
			return DiskUsage{Device: "spool", Used: 9, Free: 1}, nil
		}
		return DiskUsage{}, errors.New("unreadable")
	}
	if err := a.checkStorage(context.Background(), stub.client, measure, time.Now()); err == nil {
		t.Error("the unreadable disk was not reported")
	}
	if len(stub.messages) != 1 || !strings.Contains(stub.messages[0], a.Env.SpoolDir) {
		t.Errorf("the full spool disk was not reported: %q", stub.messages)
	}
}

func TestReadDiskUsageMeasuresARealDisk(t *testing.T) {
	dir := t.TempDir()
	// The spool directory may not have been created yet.
	usage, err := readDiskUsage(existingDir(filepath.Join(dir, "not", "yet")))
	if err != nil {
		t.Fatal(err)
	}
	if percent := usage.Percent(); usage.Device == "" || percent <= 0 || percent > 100 {
		t.Errorf("implausible usage %+v (%.1f%%)", usage, percent)
	}
}
