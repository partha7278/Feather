package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/sync/errgroup"

	"github.com/unifers/feather/internal/archive"
	"github.com/unifers/feather/internal/config"
	"github.com/unifers/feather/internal/dest"
	"github.com/unifers/feather/internal/mongox"
	"github.com/unifers/feather/internal/notify"
	"github.com/unifers/feather/internal/pgsrc"
	"github.com/unifers/feather/internal/retry"
	"github.com/unifers/feather/internal/source"
	"github.com/unifers/feather/internal/store"
)

// Runner executes retention jobs. One instance is shared by the scheduler, the
// web UI, and manual CLI invocations.
type Runner struct {
	env      *config.Env
	mongo    *mongox.Pool
	postgres *pgsrc.Pool
	store    *store.Store
	registry *dest.Registry
	host     string
	log      *slog.Logger
	retry    retry.Policy

	// notify is swapped at runtime when the operator changes the webhook, so
	// it is read under the mutex rather than captured at construction.
	notifyMu sync.RWMutex
	notify   notify.Notifier

	// sourceFor overrides how the collection is resolved. Only tests set it.
	sourceFor func(context.Context, *config.JobConfig) (mongox.Source, error)

	// active holds a way to stop each run this process is executing, by config
	// name. A config has at most one run in flight here, which the job lease
	// guarantees.
	activeMu sync.Mutex
	active   map[string]activeRun
}

// activeRun is one in-flight run and the handle that stops it.
type activeRun struct {
	runID uuid.UUID
	stop  context.CancelCauseFunc
}

// UsePostgres gives the runner the PostgreSQL accounts. It is separate from
// New because most of what builds a runner — every test among them — has no
// use for one.
func (r *Runner) UsePostgres(pool *pgsrc.Pool) { r.postgres = pool }

// SetNotifier swaps the notification sink. Called at startup and whenever the
// setting changes, so a corrected webhook takes effect without a restart.
func (r *Runner) SetNotifier(n notify.Notifier) {
	r.notifyMu.Lock()
	defer r.notifyMu.Unlock()
	r.notify = n
}

func (r *Runner) notifier() notify.Notifier {
	r.notifyMu.RLock()
	defer r.notifyMu.RUnlock()
	return r.notify
}

func New(env *config.Env, pool *mongox.Pool, st *store.Store, registry *dest.Registry, log *slog.Logger) *Runner {
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	return &Runner{
		env: env, mongo: pool, store: st, registry: registry,
		host: host, log: log, retry: retry.DefaultPolicy,
	}
}

// Outcome summarises a finished run for the caller.
type Outcome struct {
	RunID        uuid.UUID
	Status       store.RunStatus
	DocsScanned  int64
	DocsArchived int64
	DocsDeleted  int64
	Batches      int
	BytesRaw     int64
	BytesStored  int64
	Skipped      bool
	Err          error
}

// ErrLocked means another run of the same config is already in flight.
var ErrLocked = errors.New("another run of this config is already in progress")

// ErrLeaseLost means this run's claim on the config was taken over while it was
// still working. It stops rather than risk two processes deleting at once.
var ErrLeaseLost = errors.New("this run lost its lease to another process")

// ErrStopped means an operator asked for the run to stop. It unwinds through
// the same path as any other failure, so batches already archived (and, where
// deletion is on, already deleted and recorded) stay recorded, and nothing in
// the unfinished batch is deleted.
var ErrStopped = errors.New("stopped by an operator")

// Stop asks the in-flight run of the named config to stop and reports whether
// there was one in this process to stop. It returns immediately; the run winds
// down on its own and closes its row as failed or partial.
func (r *Runner) Stop(configName string) bool {
	r.activeMu.Lock()
	defer r.activeMu.Unlock()
	a, ok := r.active[configName]
	if ok {
		a.stop(ErrStopped)
	}
	return ok
}

// StopRun stops a run by its ID, so a stale page cannot stop a later run of
// the same config. It reports whether that run was in flight here.
func (r *Runner) StopRun(runID uuid.UUID) bool {
	r.activeMu.Lock()
	defer r.activeMu.Unlock()
	for _, a := range r.active {
		if a.runID == runID {
			a.stop(ErrStopped)
			return true
		}
	}
	return false
}

// ActiveRun reports the ID of the named config's in-flight run in this
// process, if any.
func (r *Runner) ActiveRun(configName string) (uuid.UUID, bool) {
	r.activeMu.Lock()
	defer r.activeMu.Unlock()
	a, ok := r.active[configName]
	return a.runID, ok
}

func (r *Runner) register(configName string, runID uuid.UUID, stop context.CancelCauseFunc) func() {
	r.activeMu.Lock()
	if r.active == nil {
		r.active = map[string]activeRun{}
	}
	r.active[configName] = activeRun{runID: runID, stop: stop}
	r.activeMu.Unlock()
	return func() {
		r.activeMu.Lock()
		if a, ok := r.active[configName]; ok && a.runID == runID {
			delete(r.active, configName)
		}
		r.activeMu.Unlock()
	}
}

// Run executes one retention job end to end.
//
// The ordering is the safety property: records are read, written to a
// compressed local file, uploaded to every destination, verified by reading the
// stored object back, and only then deleted from the source — MongoDB or
// PostgreSQL, the same order for both. A failure at any point leaves the source
// data untouched.
func (r *Runner) Run(ctx context.Context, job *config.JobConfig, trigger store.TriggerKind) (*Outcome, error) {
	log := r.log.With("config", job.Name, "collection", job.Source.Database+"."+job.Source.Collection)

	// Checked before the lock and before anything is read: a config that would
	// write over an earlier run's archive must not get as far as opening a
	// cursor. This can only be reached by a config stored before the rule
	// existed, since saving one has been refused since.
	if err := job.CheckSafeToRun(); err != nil {
		log.Error("refusing to run an unsafe config", "error", err)
		return &Outcome{Status: store.RunFailed}, fmt.Errorf("config %s cannot be run: %w", job.Name, err)
	}

	lock, acquired, err := r.store.TryLockJob(ctx, job.Name)
	if err != nil {
		return &Outcome{Status: store.RunFailed}, err
	}
	if !acquired {
		log.Warn("skipping run, config is already running elsewhere")
		return &Outcome{Status: store.RunSkipped, Skipped: true}, ErrLocked
	}
	defer lock.Release(ctx)

	// A run is bounded so a pathological job cannot hold the lock forever.
	ctx, cancel := context.WithTimeout(ctx, job.Limits.MaxRuntime.Std())
	defer cancel()

	// Losing the lease mid-run means another process now believes it owns this
	// config. Carrying on would archive and delete the same documents twice
	// over, from two processes, which is the one thing the lease exists to
	// prevent — so a lost lease cancels the run's context and it unwinds
	// through the same path as any other failure.
	ctx, cancelOnLeaseLoss := context.WithCancelCause(ctx)
	defer cancelOnLeaseLoss(nil)
	go func() {
		select {
		case <-lock.Lost():
			cancelOnLeaseLoss(ErrLeaseLost)
		case <-ctx.Done():
		}
	}()

	q, err := resolveQuery(job, time.Now())
	if err != nil {
		return &Outcome{Status: store.RunFailed}, err
	}

	run := &store.Run{
		ID:           uuid.New(),
		ConfigName:   job.Name,
		ConfigSHA256: job.SHA256,
		Database:     job.Source.Database,
		Collection:   job.Source.Collection,
		FilterJSON:   q.text,
		Trigger:      trigger,
		Host:         r.host,
		DryRun:       job.DryRun,
	}
	if err := r.store.StartRun(ctx, run); err != nil {
		return &Outcome{Status: store.RunFailed}, err
	}
	// Registered once the row exists, so a stop always has a run ID to name.
	// Stopping cancels the same context a lost lease does: the run unwinds
	// through the ordinary failure path, which is already what keeps a
	// deadline mid-batch from deleting anything it has not stored.
	defer r.register(job.Name, run.ID, cancelOnLeaseLoss)()
	log = log.With("run_id", run.ID)
	log.Info("run started", "engine", job.Source.EngineName(), "filter", q.text, "dry_run", job.DryRun,
		"destinations", job.Destinations, "delete_after_archive", job.Retention.DeleteAfterArchive)

	outcome, runErr := r.execute(ctx, log, job, run, q)

	// A cancelled context says nothing about why. When feather cancelled it
	// deliberately, say so: "context canceled" in the catalogue against a run
	// that stopped because it lost its lease tells an operator nothing, and it
	// is the one cause worth investigating.
	if runErr != nil {
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) && !errors.Is(cause, context.DeadlineExceeded) {
			runErr = fmt.Errorf("%w: %w", cause, runErr)
		}
	}

	run.Status = store.RunSuccess
	switch {
	case job.DryRun:
		run.Status = store.RunDryRun
	case runErr != nil:
		run.Status = store.RunFailed
		run.Error = runErr.Error()
		// Batches that completed before the failure did upload and delete
		// correctly, so the run is partial rather than a total loss.
		if run.BatchCount > 0 {
			run.Status = store.RunPartial
		}
	}

	// The run row must be closed even if the run's context expired, otherwise it
	// stays "running" forever.
	closeCtx, closeCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer closeCancel()
	if err := r.store.FinishRun(closeCtx, run); err != nil {
		log.Error("could not close run row", "error", err)
	}

	outcome.RunID = run.ID
	outcome.Status = run.Status
	outcome.Err = runErr

	// The terminal event of an unattended job that deletes production data is
	// the one line an operator greps for. Logging a failed run at info meant
	// anyone alerting on level=ERROR saw the caller's line, if anything, and
	// never the summary that says what actually happened.
	level := slog.LevelInfo
	if run.Status == store.RunFailed || run.Status == store.RunPartial {
		level = slog.LevelError
	}
	log.Log(ctx, level, "run finished",
		"status", run.Status,
		"scanned", run.DocsScanned,
		"archived", run.DocsArchived,
		"deleted", run.DocsDeleted,
		"batches", run.BatchCount,
		"raw", config.HumanBytes(run.BytesRaw),
		"stored", config.HumanBytes(run.BytesCompressed),
		"duration", time.Since(run.StartedAt).Round(time.Second),
		"error", runErr)

	r.announce(ctx, job, run, runErr)
	return outcome, runErr
}

// announce tells whoever is listening how the run ended.
//
// A dry run is deliberately silent: it changed nothing, and paging someone
// about a rehearsal is how people learn to ignore the alerts.
func (r *Runner) announce(ctx context.Context, job *config.JobConfig, run *store.Run, runErr error) {
	sink := r.notifier()
	if sink == nil || job.DryRun {
		return
	}

	kind := notify.KindRunSucceeded
	if run.Status == store.RunFailed || run.Status == store.RunPartial {
		kind = notify.KindRunFailed
	}

	message := ""
	if runErr != nil {
		message = runErr.Error()
	}
	sink.Notify(ctx, notify.Event{
		Kind:         kind,
		Host:         r.host,
		ConfigName:   job.Name,
		RunID:        run.ID.String(),
		Status:       string(run.Status),
		At:           time.Now().UTC(),
		DocsArchived: run.DocsArchived,
		DocsDeleted:  run.DocsDeleted,
		Summary:      notify.Describe(job.Name, string(run.Status), run.DocsArchived, run.DocsDeleted, runErr),
		Error:        message,
	})
}

func (r *Runner) execute(ctx context.Context, log *slog.Logger, job *config.JobConfig, run *store.Run, q *query) (*Outcome, error) {
	outcome := &Outcome{}

	// The counters are copied out on the way past whatever happens, not only on
	// the success path. A run that failed at batch 40 of 100 really did archive
	// and delete 39 batches' worth, and reporting DocsDeleted: 0 for it made the
	// caller's log disagree with both the run row and MongoDB.
	defer func() {
		outcome.DocsScanned = run.DocsScanned
		outcome.DocsArchived = run.DocsArchived
		outcome.DocsDeleted = run.DocsDeleted
		outcome.Batches = run.BatchCount
		outcome.BytesRaw = run.BytesRaw
		outcome.BytesStored = run.BytesCompressed
	}()

	targets, err := r.registry.Resolve(job.Destinations)
	if err != nil {
		return outcome, err
	}

	src, err := r.source(ctx, job, q)
	if err != nil {
		return outcome, err
	}

	// Fence the run at the highest id that exists right now. The cursor and
	// every delete are bounded by the fence, so a record written while the run
	// is working belongs to the next run rather than being swept up by this one.
	r.setPhase(ctx, log, run, store.PhaseCounting)
	found, err := src.Fence(ctx)
	if err != nil {
		return outcome, err
	}
	if !found {
		log.Info("documents matched", "count", 0)
		return outcome, nil
	}

	matching, err := src.Count(ctx)
	if err != nil {
		return outcome, fmt.Errorf("counting matching documents: %w", err)
	}
	log.Info("documents matched", "count", matching)
	if matching == 0 {
		return outcome, nil
	}
	// Kept on the run so progress can be reported against it: the count was
	// previously computed, logged and thrown away, which is why a long run
	// could only be watched by refreshing a page and squinting at a rising
	// number with nothing to compare it to.
	run.DocsMatched = matching
	if err := r.store.UpdateRunProgress(ctx, run); err != nil {
		log.Warn("could not record the matched count", "error", err)
	}

	cursor, err := src.OpenCursor(ctx, job.Batch.FetchSize)
	if err != nil {
		return outcome, err
	}
	defer func() {
		if err := cursor.Close(context.WithoutCancel(ctx)); err != nil {
			log.Warn("closing cursor", "error", err)
		}
	}()

	spoolDir := filepath.Join(r.env.SpoolDir, job.Name)
	seq := 0

	for {
		r.setPhase(ctx, log, run, store.PhaseFetching)
		batch, more, err := r.fillBatch(ctx, cursor, job, spoolDir, run)
		if err != nil {
			return outcome, err
		}
		if batch == nil {
			break
		}

		seq++
		err = r.shipBatch(ctx, log, job, run, src, targets, batch, seq)
		discardErr := batch.spool.Discard()
		if err != nil {
			return outcome, err
		}
		if discardErr != nil {
			log.Warn("could not remove spool file", "path", batch.result.Path, "error", discardErr)
		}

		run.BatchCount = seq
		if err := r.store.UpdateRunProgress(ctx, run); err != nil {
			log.Warn("could not flush run progress", "error", err)
		}

		if !more {
			break
		}
		if job.Limits.MaxDocsPerRun > 0 && run.DocsScanned >= int64(job.Limits.MaxDocsPerRun) {
			log.Info("reached limits.maxDocsPerRun, stopping this run", "limit", job.Limits.MaxDocsPerRun)
			break
		}
	}

	return outcome, nil
}

// progressFlushEvery bounds how often a filling batch writes its counters.
const progressFlushEvery = 2 * time.Second

// setPhase records the stage the run has moved into. It is for watching a run,
// not for its correctness, so a failure to write it is only logged.
func (r *Runner) setPhase(ctx context.Context, log *slog.Logger, run *store.Run, phase store.RunPhase) {
	if err := r.store.UpdateRunPhase(ctx, run, phase); err != nil && ctx.Err() == nil {
		log.Warn("could not record run phase", "phase", phase, "error", err)
	}
}

type batch struct {
	spool  *archive.Spool
	result *archive.Result
}

// fillBatch reads documents into a fresh spool file until a size or count limit
// is reached. The returned bool reports whether the cursor has more to give.
func (r *Runner) fillBatch(ctx context.Context, cursor source.Stream, job *config.JobConfig, spoolDir string, run *store.Run) (*batch, bool, error) {
	spool, err := archive.NewSpool(spoolDir, job.Name, job.Compression)
	if err != nil {
		return nil, false, err
	}

	remaining := int64(-1)
	if job.Limits.MaxDocsPerRun > 0 {
		remaining = int64(job.Limits.MaxDocsPerRun) - run.DocsScanned
		if remaining <= 0 {
			_ = spool.Discard()
			return nil, false, nil
		}
	}

	more := true
	lastFlush := time.Now()
	for {
		// A batch can take minutes to fill. Without this the scanned count only
		// moved between batches, so a healthy fetch looked frozen.
		if time.Since(lastFlush) >= progressFlushEvery {
			lastFlush = time.Now()
			if err := r.store.UpdateRunProgress(ctx, run); err != nil {
				r.log.Warn("could not flush run progress", "config", job.Name, "error", err)
			}
		}
		if spool.DocCount() >= int64(job.Batch.MaxDocs) || spool.RawBytes() >= int64(job.Batch.MaxBytes) {
			break
		}
		if remaining >= 0 && spool.DocCount() >= remaining {
			break
		}

		doc, ok, err := cursor.Next(ctx)
		if err != nil {
			_ = spool.Discard()
			return nil, false, err
		}
		if !ok {
			more = false
			break
		}
		if err := spool.Add(doc); err != nil {
			_ = spool.Discard()
			return nil, false, err
		}
		run.DocsScanned++
	}

	if spool.IsEmpty() {
		_ = spool.Discard()
		return nil, false, nil
	}
	return &batch{spool: spool}, more, nil
}

// shipBatch uploads one spooled file everywhere it belongs, verifies each copy,
// and deletes the source documents once all copies are confirmed.
func (r *Runner) shipBatch(ctx context.Context, log *slog.Logger, job *config.JobConfig, run *store.Run,
	src source.Source, targets []dest.Destination, b *batch, seq int) error {

	baseKey := config.RenderKey(job.Output.KeyTemplate, config.KeyVars{
		Database:   job.Source.Database,
		Collection: job.Source.Collection,
		Config:     job.Name,
		RunID:      run.ID.String(),
		Seq:        seq,
		Extension:  job.Extension(),
		At:         run.StartedAt,
	})

	result, err := b.spool.Finish(filepath.Base(baseKey))
	if err != nil {
		return err
	}
	b.result = result

	log = log.With("batch", seq, "docs", result.DocCount)
	log.Info("batch spooled",
		"raw", config.HumanBytes(result.BytesRaw),
		"compressed", config.HumanBytes(result.BytesCompressed),
		"ratio", compressionRatio(result),
		"sha256", result.SHA256)

	if job.DryRun {
		for _, target := range targets {
			log.Info("dry run: would upload", "destination", target.Alias(),
				"bucket", target.Info().Bucket, "key", target.Key(baseKey))
		}
		if job.Retention.DeleteAfterArchive {
			log.Info("dry run: would delete these records from the source")
		}
		run.DocsArchived += result.DocCount
		run.BytesRaw += result.BytesRaw
		run.BytesCompressed += result.BytesCompressed
		return nil
	}

	artifact := &store.Artifact{
		RunID:           run.ID,
		ConfigName:      job.Name,
		Database:        job.Source.Database,
		Collection:      job.Source.Collection,
		BatchSeq:        seq,
		FileName:        result.FileName,
		Format:          job.Output.Format,
		Codec:           job.Compression.Codec,
		DocCount:        result.DocCount,
		BytesRaw:        result.BytesRaw,
		BytesCompressed: result.BytesCompressed,
		SHA256:          result.SHA256,
		MinID:           result.MinID,
		MaxID:           result.MaxID,
		MinTS:           result.MinTS,
		MaxTS:           result.MaxTS,
		Engine:          job.Source.EngineName(),
	}
	if err := r.store.InsertArtifact(ctx, artifact); err != nil {
		return err
	}

	r.setPhase(ctx, log, run, store.PhaseUploading)
	if err := r.uploadEverywhere(ctx, log, job, run, targets, b, artifact, baseKey); err != nil {
		return err
	}

	run.DocsArchived += result.DocCount
	run.BytesRaw += result.BytesRaw
	run.BytesCompressed += result.BytesCompressed

	if !job.Retention.DeleteAfterArchive {
		return nil
	}

	// Every copy is stored and verified; the source documents may now go.
	r.setPhase(ctx, log, run, store.PhaseDeleting)
	deleted, err := src.DeleteByIDs(ctx, log, b.spool.IDs(), job.Retention.DeleteBatchSize, job.Retention.ParallelDeletes)

	// Counted before the error is checked, and recorded before it is returned.
	// A failure partway through returns the number of chunks that did succeed,
	// and those documents really are gone — dropping the count on the error
	// path left the run row and the catalogue both claiming nothing had been
	// deleted from a collection that was missing rows.
	run.DocsDeleted += deleted
	if markErr := r.store.MarkArtifactDeleted(context.WithoutCancel(ctx), artifact.ID, deleted); markErr != nil {
		// This is the one place feather can fail *after* destroying something.
		// The documents are gone; if the catalogue does not say which archive
		// holds them, the answer to "where did they go?" is lost with them. So
		// it stops the run loudly rather than carrying on to the next batch.
		log.Error("documents were deleted but the catalogue could not record it",
			"artifact", artifact.ID, "deleted", deleted, "error", markErr)
		if err == nil {
			return fmt.Errorf("deleted %d documents from %s.%s but could not record it against archive %s: %w",
				deleted, job.Source.Database, job.Source.Collection, result.FileName, markErr)
		}
	}
	if err != nil {
		return err
	}

	// A shortfall means some documents stopped matching the filter between the
	// read and the delete. They are intentionally left in place — but it is
	// worth a warning, not an info line: it means the collection is being
	// written while the retention window is being archived, which is usually a
	// sign the filter is not as settled as the operator believes.
	if deleted < result.DocCount {
		log.Warn("some archived documents no longer matched the filter and were kept",
			"archived", result.DocCount, "deleted", deleted, "kept", result.DocCount-deleted)
	}
	log.Info("batch complete", "deleted", deleted)
	return nil
}

// uploadEverywhere puts the batch on every destination in parallel and verifies
// each one. Any failure aborts before deletion — that is the whole point.
func (r *Runner) uploadEverywhere(ctx context.Context, log *slog.Logger, job *config.JobConfig, run *store.Run,
	targets []dest.Destination, b *batch, artifact *store.Artifact, baseKey string) error {

	meta := dest.Metadata{
		SHA256:     b.result.SHA256,
		DocCount:   b.result.DocCount,
		Config:     job.Name,
		RunID:      run.ID.String(),
		Collection: job.Source.Database + "." + job.Source.Collection,
	}

	rows := make([]*store.ArtifactDestination, len(targets))
	for i, target := range targets {
		info := target.Info()
		rows[i] = &store.ArtifactDestination{
			ArtifactID:   artifact.ID,
			Alias:        info.Alias,
			Provider:     info.Provider,
			Bucket:       info.Bucket,
			ObjectKey:    target.Key(baseKey),
			Region:       info.Region,
			Endpoint:     info.Endpoint,
			StorageClass: info.StorageClass,
			SizeBytes:    b.result.BytesCompressed,
		}
		if err := r.store.InsertArtifactDestination(ctx, rows[i]); err != nil {
			return err
		}
	}

	group, groupCtx := errgroup.WithContext(ctx)
	var mu sync.Mutex

	for i, target := range targets {
		row := rows[i]
		group.Go(func() error {
			err := r.uploadOne(groupCtx, log, target, row, b, meta, job.ShouldVerify())
			// Recording the failure uses the parent context: the group's context
			// is already cancelled by the time we get here.
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if markErr := r.store.MarkDestinationFailed(context.WithoutCancel(ctx), row.ID, describeUploadError(ctx, err)); markErr != nil {
					log.Warn("could not record destination failure", "destination", row.Alias, "error", markErr)
				}
				return err
			}
			log.Info("copy verified", "destination", row.Alias, "bucket", row.Bucket, "key", row.ObjectKey)
			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return fmt.Errorf("batch not stored everywhere, keeping source documents: %w", err)
	}
	return nil
}

func (r *Runner) uploadOne(ctx context.Context, log *slog.Logger, target dest.Destination,
	row *store.ArtifactDestination, b *batch, meta dest.Metadata, verify bool) error {

	var handle string
	err := retry.Do(ctx, log, r.retry, "upload to "+target.Alias(), func(ctx context.Context) error {
		// A fresh handle per attempt, not just per destination: a retry has to
		// start from the beginning of the file, and the previous attempt may
		// have read part or all of it. Opening again is also what keeps the
		// parallel uploads from sharing a file offset.
		file, err := b.spool.Open()
		if err != nil {
			return retry.Permanent(err)
		}
		defer func() { _ = file.Close() }()

		handle, err = target.Upload(ctx, row.ObjectKey, file, b.result.BytesCompressed, meta)
		return err
	})
	if err != nil {
		return err
	}

	row.ETag = handle
	if err := r.store.MarkDestinationUploaded(ctx, row.ID, handle, b.result.BytesCompressed); err != nil {
		return err
	}

	if !verify {
		return nil
	}

	// Verification is retried on its own. Read-after-write on an object store
	// is usually immediate but not always, and a copy that is genuinely wrong
	// stays wrong — Retryable sends a checksum mismatch round again, which
	// costs one extra download and rules out a transient read.
	err = retry.Do(ctx, log, r.retry, "verify "+target.Alias(), func(ctx context.Context) error {
		return target.Verify(ctx, dest.StoredObject{
			Key:    row.ObjectKey,
			Handle: handle,
			Size:   b.result.BytesCompressed,
			SHA256: b.result.SHA256,
		})
	})
	if err != nil {
		return err
	}
	return r.store.MarkDestinationVerified(ctx, row.ID)
}

// describeUploadError keeps the catalogue honest about cause. When one
// destination fails, the shared context cancels the others mid-transfer; those
// siblings would otherwise be recorded with a bare "context canceled", which
// reads like three independent failures instead of one.
func describeUploadError(ctx context.Context, err error) string {
	if errors.Is(err, context.Canceled) && ctx.Err() == nil {
		return "aborted: another destination for this batch failed, so this upload was stopped"
	}
	return err.Error()
}

func compressionRatio(result *archive.Result) string {
	if result.BytesCompressed == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.1fx", float64(result.BytesRaw)/float64(result.BytesCompressed))
}

// query is a config's filter resolved for one run: time tokens evaluated, and
// parsed into whatever form its engine wants.
type query struct {
	// text is the resolved filter as the run row and the log record it.
	text string

	mongoFilter     bson.D
	mongoProjection bson.D
	sql             string
}

// resolveQuery evaluates the filter's time tokens against now and parses it.
// It runs before the run row is opened, so a filter that cannot be understood
// fails without leaving a run behind.
func resolveQuery(job *config.JobConfig, now time.Time) (*query, error) {
	now = job.Schedule.LocalTime(now)
	if job.Source.IsPostgres() {
		condition, err := job.Source.SQLFilter()
		if err != nil {
			return nil, err
		}
		resolved, err := config.ResolveSQLTimeTokens(condition, now)
		if err != nil {
			return nil, fmt.Errorf("resolving filter for %s: %w", job.Name, err)
		}
		text := resolved
		if text == "" {
			text = "TRUE"
		}
		return &query{text: text, sql: resolved}, nil
	}

	resolvedFilter, err := config.ResolveTimeTokens(job.Source.Filter, now)
	if err != nil {
		return nil, fmt.Errorf("resolving filter for %s: %w", job.Name, err)
	}
	// The config file's formatting would otherwise put newlines through the log
	// line and the catalogue row.
	var compactFilter bytes.Buffer
	if err := json.Compact(&compactFilter, resolvedFilter); err == nil {
		resolvedFilter = compactFilter.Bytes()
	}
	filter, err := mongox.ParseFilter(resolvedFilter)
	if err != nil {
		return nil, err
	}
	projection, err := mongox.ParseProjection(job.Source.Projection)
	if err != nil {
		return nil, err
	}
	return &query{text: string(resolvedFilter), mongoFilter: filter, mongoProjection: projection}, nil
}

// source resolves what a job reads from and binds the run's filter to it.
//
// Split out so a test can supply its own: the runner otherwise reaches a real
// *mongo.Collection through the pool, and the property most worth testing —
// that a failed upload deletes nothing — needs neither a database nor a bucket.
func (r *Runner) source(ctx context.Context, job *config.JobConfig, q *query) (source.Source, error) {
	if job.Source.IsPostgres() {
		if r.postgres == nil {
			return nil, errors.New("this process has no PostgreSQL accounts loaded")
		}
		db, err := r.postgres.Get(ctx, job.Source.PostgresSource)
		if err != nil {
			return nil, err
		}
		return pgsrc.Bind(ctx, db, job.Source.Database, job.Source.Collection, q.sql, job.Source.TimestampField)
	}

	var coll mongox.Source
	if r.sourceFor != nil {
		found, err := r.sourceFor(ctx, job)
		if err != nil {
			return nil, err
		}
		coll = found
	} else {
		client, err := r.mongo.Get(ctx, job.Source.MongoSource)
		if err != nil {
			return nil, err
		}
		collection, err := client.Collection(job.Source.Database, job.Source.Collection, job.Source.ReadPreference)
		if err != nil {
			return nil, err
		}
		coll = mongox.NewSource(collection)
	}
	return mongox.Bind(coll, q.mongoFilter, q.mongoProjection, job.Source.TimestampField), nil
}
