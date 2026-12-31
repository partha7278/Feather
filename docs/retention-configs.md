# Retention configs

[← Back to the README](../README.md)

Everything is edited in the control panel; this is what a config holds.

**Source** — the MongoDB account, the database and collection, and the filter.
The filter is ordinary MongoDB Extended JSON, so `$lt`, `$in`, `$and`, `$oid`
and `$date` all work as written. The one addition is relative-time tokens:

| Token | Becomes |
|---|---|
| `{{now}}` | the current instant |
| `{{now-90d}}` | 90 days ago |
| `{{now-6h}}` | 6 hours ago |
| `{{now+1d}}` | tomorrow |
| `{{nowMonth-1}}-01` | the 1st of last month; any day can follow the token |
| `{{nowMonth}}-31` | the last day of this month |
| `{{nowMonth-1}}-end` | the last day of last month, whatever its length |
| `{{nowMonth-1}}-end-1d` | the day before the last day of last month |
| `{{nowMonth-1d}}` | yesterday's date |

They resolve on every run, which is what makes "older than 90 days" keep
meaning that. A token that is not recognised is an error, not a literal.

On 30 December 2026 the last three are `2026-11-01`, `2026-12-31` and
`2026-12-29`. The current month is read in the schedule's timezone, and a day the
month does not have becomes its last day. In a `$date`, or bare in a SQL filter,
the date means 00:00 UTC, so `<= {{nowMonth}}-31` leaves out most of the last
day; to cover a whole month use `< {{nowMonth+1}}-01`.

**A PostgreSQL source** — the account, the schema (default `public`) and the
table, and a filter written as the condition of a `WHERE` clause:

```sql
created_at < {{now-90d}} AND status IN ('closed', 'void')
```

A bare token becomes a typed literal, `TIMESTAMPTZ '2026-02-13T02:30:00.000Z'`;
inside quotes, `'{{now-90d}}'`, it becomes just the timestamp text. Subqueries
and functions work — it is real SQL, checked by PostgreSQL.

The same condition guards every delete (`... WHERE id = ANY($1) AND (<filter>)`),
so Feather refuses anything that could reach outside its parentheses: a `;`,
`--` or `/* */` comments, `$` parameters or dollar quoting, `E'...'` strings,
and unbalanced parentheses or quotes. It is checked when the config is saved
and again immediately before each run touches the table.

What a table needs, and why:

- **A single-column primary key.** Rows are read in key order, a page at a time
  (`WHERE key > last ORDER BY key LIMIT n`), not through a cursor held open for
  the whole run — a transaction that lasts as long as an archive pins
  PostgreSQL's xmin horizon, and autovacuum stops cleaning every table on the
  server until it ends. The key is also what a run is fenced at and what rows
  are deleted by. Tables with a composite key, or none, are refused with that
  reason.
- **PostgreSQL 12 or newer**, and an account with `SELECT` on the table —
  plus `DELETE` if the config deletes.

Each row is archived as `row_to_json`, PostgreSQL's own rendering of it, which
`json_populate_record` reads back to the same values: timestamps keep their
microseconds, numerics keep every digit, and arrays, `bytea`, `uuid`, `jsonb`
and composite values survive the round trip. The one thing not kept byte for
byte is insignificant whitespace inside a `json` (not `jsonb`) column, whose
newlines become spaces so each row stays on one line. A projection is not
offered: a partial row cannot be restored. The timestamp column is any column
that casts to `timestamptz`, read as UTC.

**Destinations** — one or more, of any kind. Each receives a complete copy, and
no document is deleted until every copy is verified. Mixing providers is the
point: an S3 bucket and a Google Drive folder on the same config are two copies
that fail for different reasons.

**File names** — the template that names each archive file. Slashes become
folders in the bucket, and real folders in Google Drive:

```
archive/{db}/{collection}/{yyyy}-{MM}/{config}-{runId}-{seq}{ext}
```

| Variable | Becomes |
|---|---|
| `{config}` | the config's name |
| `{db}`, `{collection}` | source database and collection |
| `{runId}` | unique ID of the run |
| `{seq}` | batch number within the run, zero-padded to 5 |
| `{yyyy}`, `{MM}`, `{dd}`, `{HH}`, `{mm}` | run start, UTC |
| `{ts}` | full timestamp, e.g. `20260514T023000Z` |
| `{ext}` | extension implied by the codec, e.g. `.ndjson.gz` |

A template **must contain `{runId}`**, and an unknown variable is rejected when
you save rather than written into an object key literally.

`{runId}` is required rather than merely recommended, and `{seq}` is not a
substitute for it. `{seq}` distinguishes the batches within one run, but it
repeats from `00001` on the next run — so a template built from `{seq}` alone
renders the same keys every time, and the second run writes over the first
run's objects. When deletion is on, those documents are already gone from
MongoDB, and the archive that held the only copy of them has just been
replaced. Including `{runId}` makes every run's keys unique, which is also why
a retry after a failure leaves the previous attempt's objects intact.

**After archiving** — the deletion switch. Off, documents are copied and left
alone. On, once every destination has the file and each copy has been read back
and checked, the batch is deleted from MongoDB. It is togglable on its own from
the config list, without editing anything else.

Records are deleted in chunks of `deleteBatchSize` (default 5000), with
`parallelDeletes` chunks running at once (default 4, at most 8). More can finish
sooner when the server is waiting on its disk, at the cost of more load on the
primary and possibly replication lag; set it to 1 to be gentlest. A PostgreSQL
table with a foreign key to itself is always deleted one chunk at a time.

**Schedule** — either an interval or a cron expression:

```
every 2d at 02:30  (Asia/Kolkata)
cron 30 2 * * *    (Asia/Kolkata)
```

Prefer the interval. Cron cannot express "every 2 days": `*/2` is
day-of-month based and produces a one-day gap at each month boundary. An
interval is anchored on the last completed run, so restarts do not reset the
cycle, and a window missed while the host was down is caught up once rather
than skipped. `at` pins the time of day and requires an interval of 24h or more.

**Limits** — `maxDocsPerRun` caps a whole run, which is worth setting the first
time you point this at a large collection; `maxRuntime` bounds a run;
disabling a config parks it without deleting it.
