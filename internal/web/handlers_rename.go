package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/unifers/feather/internal/config"
	"github.com/unifers/feather/internal/dest"
	"github.com/unifers/feather/internal/store"
)

// renameTimeout bounds one rename. An S3 rename re-reads every copy before it
// deletes the original, so a large archive on a slow bucket takes a while.
const renameTimeout = 30 * time.Minute

// renameMu lets one rename run at a time. Two renames of the same archive
// racing would each copy and delete, and the catalogue would end up following
// whichever finished last.
var renameMu sync.Mutex

// archiveStemRe is what a new file name may be made of, before its extension.
// It is narrower than what S3 or Drive accept on purpose: these names end up
// in URLs, shell commands and Content-Disposition headers.
var archiveStemRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)

// archiveSuffixes are the extensions a rename keeps, longest first. The codec
// is read from the name when the catalogue row does not say, so a rename must
// not be a way to change it.
var archiveSuffixes = []string{
	".ndjson.gz", ".ndjson.zst", ".ndjson.zstd",
	".jsonl.gz", ".jsonl.zst", ".json.gz", ".json.zst",
	".gz", ".zst", ".zstd", ".ndjson",
}

// splitArchiveName separates a file name into the part an operator may change
// and the extension that stays.
func splitArchiveName(name string) (stem, suffix string) {
	for _, candidate := range archiveSuffixes {
		if strings.HasSuffix(name, candidate) && len(name) > len(candidate) {
			return strings.TrimSuffix(name, candidate), candidate
		}
	}
	return name, ""
}

// newArchiveName validates what was typed and puts the extension back. Typing
// the extension as well is forgiven rather than doubled.
func newArchiveName(typed, suffix string) (string, error) {
	stem := strings.TrimSpace(typed)
	if suffix != "" {
		stem = strings.TrimSuffix(stem, suffix)
	}
	if stem == "" {
		return "", errors.New("enter a new name")
	}
	if !archiveStemRe.MatchString(stem) {
		return "", errors.New("use letters, numbers, dots, dashes and underscores, starting with a letter or number, up to 200 characters")
	}
	return stem + suffix, nil
}

// renamedKey is an object key with its last segment replaced, so the copy
// stays in the folder its destination filed it under.
func renamedKey(key, name string) string {
	dir, _ := path.Split(key)
	return dir + name
}

func (s *Server) artifactFromPath(w http.ResponseWriter, r *http.Request) (store.ArtifactWithCopies, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return store.ArtifactWithCopies{}, false
	}
	item, err := s.app.Store.ArtifactByID(r.Context(), id)
	if err != nil {
		s.notFoundOrError(w, r, err)
		return store.ArtifactWithCopies{}, false
	}
	return item, true
}

func (s *Server) handleArtifactRenameForm(w http.ResponseWriter, r *http.Request) {
	item, ok := s.artifactFromPath(w, r)
	if !ok {
		return
	}
	stem, _ := splitArchiveName(item.FileName)
	s.renderRename(w, r, item, stem, nil)
}

func (s *Server) renderRename(w http.ResponseWriter, r *http.Request, item store.ArtifactWithCopies, typed string, problem error) {
	_, suffix := splitArchiveName(item.FileName)
	data := pageData{
		Title: "Rename " + item.FileName,
		Nav:   "backups",
		Data: map[string]any{
			"Item":    item,
			"Stem":    typed,
			"Suffix":  suffix,
			"Blocker": s.renameBlocker(r.Context(), item),
		},
	}
	if problem != nil {
		data.Flash = &flash{Kind: "error", Message: problem.Error()}
	}
	s.render(w, r, "archive_rename", data)
}

// renameBlocker says why this archive cannot be renamed right now, or "".
func (s *Server) renameBlocker(ctx context.Context, item store.ArtifactWithCopies) string {
	if len(item.Copies) == 0 {
		return "No copies of this archive are recorded, so there is nothing to rename."
	}
	if run, err := s.app.Store.Run(ctx, item.RunID); err == nil && run.Status == store.RunRunning {
		return "The run that wrote this archive is still going. Rename it once the run has finished."
	}
	return ""
}

// handleArtifactRename renames every stored copy of one archive, then the
// catalogue entry. Each copy's new key is recorded the moment it lands, so a
// failure part way leaves the catalogue pointing at every object correctly,
// and submitting again finishes the job.
func (s *Server) handleArtifactRename(w http.ResponseWriter, r *http.Request) {
	item, ok := s.artifactFromPath(w, r)
	if !ok {
		return
	}
	back := "/backups/" + item.ID.String() + "/rename"

	if blocker := s.renameBlocker(r.Context(), item); blocker != "" {
		s.setFlash(w, "error", "%s", blocker)
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}

	typed := r.PostFormValue("name")
	_, suffix := splitArchiveName(item.FileName)
	newName, err := newArchiveName(typed, suffix)
	if err != nil {
		s.renderRename(w, r, item, typed, err)
		return
	}
	if newName == item.FileName && allCopiesAt(item, newName) {
		s.setFlash(w, "info", "%s already has that name.", item.FileName)
		http.Redirect(w, r, "/backups", http.StatusSeeOther)
		return
	}

	if !renameMu.TryLock() {
		s.renderRename(w, r, item, typed, errors.New("another rename is in progress — try again in a moment"))
		return
	}
	defer renameMu.Unlock()

	// Detached from the request: a closed browser tab must not cut a rename
	// off between copying an object and deleting the original.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), renameTimeout)
	defer cancel()

	var failures, notes []string
	for _, copy := range item.Copies {
		newKey := renamedKey(copy.ObjectKey, newName)
		if copy.ObjectKey == newKey {
			continue // done by an earlier attempt
		}
		if copy.Status != store.DestVerified && copy.Status != store.DestUploaded {
			notes = append(notes, fmt.Sprintf("%s was skipped: the copy there is %s", copy.Alias, copy.Status))
			continue
		}
		target, err := s.app.Registry.Get(copy.Alias)
		if err != nil {
			failures = append(failures, copy.Alias+": the destination is no longer configured")
			continue
		}
		renamer, ok := target.(dest.Renamer)
		if !ok {
			failures = append(failures, copy.Alias+": this destination cannot rename files")
			continue
		}

		size := copy.SizeBytes
		if size == 0 {
			size = item.BytesCompressed
		}
		handle, err := renamer.Rename(ctx, dest.StoredObject{
			Key: copy.ObjectKey, Handle: copy.ETag, Size: size, SHA256: item.SHA256,
		}, newKey)
		var leftover *dest.LeftoverError
		switch {
		case errors.As(err, &leftover):
			notes = append(notes, copy.Alias+": "+leftover.Error())
		case err != nil:
			failures = append(failures, copy.Alias+": "+config.RedactSecrets(err.Error()))
			continue
		}
		if err := s.app.Store.MoveArtifactCopy(ctx, copy, newKey, handle); err != nil {
			// The object moved but the catalogue did not follow. Say exactly
			// where it is now, since nothing else will.
			s.log.Error("renamed an object but could not record its new key",
				"archive", item.ID, "destination", copy.Alias, "old", copy.ObjectKey, "new", newKey, "error", err)
			failures = append(failures, fmt.Sprintf("%s: renamed to %s, but the catalogue could not be updated: %v", copy.Alias, newKey, err))
		}
	}

	detail := fmt.Sprintf("%s → %s", item.FileName, newName)
	if len(failures) > 0 {
		s.audit(r, store.AuditArchiveRenamed, "archive", item.ID.String(), detail+" (incomplete: "+strings.Join(failures, "; ")+")")
		s.setFlash(w, "error", "%s was not fully renamed. Copies that were renamed are recorded; submit again to retry the rest. %s",
			item.FileName, strings.Join(append(failures, notes...), " · "))
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}

	if err := s.app.Store.RenameArtifact(ctx, item.ID, newName); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.audit(r, store.AuditArchiveRenamed, "archive", item.ID.String(), detail)
	if len(notes) > 0 {
		s.setFlash(w, "info", "Renamed %s to %s. %s", item.FileName, newName, strings.Join(notes, " · "))
	} else {
		s.setFlash(w, "ok", "Renamed %s to %s.", item.FileName, newName)
	}
	http.Redirect(w, r, "/backups", http.StatusSeeOther)
}

func allCopiesAt(item store.ArtifactWithCopies, name string) bool {
	for _, copy := range item.Copies {
		if copy.ObjectKey != renamedKey(copy.ObjectKey, name) {
			return false
		}
	}
	return true
}
