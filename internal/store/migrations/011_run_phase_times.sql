-- How long a run spent in each stage, added up over all its batches, as JSON:
-- nanoseconds keyed by the names the phase column uses.
--
-- phase_started_at is when the current stage began. It lets the page show the
-- stage in progress still counting, and is cleared when the run finishes.
--
-- '' means "not recorded", which is what every run from before this column
-- reads as.
ALTER TABLE feather_runs ADD COLUMN phase_times TEXT NOT NULL DEFAULT '';
ALTER TABLE feather_runs ADD COLUMN phase_started_at TEXT;
