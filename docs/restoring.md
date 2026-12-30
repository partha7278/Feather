# Finding, restoring and importing archives

[← Back to the README](../README.md)

## Where the data went

**Backups** in the panel lists every archive file: its name, when it was
written, the date range of the documents inside it, how many there are, its
compressed and raw size, whether the source documents were deleted, and the
full location of every copy. Filter by config, search by file name or object
key, or narrow to archives whose source data was deleted.

The same thing is a SQL query away, since it is one SQLite file:

```sql
-- every copy of everything archived from one collection in January
select a.min_ts, a.max_ts, a.doc_count, a.file_name,
       d.destination_alias, d.location_url, d.status
from feather_artifacts a
join feather_artifact_destinations d on d.artifact_id = a.id
where a.collection_name = 'orders'
  and a.min_ts >= '2026-01-01' and a.max_ts < '2026-02-01'
order by a.min_ts, d.destination_alias;
```

The tables: `feather_runs` (one row per execution), `feather_artifacts` (one per
file), `feather_artifact_destinations` (one per copy), alongside `mongo_sources`,
`destinations`, `job_configs` and `admin_users`.

## Restoring

```bash
feather restore <run id> --dry-run     # read every archive, check it, write nothing
feather restore <run id>               # put the documents back where they came from
feather restore <run id> --into shop.orders_recovered
```

PostgreSQL archives go back into the table they came from, through the account
their config reads, or into another with `--into schema.table` — which must
already exist with compatible columns, for example one made with
`CREATE TABLE sales.orders_recovered (LIKE sales.orders INCLUDING ALL)`. Rows
whose key is already present are counted and left alone. Generated columns are
recomputed rather than written, and an identity key goes back as it was
(`OVERRIDING SYSTEM VALUE`). The control panel's **Imports** write into MongoDB
only; a PostgreSQL archive is restored from the command line.

A restore reads each archive back, hashes it as it goes, and refuses to write
anything if the digest does not match what the catalogue recorded — so a copy
that has rotted, been overwritten, or been expired by a lifecycle rule fails
loudly instead of returning wrong data. Documents that are already present are
counted, not treated as errors, so restoring twice converges rather than failing
halfway.

Take the same target one step further with `--into` when you want the documents
somewhere they cannot collide with live data before you look at them.

### Checking archives without restoring

```bash
feather verify <run id>          # or an archive id, or a config name
```

`verify` re-reads every stored copy of every archive it names and confirms each
one still hashes to what the catalogue says. Verification happens once at write
time; nothing after that ever looked at the object again, so bit-rot, an
accidental bucket delete and a lifecycle rule expiring an archive were all
invisible until somebody needed the data. Run it on a schedule against the
configs that delete, and it finds those while another copy still exists to
repair from.

It exits non-zero when an archive has no readable copy left — which is the
condition worth alerting on, rather than any single copy failing.

### By hand

Archives are gzipped NDJSON in canonical Extended JSON, which `mongoimport`
reads directly. ObjectId, Date, Decimal128 and int32-vs-int64 all survive the
round trip.

```bash
aws s3 cp s3://unifers-archive/archive/shop/orders/2026-05/orders-archive-20260514T023000Z-00001.ndjson.gz .
gunzip -c orders-archive-20260514T023000Z-00001.ndjson.gz \
  | mongoimport --db shop --collection orders --type=json
```

For zstd archives, use `zstd -dc` in place of `gunzip -c`.

A PostgreSQL archive is one `row_to_json` object per line. `psql` can load it
through a staging table — the `csv` options stop `COPY` from treating
backslashes and quotes in the JSON as its own escapes:

```bash
gunzip -c orders-pg-….ndjson.gz | psql "$DSN" -c "
  CREATE TEMP TABLE feather_load (row json);
  COPY feather_load FROM STDIN WITH (FORMAT csv, QUOTE e'\x01', DELIMITER e'\x02');
  INSERT INTO sales.orders OVERRIDING SYSTEM VALUE
    SELECT (json_populate_record(NULL::sales.orders, row)).* FROM feather_load
    ON CONFLICT DO NOTHING;"
```

Leave generated columns out of that insert by naming the columns, or use
`feather restore`, which does.

A copy in Google Drive is a file like any other: open the folder in a browser
and download it, or fetch it by the Drive file ID the catalogue recorded against
that copy. What comes down is byte-for-byte what went up, so the same two
commands finish the restore.

## Importing archives

The control panel can do what `feather restore` does without a shell. Open
**Imports** in the sidebar, or start from the file you want:

- **Backups → Import into MongoDB** on any archive's row imports that one file.
- **Backups → tick several archives → Import selected** imports them together,
  into another database or another MongoDB account. Leave the collection empty
  and each archive goes to a collection with its original name; name one to put
  everything into it. The database is left for you to type, and archives from
  different databases that share a collection name are refused unless you name
  the collection to merge them into. A selection covers one page of the list.
  PostgreSQL archives cannot be ticked, since imports write into MongoDB.
- **Import this run** on a finished run's page imports every archive it wrote,
  oldest batch first.
- **Imports → New import** uploads a file from your computer instead: NDJSON in
  canonical or relaxed Extended JSON (what `mongoexport` writes), as `.ndjson`,
  `.jsonl` or `.json`, plain or compressed as `.gz` or `.zst`, up to 256 MiB.

The defaults are the safe choice. For a catalogued archive the form fills in the
MongoDB account its config reads through, the database it came from, and a new
collection, `<collection>_restored_<YYYYMMDD>`, so accepting them never writes
into live data. The account needs write access (`readWrite`) to the database
you choose.

Every import is one of two modes:

- **Add missing documents only** (the default). A document whose `_id` is
  already there is left alone and counted as already present, so running the
  same import twice changes nothing the second time.
- **Replace documents with the same _id.** The archived version overwrites what
  is there now. Feather asks for your password again before a real replace, and
  records it in the audit log as destructive.

Nothing is ever dropped or deleted. **Dry run** reads every file, checks each
archive's SHA-256 and document count against the catalogue, and writes nothing.
A finished dry run of a catalogued archive offers **Import for real** with the
same settings. If the target collection is one an enabled config archives and
deletes from, the form says so and asks you to confirm: documents that still
match the config's filter are deleted again on its next run.

One import runs at a time. Its page shows progress while it runs and the final
counts (read, inserted, already present, replaced) when it finishes, and the
start and the outcome both go to the audit log. There is no cancel button: an
import interrupted by a restart is marked failed, and running it again in
"add missing" mode picks up where it stopped without duplicating anything.
