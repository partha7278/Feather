-- Indexes for the pages an operator opens most.
--
-- The catalogue only ever grows, and without these the overview and the archive
-- listing read every row of it on every request: the listing sorted the whole
-- table to show fifty files, and the overview's totals visited every row to add
-- up three integers. Feather uses one SQLite connection, so a slow page also
-- holds up a run that is waiting to record its progress.
--
-- Both are covering: the trailing columns are not searched on, they are there
-- so the totals can be read from the index without touching the table.

-- The archive listing's order, plus what Totals sums.
CREATE INDEX IF NOT EXISTS feather_artifacts_created_idx
    ON feather_artifacts (created_at DESC, batch_seq DESC, doc_count, deleted_count, bytes_compressed);

-- StorageByDestination groups by the first three and aggregates the rest.
CREATE INDEX IF NOT EXISTS feather_artifact_destinations_usage_idx
    ON feather_artifact_destinations (destination_alias, provider, bucket, status, size_bytes, uploaded_at);
