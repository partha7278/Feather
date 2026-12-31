package store

import (
	"encoding/json"
	"time"
)

// PhaseTimes is how long a run has spent in each stage, over all its batches.
type PhaseTimes map[RunPhase]time.Duration

// text is the times as the phase_times column holds them.
func (p PhaseTimes) text() string {
	if len(p) == 0 {
		return ""
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	return string(raw)
}

// parsePhaseTimes reads the phase_times column. The times are only ever shown,
// so a value that cannot be read is the same as none recorded.
func parsePhaseTimes(raw string) PhaseTimes {
	var times PhaseTimes
	if raw == "" || json.Unmarshal([]byte(raw), &times) != nil {
		return nil
	}
	return times
}

// endPhase adds the time since the current stage began to that stage's total.
func (r *Run) endPhase(now time.Time) {
	if r.PhaseStartedAt == nil {
		return
	}
	if r.PhaseTimes == nil {
		r.PhaseTimes = PhaseTimes{}
	}
	r.PhaseTimes[r.Phase] += max(0, now.Sub(*r.PhaseStartedAt))
	r.PhaseStartedAt = nil
}

// PhaseTime is how long the run has spent in a stage, including the time so
// far if it is in that stage now. A run cut off by a restart does not get its
// last stage counted: nothing recorded when it really stopped.
func (r RunSummary) PhaseTime(phase RunPhase) time.Duration {
	spent := r.PhaseTimes[phase]
	if r.FinishedAt == nil && r.PhaseStartedAt != nil && r.Phase == phase {
		spent += max(0, time.Since(*r.PhaseStartedAt))
	}
	return spent
}
