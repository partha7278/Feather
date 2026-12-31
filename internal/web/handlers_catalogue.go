package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/unifers/feather/internal/config"
	"github.com/unifers/feather/internal/store"
)

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	totals, err := s.app.Store.Totals(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	recent, err := s.app.Store.RecentRuns(r.Context(), "", 8)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	usage, err := s.app.Store.StorageByDestination(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	jobs, err := s.app.Store.ListJobs(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	now := time.Now()
	activity, err := s.app.Store.DailyActivity(r.Context(), now, activityDays)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	history, err := s.app.Store.ConfigActivity(r.Context(), now, activityDays)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	latest, err := s.app.Store.LatestArchiveRuns(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	health, err := s.app.Store.ConfigHealthAll(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	// Leases rather than this process's own map, so a run started by another
	// feather against the same database still reads as running here.
	running, err := s.app.Store.RunningConfigs(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	// A chart of one or two days is mostly blank, so until there are more the
	// page shows what the latest run did instead.
	chart := newActivityChart(activity)
	var flow *runFlow
	if last := newest(latest); last != nil && (chart == nil || chart.Active < sparseDays) {
		artifacts, files, err := s.app.Store.Artifacts(r.Context(), store.ArtifactQuery{RunID: last.RunID.String(), Limit: 500})
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		flow = newRunFlow(*last, artifacts, files)
	}

	s.render(w, r, "dashboard", pageData{
		Title: "Overview",
		Nav:   "dashboard",
		Data: map[string]any{
			"Totals":   totals,
			"Recent":   recent,
			"Activity": chart,
			"Flow":     flow,
			"Storage":  newStorageChart(usage),
			"Board":    newStatusBoard(jobs, latest, health, history, running, s.app.Scheduler.NextRuns()),
			"NeedsSetupSteps": map[string]bool{
				// Either engine will do: the step is "have something to
				// archive from".
				"mongo":        totals.MongoSources == 0 && totals.PostgresSources == 0,
				"destinations": totals.Destinations == 0,
				"configs":      totals.Configs == 0,
			},
		},
	})
}

// handleBackups is the archive catalogue: every file feather has written, with
// its date, document count, size, and the exact location of every copy.
func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	page := max(1, atoiOr(query.Get("page"), 1))
	const perPage = 50

	filter := store.ArtifactQuery{
		ConfigName:  query.Get("config"),
		RunID:       query.Get("run"),
		Search:      query.Get("q"),
		DeletedOnly: query.Get("deleted") == "1",
		Limit:       perPage,
		Offset:      (page - 1) * perPage,
	}

	artifacts, total, err := s.app.Store.Artifacts(r.Context(), filter)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	jobs, err := s.app.Store.ListJobs(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	// Imports write into MongoDB from a stored copy, so only those rows get a
	// tick box, and a page with none gets no import bar.
	importable := 0
	for _, item := range artifacts {
		if len(item.Copies) > 0 && !item.IsPostgres() {
			importable++
		}
	}

	pages := int((total + perPage - 1) / perPage)
	s.render(w, r, "backups", pageData{
		Title: "Archives",
		Nav:   "backups",
		Data: map[string]any{
			"Artifacts":  artifacts,
			"Importable": importable,
			"Total":      total,
			"Page":       page,
			"Pages":      pages,
			"HasPrev":    page > 1,
			"HasNext":    page < pages,
			"Filter":     filter,
			"Jobs":       jobs,
		},
	})
}

// runsPageSize is how many runs one page shows.
const runsPageSize = 50

// runStatuses are the states the runs page can be filtered to, in the order
// its dropdown lists them.
var runStatuses = []store.RunStatus{
	store.RunRunning, store.RunSuccess, store.RunPartial, store.RunFailed, store.RunDryRun, store.RunSkipped,
}

// dateParam reads a date input's value as the start of that day, in the zone
// the pages show times in. Anything that is not a date is no filter at all.
func dateParam(r *http.Request, name string) (time.Time, string) {
	raw := r.URL.Query().Get(name)
	day, err := time.ParseInLocation(time.DateOnly, raw, time.Local)
	if err != nil {
		return time.Time{}, ""
	}
	return day, raw
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.app.Store.ListJobs(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	// The filter is a config's ID, so a link to its runs outlives a rename. A
	// name works too: runs outlive their config, and one that is gone has
	// nothing else to be found by.
	configKey := r.URL.Query().Get("config")
	query := store.RunQuery{ConfigName: configKey, Limit: runsPageSize}
	knownJob := false
	for _, job := range jobs {
		if job.ID == configKey || job.Config.Name == configKey {
			configKey, query.ConfigName, knownJob = job.ID, job.Config.Name, true
			break
		}
	}
	for _, status := range runStatuses {
		if string(status) == r.URL.Query().Get("status") {
			query.Status = status
		}
	}
	from, fromText := dateParam(r, "from")
	to, toText := dateParam(r, "to")
	query.From = from
	if toText != "" {
		// The last day is included, so the bound is the start of the next one.
		query.Before = to.AddDate(0, 0, 1)
	}
	page := 1
	if parsed, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && parsed > 0 && parsed < math.MaxInt32 {
		page = parsed
	}
	query.Offset = (page - 1) * runsPageSize

	runs, total, err := s.app.Store.Runs(r.Context(), query)
	pages := int((total + runsPageSize - 1) / runsPageSize)
	if err == nil && pages > 0 && page > pages {
		// A bookmarked page that no longer exists shows the last one that does.
		page = pages
		query.Offset = (page - 1) * runsPageSize
		runs, total, err = s.app.Store.Runs(r.Context(), query)
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, "runs", pageData{
		Title: "Runs",
		Nav:   "runs",
		Data: map[string]any{
			"Runs":       runs,
			"Jobs":       jobs,
			"ConfigName": query.ConfigName,
			"ConfigKey":  configKey,
			"KnownJob":   knownJob,
			"Status":     string(query.Status),
			"Statuses":   runStatuses,
			"From":       fromText,
			"To":         toText,
			"Today":      time.Now().Format(time.DateOnly),
			"Filtered":   query.Status != "" || fromText != "" || toText != "",
			"Total":      total,
			"Page":       page,
			"Pages":      pages,
			"HasPrev":    page > 1,
			"HasNext":    page < pages,
		},
	})
}

func (s *Server) handleRunDetail(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}

	run, err := s.app.Store.Run(r.Context(), id)
	if err != nil {
		s.notFound(w, r)
		return
	}
	filter, err := s.app.Store.RunFilter(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	artifacts, files, err := s.app.Store.Artifacts(r.Context(), store.ArtifactQuery{RunID: id.String(), Limit: 500})
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	// Only while there is something to watch. A finished run never changes,
	// and a page left open on one should not keep waking the database.
	refresh := 0
	var steps []runStep
	estimate := ""
	if run.FinishedAt == nil {
		refresh = 5
		// The config's current deletion setting, which is what the run was
		// started with unless someone changed it mid-run. A config deleted since
		// simply shows no delete step.
		deletes := false
		var limits config.Limits
		if record, err := s.app.Store.JobByName(r.Context(), run.ConfigName); err == nil {
			deletes = record.Config.Retention.DeleteAfterArchive
			limits = record.Config.Limits
		}
		steps = runSteps(run, deletes)
		estimate = s.runEstimate(r.Context(), run, limits)
	}

	s.render(w, r, "run_detail", pageData{
		Title:   "Run " + run.ConfigName,
		Nav:     "runs",
		Refresh: refresh,
		Data: map[string]any{
			"Run":       run,
			"Filter":    filter,
			"Artifacts": artifacts,
			"Files":     files,
			"Flow":      newRunFlow(run, artifacts, files),
			"Steps":     steps,
			"Estimate":  estimate,
			"Stages":    stageTimes(run),
		},
	})
}

// --- small helpers ---------------------------------------------------------

func atoiOr(raw string, fallback int) int {
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func contextWithTimeout(r *http.Request, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), timeout)
}

// handleArtifactDownload streams one archive back to the browser.
//
// The catalogue could always say where a copy was; it could not hand it to you.
// For an operator answering "what was in the January orders?", downloading the
// file is the shortest path there is — and it is the same read path `feather
// verify` uses, so a download that succeeds is also a check that the copy is
// still intact.
func (s *Server) handleArtifactDownload(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}

	item, err := s.app.Store.ArtifactByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		s.serverError(w, r, err)
		return
	}

	body, alias, err := s.openArchive(r.Context(), item)
	if err != nil {
		s.setFlash(w, "error", "%s could not be downloaded: %s", item.FileName, config.RedactSecrets(err.Error()))
		http.Redirect(w, r, "/backups", http.StatusSeeOther)
		return
	}
	defer func() { _ = body.Close() }()

	s.audit(r, store.AuditArchiveDownloaded, "archive", item.ID.String(),
		fmt.Sprintf("%s from %s", item.FileName, alias))

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", attachmentDisposition(item.FileName))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if item.BytesCompressed > 0 {
		w.Header().Set("Content-Length", fmt.Sprint(item.BytesCompressed))
	}

	if _, err := io.Copy(w, body); err != nil {
		// The status line is long gone, so there is nowhere to report this to
		// the browser. The log is the only honest record that the download was
		// truncated.
		s.log.Warn("archive download did not complete",
			"archive", item.FileName, "destination", alias, "error", err)
	}
}

// attachmentDisposition builds a Content-Disposition header for a file name
// that came out of the catalogue. The name is not trusted: control characters
// are dropped so it cannot break the header, path separators are cut away, and
// mime.FormatMediaType does the quoting, so a quote cannot smuggle in extra
// parameters.
func attachmentDisposition(fileName string) string {
	name := strings.Map(func(c rune) rune {
		if c < 0x20 || c == 0x7f {
			return -1
		}
		return c
	}, fileName)
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	if name == "." || name == "/" {
		name = ""
	}
	if name != "" {
		if header := mime.FormatMediaType("attachment", map[string]string{"filename": name}); header != "" {
			// A plain token comes back unquoted; quoting a token is always
			// safe and keeps the header the shape it has always had.
			if header == "attachment; filename="+name {
				return `attachment; filename="` + name + `"`
			}
			return header
		}
	}
	return mime.FormatMediaType("attachment", map[string]string{"filename": "archive.ndjson.gz"})
}

// openArchive finds a readable copy of an archive, trying each destination in
// turn so one broken bucket does not make the file unreachable.
func (s *Server) openArchive(ctx context.Context, item store.ArtifactWithCopies) (io.ReadCloser, string, error) {
	if len(item.Copies) == 0 {
		return nil, "", fmt.Errorf("no copies of %s are recorded", item.FileName)
	}
	var failures []string
	for _, copy := range item.Copies {
		target, err := s.app.Registry.Get(copy.Alias)
		if err != nil {
			failures = append(failures, copy.Alias+": no longer configured")
			continue
		}
		body, err := target.Open(ctx, copy.ObjectKey, copy.ETag)
		if err != nil {
			failures = append(failures, copy.Alias+": "+err.Error())
			continue
		}
		return body, copy.Alias, nil
	}
	return nil, "", errors.New(strings.Join(failures, "; "))
}
