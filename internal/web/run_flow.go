package web

import (
	"cmp"
	"slices"

	"github.com/unifers/feather/internal/store"
)

// sparseDays is how many days with a run the overview's chart needs before it
// says more than the latest run does on its own.
const sparseDays = 3

// runFlow is a run told as what it did to the data: how much it matched, the
// files it wrote, how each destination's copies fared, and what was deleted.
type runFlow struct {
	store.RunSummary
	Dry      bool
	Source   string // "shop.orders"; empty when the run wrote no file to say so
	BytesRaw int64
	Copies   []copyTally
	Counted  int   // files the copies were counted over
	Files    int64 // files the run wrote
}

// copyTally is one destination's part in a run.
type copyTally struct {
	Alias    string
	Provider string
	Total    int
	Verified int
	Failed   int
}

// Tone is the state of this destination's copies, as statusTone has them.
func (c copyTally) Tone() string {
	switch {
	case c.Failed > 0:
		return "bad"
	case c.Verified == c.Total:
		return "good"
	}
	return "busy"
}

// Kept is how many archived documents are still in the source.
func (f *runFlow) Kept() int64 { return max(0, f.DocsArchived-f.DocsDeleted) }

// AllVerified reports whether every copy counted was read back and matched.
func (f *runFlow) AllVerified() bool {
	return len(f.Copies) > 0 && !slices.ContainsFunc(f.Copies, func(c copyTally) bool { return c.Verified != c.Total })
}

// newRunFlow adds up a run's files. files is how many the run wrote, which is
// more than len(artifacts) when only the first page of them was loaded.
func newRunFlow(run store.RunSummary, artifacts []store.ArtifactWithCopies, files int64) *runFlow {
	flow := &runFlow{RunSummary: run, Counted: len(artifacts), Files: files,
		Dry: run.DryRun || run.Status == store.RunDryRun}
	tallies := map[string]*copyTally{}
	for _, artifact := range artifacts {
		flow.Source = artifact.Database + "." + artifact.Collection
		flow.BytesRaw += artifact.BytesRaw
		for _, stored := range artifact.Copies {
			tally := tallies[stored.Alias]
			if tally == nil {
				tally = &copyTally{Alias: stored.Alias, Provider: stored.Provider}
				tallies[stored.Alias] = tally
			}
			tally.Total++
			switch stored.Status {
			case store.DestVerified:
				tally.Verified++
			case store.DestFailed:
				tally.Failed++
			}
		}
	}
	for _, tally := range tallies {
		flow.Copies = append(flow.Copies, *tally)
	}
	slices.SortFunc(flow.Copies, func(a, b copyTally) int { return cmp.Compare(a.Alias, b.Alias) })
	return flow
}

// newest is the run that started last, or nil when there are none.
func newest(runs map[string]store.RunSummary) *store.RunSummary {
	var last *store.RunSummary
	for _, run := range runs {
		if last == nil || run.StartedAt.After(last.StartedAt) {
			last = &run
		}
	}
	return last
}
