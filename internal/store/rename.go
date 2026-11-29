package store

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// RenameArtifact changes the file name the catalogue shows and downloads under.
// It is called only once every copy answers to the new name, so the name and
// the object keys never disagree for long.
func (s *Store) RenameArtifact(ctx context.Context, id uuid.UUID, fileName string) error {
	result, err := s.db.ExecContext(ctx,
		`UPDATE feather_artifacts SET file_name = ? WHERE id = ?`, fileName, id.String())
	if err != nil {
		return fmt.Errorf("renaming archive %s: %w", id, err)
	}
	if n, err := result.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

// MoveArtifactCopy records that one stored copy now lives at newKey. Each copy
// is updated as soon as its own rename lands, so a rename that fails half way
// leaves a catalogue that still points at every object where it really is.
func (s *Store) MoveArtifactCopy(ctx context.Context, copy ArtifactDestination, newKey, handle string) error {
	location := LocationURL(copy.Provider, copy.Endpoint, copy.Bucket, newKey)
	_, err := s.db.ExecContext(ctx, `
		UPDATE feather_artifact_destinations
		SET object_key = ?, location_url = ?, etag = COALESCE(NULLIF(?, ''), etag)
		WHERE id = ?`, newKey, location, handle, copy.ID.String())
	if err != nil {
		return fmt.Errorf("recording the new key of the %s copy: %w", copy.Alias, err)
	}
	return nil
}
