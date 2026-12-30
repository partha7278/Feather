package web

import (
	"testing"
	"time"

	"github.com/unifers/feather/internal/store"
)

func TestRunFlowAddsUpEachDestination(t *testing.T) {
	file := func(statuses ...store.DestinationStatus) store.ArtifactWithCopies {
		out := store.ArtifactWithCopies{Artifact: store.Artifact{Database: "shop", Collection: "orders", BytesRaw: 100}}
		for i, status := range statuses {
			out.Copies = append(out.Copies, store.ArtifactDestination{Alias: []string{"s3", "oci"}[i], Status: status})
		}
		return out
	}
	run := store.RunSummary{DocsArchived: 30, DocsDeleted: 10}

	flow := newRunFlow(run, []store.ArtifactWithCopies{
		file(store.DestVerified, store.DestVerified), file(store.DestVerified, store.DestFailed),
	}, 2)
	if flow.Source != "shop.orders" || flow.BytesRaw != 200 || flow.Kept() != 20 || flow.AllVerified() {
		t.Errorf("source %q, %d raw bytes, %d kept, all verified %v", flow.Source, flow.BytesRaw, flow.Kept(), flow.AllVerified())
	}
	want := []copyTally{{Alias: "oci", Total: 2, Verified: 1, Failed: 1}, {Alias: "s3", Total: 2, Verified: 2}}
	if len(flow.Copies) != 2 || flow.Copies[0] != want[0] || flow.Copies[1] != want[1] {
		t.Fatalf("copies %+v, want %+v", flow.Copies, want)
	}
	if flow.Copies[0].Tone() != "bad" || flow.Copies[1].Tone() != "good" {
		t.Errorf("tones %q and %q, want bad and good", flow.Copies[0].Tone(), flow.Copies[1].Tone())
	}

	// A run that wrote nothing has nothing verified, rather than everything.
	if empty := newRunFlow(run, nil, 0); empty.AllVerified() || empty.Source != "" {
		t.Errorf("a run without files: all verified %v, source %q", empty.AllVerified(), empty.Source)
	}
}

func TestNewestRun(t *testing.T) {
	now := time.Now()
	runs := map[string]store.RunSummary{
		"a": {ConfigName: "a", StartedAt: now.Add(-time.Hour)}, "b": {ConfigName: "b", StartedAt: now},
		"c": {ConfigName: "c", StartedAt: now.Add(-time.Minute)},
	}
	if got := newest(runs); got == nil || got.ConfigName != "b" {
		t.Errorf("newest is %+v, want b", got)
	}
	if got := newest(nil); got != nil {
		t.Errorf("newest of nothing is %+v", got)
	}
}
