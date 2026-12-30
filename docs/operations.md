# Operations

[← Back to the README](../README.md)

## Watching it

Three endpoints, none of which need a session:

| Endpoint | Answers |
|---|---|
| `/livez` | Is the process up? Touches nothing, so a busy database cannot get Feather restarted. |
| `/readyz` | Can it work? Checks the database answers and the master key opens what is sealed with it. 503 when not. |
| `/metrics` | Prometheus text format. |

`/healthz` still exists and means `/livez`.

The metric worth an alert is **`feather_config_last_success_age_seconds`**. A
config that has been failing every night looks identical to a healthy one
everywhere except the runs page, and only if somebody opens it:

```
- alert: FeatherRetentionStalled
  expr: feather_config_last_success_age_seconds > 172800
  for: 1h
  annotations:
    summary: "{{ $labels.config }} has not archived successfully in two days"
```

A config that has never succeeded is absent from that gauge rather than reported
as age zero, which would read as "just succeeded". Alongside it are
`feather_config_consecutive_failures`, `feather_config_parked` (the config no
longer parses and is not running at all), `feather_config_deletes_source`, and
the usual totals for documents archived, documents deleted and bytes stored.

**Notifications.** Set a webhook under Settings and Feather POSTs one JSON object
when a run fails. Credentials are stripped from the message on the way out, dry
runs never notify, and a webhook that is down or slow is logged and ignored —
the thing that reports outages must not be able to cause them. Tick *notify on
success* if you would rather have a heartbeat than silence.

**Storage alert.** Settings → *Storage space* shows how much is free on each disk
Feather writes to — the ones holding its database, its spool files and its own
database backups — and sets the limit, 80% by default. Set
`FEATHER_DISCORD_WEBHOOK_URL` in the environment and restart, and Feather posts to
that Discord channel when a disk reaches the limit. It looks every hour, and
again when the limit is saved, but sends at most one message a day, repeating
daily until space is freed; a message Discord did not accept is retried an hour
later. This measures the server's own disks, not the S3, Oracle or Google Drive
destinations.

## Backing Feather up

Feather's own state — the catalogue, the administrator logins, the sealed
credentials — is one SQLite file. Copying that file while Feather is running is
**not** a backup: it is written ahead of itself in WAL mode, so a plain `cp`
captures a torn state missing the most recent transactions.

```bash
feather backup /var/backups/feather-$(date -u +%Y%m%dT%H%M%SZ).db
```

That takes a consistent snapshot through a transaction, so Feather can keep
archiving while it runs. An existing file is never overwritten.

**The snapshot needs the master key to be read.** Keep a copy of the key
wherever you keep the backups; a restore needs both. Restoring is putting the
file back at `FEATHER_DATA_DIR/feather.db` with the key beside it and starting
feather.

Note the division of labour: a **backup** is the whole state and is what you
restore from, while an **export bundle** (below) is a portable copy of the
configuration and deliberately carries neither the catalogue nor the logins.

## Moving an installation

Every MongoDB account, every destination, every retention config and the
instance settings can be written out as one file and read into another Feather —
from **Settings → Export & import** in the panel, or from the command line.

```bash
feather export ./feather-bundle.json          # asks for a passphrase
feather import-bundle ./feather-bundle.json   # asks for the same one
```

The credentials are the reason this is not a plain dump. They are why feather
has a master key at all, and a bundle by definition leaves the machine holding
that key — so on the way out every sealed value is re-sealed under a passphrase
you type, with scrypt between the passphrase and the AES key. The master key
itself never travels. **Lose the passphrase and the bundle is unopenable**; keep
it wherever you keep the master key.

Add `--no-secrets` (the *export without credentials* tick in the panel) for the
other kind of export: accounts, destinations and retention rules with nothing
secret in them. That file needs no passphrase and is the one to keep in version
control or hand to somebody else. Importing it can add retention configs and
refresh accounts that are already there, but it cannot create an account it has
no credentials for — those are listed as skipped, to be added by hand.

An import only adds what is missing, so running it twice changes nothing the
second time. `--overwrite` (*replace entries that already exist* in the panel)
makes it replace instead — which is what a restore onto a rebuilt server wants,
and what a merge into a live instance usually does not.

Imported configs are live at once, deletion switches included. Read them before
the next scheduled run.

### Migrating from the file-based version

Earlier versions kept credentials in `.env` and one JSON file per job. To bring
those across:

```bash
feather import --from-env .env --from-configs ./configs
```

Each alias in `FEATHER_DESTINATIONS` is read from its `DEST_<ALIAS>_*`
variables. S3 and Oracle use `REGION`, `BUCKET`, `ENDPOINT`, `ACCESS_KEY_ID`
and `SECRET_ACCESS_KEY`. Google Drive (`DEST_<ALIAS>_PROVIDER=gdrive`) uses
`DRIVE_FOLDER_ID` and optionally `DRIVE_ID`, plus either a service account
(`SERVICE_ACCOUNT_FILE`, a path relative to the env file, or the key inline as
`SERVICE_ACCOUNT_JSON`, with `DRIVE_SUBJECT` to impersonate) or an OAuth client
(`OAUTH_CLIENT_ID`, `OAUTH_CLIENT_SECRET` and, if it is already authorised,
`OAUTH_REFRESH_TOKEN`; without one, press Connect on the destination after
importing).

```bash
FEATHER_DESTINATIONS=s3-primary,drive-backup
DEST_S3_PRIMARY_REGION=ap-south-1
DEST_S3_PRIMARY_BUCKET=unifers-archive
DEST_DRIVE_BACKUP_PROVIDER=gdrive
DEST_DRIVE_BACKUP_DRIVE_FOLDER_ID=1AbCdEf...
DEST_DRIVE_BACKUP_SERVICE_ACCOUNT_FILE=drive-key.json
```

Accounts and configs already in the database are left alone, so it is safe to
repeat. Afterwards those files are no longer read, and the credentials in them
can be removed.
