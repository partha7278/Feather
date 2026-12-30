# How a run works

[← Back to the README](../README.md)

## What a run does, in order

1. Take the config's lease. A second daemon, or a manual run during a scheduled
   one, skips instead of double-archiving.
2. Resolve the filter's time tokens and open a run row in the catalogue.
3. Stream matching documents in `_id` order, writing canonical Extended JSON
   lines through a compressor into a local spool file, until a batch limit is hit.
4. Upload that file to every destination in parallel.
5. Re-read each stored object and check its size and checksum.
6. If the config deletes: remove the batch's documents from MongoDB — chunked,
   and re-applying the original filter alongside the id list.
7. Discard the spool file and move to the next batch.

Step 6 happens only if step 5 succeeded everywhere. If any destination fails,
the run stops, it is recorded as failed or partial, and **no documents are
deleted** — the next run picks up the same documents, since they are still there
and still match.

The filter is re-applied at delete time on purpose. If a document was modified
between being read and being deleted so that it no longer matches the retention
condition, it stays. The archive then holds a copy of a row that still exists,
which is harmless; deleting a row that no longer qualified would not be.

## Notes

- Oracle Cloud is reached through its S3-compatible endpoint. The credentials
  are an OCI **Customer Secret Key** (Identity → Users → your user → Customer
  Secret Keys), not an API signing key. Choosing the Oracle provider also
  relaxes the request checksums recent AWS SDKs send by default, which Oracle's
  endpoint rejects, and forces path-style addressing.
- Object keys carry the run ID, so a retry writes new objects rather than
  overwriting a previous attempt. A failed run can leave objects behind in the
  destinations that did succeed; they are recorded in the catalogue against a
  failed run and are safe to delete.
- Multipart ETags are not object MD5s, so verification uses the size plus the
  SHA-256 stored in the object's metadata. Google Drive has no ETag worth
  keeping either: the catalogue's `etag` column holds the Drive file ID instead,
  which is what you need to find a copy again, and `location_url` reads
  `gdrive://<folder>/<path>`.
- Google Drive is asked for full Drive access rather than the narrower
  `drive.file` scope, because that scope cannot see a folder Feather did not
  create — including the one you point it at.
- An empty filter combined with deletion is rejected — that combination would
  archive and then empty the whole collection.
- Runs that a crashed process left open are closed at the next start, stale
  leases are cleared, and orphaned spool files are removed.
- The control panel binds to localhost by default. Put it behind a reverse
  proxy with TLS before exposing it, and pass `--secure-cookies` when you do.
