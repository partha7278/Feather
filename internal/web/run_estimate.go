package web

import (
	"context"
	"math"
	"time"

	"github.com/unifers/feather/internal/config"
	"github.com/unifers/feather/internal/store"
)

// estimateRuns is how many of a config's latest successful runs set the speed
// an estimate assumes when the run itself has nothing to go by yet.
const estimateRuns = 5

// docsToArchive is how many of the matched documents one run will take: all of
// them, unless the config caps a run.
func docsToArchive(matched int64, limits config.Limits) int64 {
	if limits.MaxDocsPerRun > 0 {
		return min(matched, int64(limits.MaxDocsPerRun))
	}
	return matched
}

// timePerDoc is the average time past runs took for each document, start to
// finish. The runs are added up rather than averaged one by one, so a run of a
// few documents, which is nearly all overhead, barely counts. It is 0 when
// they archived nothing.
func timePerDoc(past []store.RunSummary) float64 {
	var took, docs float64
	for _, run := range past {
		if run.DocsArchived > 0 && run.FinishedAt != nil {
			took += float64(run.Duration())
			docs += float64(run.DocsArchived)
		}
	}
	if docs == 0 {
		return 0
	}
	return took / docs
}

// timeLeft estimates how much longer an in-flight run needs for total
// documents, given how long it has been going. perDoc, from past runs, is used
// until the run's first batch is archived. 0 means there is no estimate.
func timeLeft(run store.RunSummary, total int64, elapsed time.Duration, perDoc float64) time.Duration {
	if total <= run.DocsArchived {
		return 0
	}
	if run.DocsArchived == 0 {
		return max(0, time.Duration(float64(total)*perDoc)-elapsed)
	}
	// Documents read but not yet archived count as half done. Ignoring them
	// would make the estimate climb all through a batch and drop at its end.
	done := float64(run.DocsArchived) + float64(max(0, run.DocsScanned-run.DocsArchived))/2
	return time.Duration(float64(elapsed) * max(0, float64(total)-done) / done)
}

// estimateText is an estimate in no finer a unit than it deserves: minutes.
func estimateText(d time.Duration) string {
	if d < time.Minute {
		return "less than a minute"
	}
	d = time.Duration(math.Ceil(d.Minutes())) * time.Minute
	if d < time.Hour {
		return roughDuration(d)
	}
	return humanDuration(d)
}

// pastTimePerDoc is timePerDoc over a config's latest successful runs. An
// estimate is a nicety, so failing to read them only means having none.
func (s *Server) pastTimePerDoc(ctx context.Context, configName string) float64 {
	past, _, err := s.app.Store.Runs(ctx, store.RunQuery{
		ConfigName: configName, Status: store.RunSuccess, Limit: estimateRuns})
	if err != nil {
		s.log.Warn("could not read past runs for an estimate", "config", configName, "error", err)
		return 0
	}
	return timePerDoc(past)
}

// runEstimate is what the run page says about the time an in-flight run has
// left, or "" when there is nothing to base it on.
func (s *Server) runEstimate(ctx context.Context, run store.RunSummary, limits config.Limits) string {
	if run.DocsMatched <= 0 {
		return ""
	}
	perDoc := 0.0
	// A dry run uploads and deletes nothing, so real runs say nothing about it.
	if run.DocsArchived == 0 && !run.DryRun {
		perDoc = s.pastTimePerDoc(ctx, run.ConfigName)
	}
	elapsed := run.Duration()
	left := timeLeft(run, docsToArchive(run.DocsMatched, limits), elapsed, perDoc)
	if left <= 0 {
		return ""
	}
	text := "About " + estimateText(left) + " left"
	if left < time.Minute {
		text = "Less than a minute left"
	}
	return text + overRuntime(elapsed+left, limits)
}

// matchEstimate is what a count of matching records says about how long a run
// over them would take, as a sentence with a leading space, or "".
func (s *Server) matchEstimate(ctx context.Context, job *config.JobConfig, matched int64) string {
	took := time.Duration(float64(docsToArchive(matched, job.Limits)) * s.pastTimePerDoc(ctx, job.Name))
	if took <= 0 {
		return ""
	}
	return " Going by recent runs, that would take about " + estimateText(took) + overRuntime(took, job.Limits) + "."
}

// overRuntime warns when a run is expected to be cut off by its own limit.
func overRuntime(total time.Duration, limits config.Limits) string {
	if limit := limits.MaxRuntime.Std(); limit > 0 && total > limit {
		return ", longer than the " + humanDuration(limit) + " a run is allowed"
	}
	return ""
}
