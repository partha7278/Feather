package web

import (
	"math"
	"time"

	"github.com/unifers/feather/internal/config"
	"github.com/unifers/feather/internal/store"
)

// runStep is one stage of a run as the run page draws it.
type runStep struct {
	Label  string
	Detail string
	State  string // "done", "active" or "pending"
	Took   string // time spent in it so far, over every batch; "" if none
}

// stageTime is one line of a finished run's time by stage.
type stageTime struct {
	Label string
	Took  time.Duration
	Share int // percentage of the whole run
}

// stageTimes is where a finished run's time went, in the order the stages
// happen. It is empty for a run from before the times were recorded.
func stageTimes(run store.RunSummary) []stageTime {
	var out []stageTime
	total := run.Duration()
	for _, phase := range []store.RunPhase{store.PhaseCounting, store.PhaseFetching, store.PhaseUploading, store.PhaseDeleting} {
		took, reached := run.PhaseTimes[phase]
		if !reached {
			continue
		}
		stage := stageTime{Label: phaseLabels[phase], Took: took}
		if total > 0 {
			stage.Share = min(100, int(math.Round(100*float64(took)/float64(total))))
		}
		out = append(out, stage)
	}
	return out
}

// phaseLabels names each stage in the words the run page uses. Compression is
// not a stage of its own: records are compressed as they stream into the
// spool file, so fetching and compressing are the same wait.
var phaseLabels = map[store.RunPhase]string{
	store.PhaseCounting:  "Counting matching records",
	store.PhaseFetching:  "Fetching & compressing",
	store.PhaseUploading: "Uploading & verifying",
	store.PhaseDeleting:  "Deleting from source",
}

// phaseLabel is the template helper: the stage's name, or "" when the run
// predates stages being recorded.
func phaseLabel(phase store.RunPhase) string {
	return phaseLabels[phase]
}

// runSteps lays out the stages of an in-flight run's current batch. Stages a
// run will not go through are left out: a dry run uploads and deletes
// nothing, and a config that only archives never deletes.
func runSteps(run store.RunSummary, deletes bool) []runStep {
	order := []store.RunPhase{store.PhaseCounting, store.PhaseFetching}
	if !run.DryRun {
		order = append(order, store.PhaseUploading)
		if deletes {
			order = append(order, store.PhaseDeleting)
		}
	}

	current := -1
	for i, phase := range order {
		if phase == run.Phase {
			current = i
		}
	}
	if current < 0 {
		// Not started counting yet: resolving destinations, connecting.
		current = 0
	}

	steps := make([]runStep, len(order))
	for i, phase := range order {
		step := runStep{Label: phaseLabels[phase], State: "pending"}
		switch {
		case i < current:
			step.State = "done"
		case i == current:
			step.State = "active"
		}
		if took := run.PhaseTime(phase); took > 0 {
			step.Took = humanDuration(took)
		}
		switch phase {
		case store.PhaseCounting:
			if run.DocsMatched > 0 {
				step.Detail = humanNumber(run.DocsMatched) + " matched"
			}
		case store.PhaseFetching:
			if run.DocsScanned > 0 {
				step.Detail = humanNumber(run.DocsScanned) + " read"
			}
		case store.PhaseUploading:
			if run.BytesStored > 0 {
				step.Detail = config.HumanBytes(run.BytesStored) + " stored"
			}
		case store.PhaseDeleting:
			if run.DocsDeleted > 0 {
				step.Detail = humanNumber(run.DocsDeleted) + " deleted"
			}
		}
		steps[i] = step
	}
	return steps
}
