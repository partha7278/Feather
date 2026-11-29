package dest

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"google.golang.org/api/drive/v3"

	"github.com/unifers/feather/internal/retry"
)

// Renamer is a destination that can give a stored object a new name in the
// folder it already lives in. It is a separate interface rather than part of
// Destination so a provider that cannot rename simply does not offer it.
type Renamer interface {
	// Rename moves obj to newKey and returns the handle the object answers to
	// afterwards. The old object must not be removed until the new one is
	// confirmed: a rename that loses the only copy of an archive is far worse
	// than one that leaves a spare behind.
	Rename(ctx context.Context, obj StoredObject, newKey string) (handle string, err error)
}

// LeftoverError reports a rename that succeeded — the object is readable under
// its new key — but whose old object could not be removed. The catalogue
// should follow the new key; the old one is only a spare to clean up by hand.
type LeftoverError struct {
	OldKey string
	Err    error
}

func (e *LeftoverError) Error() string {
	return fmt.Sprintf("renamed, but the old object %s could not be removed: %v", e.OldKey, e.Err)
}

func (e *LeftoverError) Unwrap() error { return e.Err }

// s3MaxCopyBytes is the largest object a single CopyObject call accepts.
const s3MaxCopyBytes = 5 << 30

// sameFolder refuses a rename that would move an object to another folder.
// Renaming is for the file name; the folder layout belongs to the config's
// key template and the destination's prefix.
func sameFolder(oldKey, newKey string) error {
	if err := checkKey(newKey); err != nil {
		return retry.Permanent(err)
	}
	if path.Dir(oldKey) != path.Dir(newKey) {
		return retry.Permanent(fmt.Errorf("renaming %s to %s would move it to another folder", oldKey, newKey))
	}
	return nil
}

// Rename copies the object to its new key on the server, re-reads the copy
// end to end, and only then deletes the original. S3 has no rename; this is the
// only way that never leaves the archive without a verified copy.
func (d *S3Destination) Rename(ctx context.Context, obj StoredObject, newKey string) (string, error) {
	if newKey == obj.Key {
		return obj.Handle, nil
	}
	if err := sameFolder(obj.Key, newKey); err != nil {
		return "", fmt.Errorf("renaming on %s: %w", d.info.Alias, err)
	}

	head, err := d.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(d.info.Bucket),
		Key:    aws.String(obj.Key),
	})
	if err != nil {
		return "", fmt.Errorf("renaming on %s (%s/%s): %w", d.info.Alias, d.info.Bucket, obj.Key, friendly(err))
	}
	class := string(head.StorageClass)
	if isArchivalClass(class) {
		return "", retry.Permanent(fmt.Errorf("renaming on %s (%s/%s): the object is in storage class %s, which cannot be copied without a restore",
			d.info.Alias, d.info.Bucket, obj.Key, class))
	}
	if aws.ToInt64(head.ContentLength) > s3MaxCopyBytes {
		return "", retry.Permanent(fmt.Errorf("renaming on %s (%s/%s): objects over 5 GiB cannot be renamed in one copy",
			d.info.Alias, d.info.Bucket, obj.Key))
	}

	// Never overwrite: the new name might belong to another archive.
	if _, err := d.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(d.info.Bucket),
		Key:    aws.String(newKey),
	}); err == nil {
		return "", retry.Permanent(fmt.Errorf("renaming on %s: %s/%s already exists", d.info.Alias, d.info.Bucket, newKey))
	} else if !isS3NotFound(err) {
		return "", fmt.Errorf("renaming on %s (%s/%s): %w", d.info.Alias, d.info.Bucket, newKey, friendly(err))
	}

	input := &s3.CopyObjectInput{
		Bucket:            aws.String(d.info.Bucket),
		Key:               aws.String(newKey),
		CopySource:        aws.String(copySource(d.info.Bucket, obj.Key)),
		MetadataDirective: types.MetadataDirectiveCopy,
	}
	// A copy lands in STANDARD unless told otherwise, which would quietly
	// change what the archive costs to keep. HEAD omits the class for STANDARD.
	if class != "" {
		input.StorageClass = types.StorageClass(class)
	}
	out, err := d.client.CopyObject(ctx, input)
	if err != nil {
		return "", fmt.Errorf("renaming on %s (%s/%s → %s): %w", d.info.Alias, d.info.Bucket, obj.Key, newKey, friendly(err))
	}

	copied := obj
	copied.Key = newKey
	if err := d.Verify(ctx, copied); err != nil {
		// The original is untouched; take the bad copy away so a retry is clean.
		_, _ = d.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(d.info.Bucket), Key: aws.String(newKey)})
		return "", fmt.Errorf("renaming on %s: the copy did not verify, the original was kept: %w", d.info.Alias, err)
	}

	handle := obj.Handle
	if out.CopyObjectResult != nil && out.CopyObjectResult.ETag != nil {
		handle = aws.ToString(out.CopyObjectResult.ETag)
	}

	if _, err := d.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(d.info.Bucket),
		Key:    aws.String(obj.Key),
	}); err != nil {
		return handle, &LeftoverError{OldKey: d.info.Bucket + "/" + obj.Key, Err: friendly(err)}
	}
	return handle, nil
}

// copySource is the x-amz-copy-source value: bucket and key, URL-encoded a
// segment at a time so the separators survive.
func copySource(bucket, key string) string {
	segments := strings.Split(bucket+"/"+key, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}

func isS3NotFound(err error) bool {
	var notFound *types.NotFound
	if errors.As(err, &notFound) {
		return true
	}
	var noKey *types.NoSuchKey
	if errors.As(err, &noKey) {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NotFound", "NoSuchKey", "404":
			return true
		}
	}
	return false
}

// Rename changes the file's name in place. Drive files are addressed by ID,
// so nothing is copied and the bytes do not move; the handle stays the same.
func (d *GDriveDestination) Rename(ctx context.Context, obj StoredObject, newKey string) (string, error) {
	if newKey == obj.Key {
		return obj.Handle, nil
	}
	if err := sameFolder(obj.Key, newKey); err != nil {
		return "", fmt.Errorf("renaming on %s: %w", d.info.Alias, err)
	}
	newName := path.Base(newKey)

	id, err := d.locate(ctx, obj.Key, obj.Handle)
	if err != nil {
		return "", fmt.Errorf("renaming on %s (%s): %w", d.info.Alias, obj.Key, driveError(err))
	}
	file, err := d.svc.Files.Get(id).
		Fields("id,parents,trashed").
		SupportsAllDrives(true).
		Context(ctx).Do()
	if err != nil {
		return "", fmt.Errorf("renaming on %s (%s): %w", d.info.Alias, obj.Key, driveError(err))
	}
	if file.Trashed {
		return "", retry.Permanent(fmt.Errorf("renaming on %s (%s): the stored file is in the trash", d.info.Alias, obj.Key))
	}

	// Drive allows two files with one name in a folder; feather does not,
	// since a later name lookup would pick one of them at random.
	for _, parent := range file.Parents {
		existing, err := d.findChild(ctx, parent, newName)
		if err != nil {
			return "", fmt.Errorf("renaming on %s: %w", d.info.Alias, driveError(err))
		}
		if existing != "" && existing != id {
			return "", retry.Permanent(fmt.Errorf("renaming on %s: a file named %q is already in that folder", d.info.Alias, newName))
		}
	}

	if _, err := d.svc.Files.Update(id, &drive.File{Name: newName}).
		Fields("id").
		SupportsAllDrives(true).
		Context(ctx).Do(); err != nil {
		return "", fmt.Errorf("renaming on %s (%s): %w", d.info.Alias, obj.Key, driveError(err))
	}
	return id, nil
}
