<div align="center">

<img src="internal/web/static/logo.svg" alt="Feather logo" width="104" height="104">

# Feather

**Database retention and archival for MongoDB and PostgreSQL**

Archive old data to cold storage, verify every copy, and only then delete it from the source.

[![ci](https://github.com/partha7278/feather/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/partha7278/feather/actions/workflows/ci.yml)
[![coverage](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Fpartha7278%2Ffeather%2Fbadges%2Fcoverage.json)](https://github.com/partha7278/feather/actions/workflows/ci.yml?query=branch%3Amain)
[![Go Report Card](https://goreportcard.com/badge/github.com/partha7278/feather)](https://goreportcard.com/report/github.com/partha7278/feather)
[![License](https://img.shields.io/github/license/partha7278/feather)](LICENSE)

[Quick start](#quick-start) ·
[How it works](#how-it-works) ·
[Documentation](#documentation) ·
[Command line](#command-line) ·
[Development](#development)

</div>

---

Feather is a self-hosted retention service with a web control panel, shipped as
a single Go binary. On a schedule, it selects old documents or rows by a
condition you define, writes them compressed to one or more storage
destinations, and reads every copy back to check it. If the config says so, it
then deletes the originals. Every archive is catalogued, so "where did the
January orders go?" is a page you can open.

| Sources | Destinations | Archive format |
|---|---|---|
| MongoDB, PostgreSQL 12+ | Amazon S3, Oracle Cloud Object Storage, Google Drive | NDJSON, compressed with gzip or zstd |

## Features

- **Verified before deleted.** Nothing leaves the source until every
  destination holds a copy whose size and checksum have been confirmed.
- **Deletion is a per-config switch.** Off, Feather is a backup tool. On, it is
  a retention tool.
- **Web control panel.** Manage accounts, destinations and retention rules,
  watch runs, and browse every archive. Changes apply without a restart.
- **Multiple accounts and copies.** Connect any number of databases and storage
  accounts; each destination on a config receives a full copy.
- **Restore built in.** Put archives back where they came from or into another
  collection or table, with a dry run first.
- **Your file names.** Archive names come from a template you write, and stored
  archives can be renamed later on every destination at once.
- **Encrypted credentials.** Connection strings and cloud secrets are sealed
  with AES-256-GCM under a master key held outside the database.
- **One file of state.** Accounts, configs and the archive catalogue live in a
  single SQLite database that can be snapshotted while Feather runs.
- **Portable configuration.** Export the whole setup as one
  passphrase-protected file and import it into another Feather.
- **Monitoring.** Health endpoints, Prometheus metrics, failure webhooks and
  Discord alerts for low disk space.

## How it works

```mermaid
flowchart LR
    A[(MongoDB or<br/>PostgreSQL)] -->|select by filter| B[Compress<br/>to spool file]
    B -->|upload in parallel| C[S3 · Oracle Cloud ·<br/>Google Drive]
    C --> D{Every copy<br/>verified?}
    D -->|yes, deletion on| E[Delete batch<br/>from source]
    D -->|yes, deletion off| F[Keep source]
    D -->|no| G[Stop the run,<br/>delete nothing]
```

A failed upload or check stops the run without deleting that batch, and the next
run picks up the same records. [How a run works](docs/how-it-works.md) covers
each step in detail.

## Quick start

### With Docker

```bash
git clone https://github.com/partha7278/feather.git
cd feather
docker build -t feather .
docker run -d --name feather --restart unless-stopped \
  -p 127.0.0.1:8477:8477 \
  -v feather-data:/var/lib/feather feather
```

### From source

Requires the Go version named in [`go.mod`](go.mod).

```bash
make build            # -> bin/feather
sudo make install     # -> /usr/local/bin/feather
feather serve
```

### First run

Open <http://127.0.0.1:8477> and create the administrator account. Then:

1. **Add a database account** for MongoDB or PostgreSQL, and test the connection.
2. **Add a destination**, or several, and test each one.
3. **Create a retention config**: what to archive, where the copies go, when it
   runs, and whether the originals are deleted afterwards.

> [!IMPORTANT]
> Feather generates a master key at `master.key` in its data directory on first
> start. Keep a copy of it somewhere safe: without the key, the stored
> credentials cannot be read.

> [!TIP]
> Before the first real run of a config that deletes, run `feather validate`
> and then `feather run <config> --dry-run`. A dry run reports what would be
> uploaded and deleted, and changes nothing.

## Documentation

| Guide | What it covers |
|---|---|
| [Installation and setup](docs/installation.md) | Docker volumes, systemd, environment variables, the master key |
| [Retention configs](docs/retention-configs.md) | Filters and time tokens, PostgreSQL requirements, file names, deletion, schedules, limits |
| [Google Drive](docs/google-drive.md) | OAuth clients, service accounts, shared drives |
| [How a run works](docs/how-it-works.md) | The order of operations, failure behaviour, provider notes |
| [Restoring and importing](docs/restoring.md) | Finding archives, restoring, verifying stored copies, importing from the panel |
| [Operations](docs/operations.md) | Health checks, metrics, alerts, backing Feather up, moving an installation |

## Command line

The panel is the normal way to work, but everything important has a command:

| Command | Purpose |
|---|---|
| `feather serve` | Run the control panel and the scheduler |
| `feather daemon` | Run the scheduler only, with no web UI |
| `feather run <config> [--dry-run]` | Run one retention config now |
| `feather validate` | Check accounts, configs and connectivity, and print matched counts |
| `feather verify <run\|archive\|config>` | Re-read stored archives and confirm they are intact |
| `feather restore <run\|archive\|config> [--into db.coll] [--dry-run]` | Put archived documents or rows back |
| `feather backup <file>` | Write a consistent snapshot of Feather's own database |
| `feather list` | Show configs, schedules and last run status |
| `feather export <file>` | Write every account, config and setting to one file |
| `feather import-bundle <file>` | Read an exported file back in |
| `feather import` | Migrate an older `.env` and `configs/*.json` installation |
| `feather create-admin <email>` | Add an administrator |
| `feather reset-password <email>` | Set a new password when you are locked out |
| `feather keygen` | Print a master key for `FEATHER_MASTER_KEY` |
| `feather migrate` | Apply the database schema and exit |
| `feather version` | Print the version, commit and build date |

Run `feather help` for the full list of flags.

## Development

```bash
make build            # compile to bin/feather
make test             # unit tests with the race detector
make check            # everything to run before pushing: format, vet, lint, tests, vulnerabilities
```

A local rig provides MongoDB, PostgreSQL (on port 5433) and MinIO, which stands
in for the object stores:

```bash
make rig-up
make rig-seed         # 200k orders over 6 months
make rig-serve        # imports the rig's accounts, then opens the panel
make test-integration # end-to-end suite against the rig
make rig-down
```

Or drive the rig from the command line:

```bash
./bin/feather validate --env testdata/.env.rig
./bin/feather run test-archive --env testdata/.env.rig --dry-run
./bin/feather run test-archive --env testdata/.env.rig
```

MinIO exercises the same non-AWS code path Oracle needs: custom endpoint,
path-style addressing and relaxed request checksums.

## License

Copyright 2026 Unifers. Licensed under the [Apache License 2.0](LICENSE).
Third-party attributions are in [NOTICE](NOTICE).
