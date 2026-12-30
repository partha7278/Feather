# Installation and setup

[← Back to the README](../README.md)

## Install

```bash
make build              # -> bin/feather
sudo make install       # -> /usr/local/bin/feather
```

Or with Docker: `docker build -t feather .`

### Persistent storage with Docker

Everything Feather keeps — its database, master key and spool — lives under
`/var/lib/feather` in the container. Give that path a named volume, or every
new container starts empty:

```bash
docker run -d --name feather --restart unless-stopped \
  -p 127.0.0.1:8477:8477 \
  -v feather-data:/var/lib/feather feather
```

Or, as a `docker-compose.yml` of your own next to the source:

```yaml
services:
  feather:
    build: .
    restart: unless-stopped
    ports:
      - "127.0.0.1:8477:8477"
    volumes:
      - feather-data:/var/lib/feather

volumes:
  feather-data:
```

Both publish the panel on the host's loopback address only. Put a reverse proxy
with TLS in front of it to reach it from elsewhere.

The volume survives `docker compose down`, `docker rm` and image upgrades.
Only `docker compose down -v` or `docker volume rm` deletes it. Compose names
it after the project (`feather_feather-data` by default; hosting platforms such
as Coolify add their own prefix); `docker volume ls` shows the real name.

To use a host directory instead, it must be writable by the container user
(uid 10001):

```bash
sudo mkdir -p /srv/feather && sudo chown 10001:10001 /srv/feather
docker run -d --name feather -p 127.0.0.1:8477:8477 \
  -v /srv/feather:/var/lib/feather feather
```

## Start

```bash
feather serve
```

That is the whole setup. On first start Feather creates its database and master
key under `/var/lib/feather` (or `./data` if that is not writable), then prints
the control panel URL — `http://127.0.0.1:8477` by default.

Open it and the first-run journey asks for an **administrator email and
password**. Nothing else exists until that account does; nothing else is
reachable until you are signed in.

From there:

1. **MongoDB or PostgreSQL accounts** — add the database to archive from. Test
   the connection.
2. **Destinations** — add an S3 bucket, an Oracle bucket, a Google Drive folder,
   or several. Test each.
3. **Retention configs** — what to archive, where the copies go, when, and
   whether the originals are deleted afterwards.

Behind a reverse proxy, add `--secure-cookies` so session cookies are marked
`Secure`.

### Running as a service

```bash
sudo cp deploy/feather.service /etc/systemd/system/
sudo systemctl enable --now feather
journalctl -u feather -f
```

## Configuration that stays in the environment

Only process-level settings — see [`.env.example`](../.env.example). Account credentials are not
among them: those live in the database.

| Variable | Default | Meaning |
|---|---|---|
| `FEATHER_DATA_DIR` | `/var/lib/feather` | Database, master key and spool files |
| `FEATHER_HTTP_ADDR` | `127.0.0.1:8477` | Where the control panel listens |
| `FEATHER_MASTER_KEY` | — | Encryption key as 64 hex characters; generated into a file if unset |
| `FEATHER_BASE_URL` | — | The externally visible URL behind a proxy; also builds the Google Drive redirect URI |
| `FEATHER_MAX_CONCURRENT_JOBS` | `2` | How many jobs may archive at once |
| `FEATHER_DISCORD_WEBHOOK_URL` | — | Discord webhook for the daily storage alert; unset turns the alert off |
| `LOG_LEVEL`, `LOG_JSON` | `info`, `true` | Logging |

### The master key

Credentials are encrypted before they are written. The key comes from
`FEATHER_MASTER_KEY` if set, otherwise from `FEATHER_DATA_DIR/master.key`,
which Feather generates with mode 0600 on first start.

```bash
feather keygen          # prints a key suitable for FEATHER_MASTER_KEY
```

**Keep the key with your backups.** A copy of the database without it cannot be
read, which is the point — and also means a restore needs both.

**What is encrypted.** MongoDB and PostgreSQL connection strings and every cloud secret
(S3 secret keys and session tokens, Google service-account JSON, OAuth client
secrets and refresh tokens) are sealed with AES-256-GCM
under the master key, each with its own random nonce, before they reach the
database. Everything else — retention rules, the archive catalogue, the run
history — is stored in the clear. Administrator passwords are bcrypt hashes and
do not involve the key.

**What the logs say about it.** On every start Feather logs where the key came
from, so a swapped or regenerated key is visible before anything fails:

```
level=INFO msg="feather ready" database=/var/lib/feather/feather.db master_key=/var/lib/feather/master.key ...
```

`master_key` is `FEATHER_MASTER_KEY` when the key came from the environment, the
file path when it was read from disk, and `<path> (newly generated)` on the
first start — seeing that last one on a server that already had data means the
old key is gone. A key file readable by group or other stops startup with the
`chmod 600` to fix it, and `/readyz` returns 503 if the key in use cannot open
what is already sealed.

**Downloading the key.** **Settings → Storage → Download master key** saves it as
`feather-master.key` after asking for your password again. It serves whichever
key the running process uses — the environment value or the file. Every download
is written to the audit log as `settings.master_key_downloaded`, with who, from
which IP and the key's source, and logged at warning level as
`master key downloaded`; a wrong password is logged as `master key download
refused`. Store the file the way you store the backups, not next to them in the
same unencrypted bucket.
