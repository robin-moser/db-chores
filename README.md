# db-chores

A database backup sidecar. It currently supports SQLite and replaces a single
backup file after each successful run. A failure before replacement leaves the
previous backup in place.

## SQLite sidecar

Use the `backup` service in [compose.yaml](compose.yaml) as a reference for your
own Compose project. The sample `sqlite` service only seeds a database file. Use
your application's data mount in its place and drop the demo's `depends_on`.
The image is `ghcr.io/robin-moser/db-chores:latest` for Linux AMD64 and ARM64.

Mount your application's SQLite directory read-only, including its WAL and SHM
files if it uses WAL mode. Mount a separate writable directory for backups. The
destination filesystem must support file locking and atomic rename.

The image defaults to UID and GID `65532:65532`. To match your mount permissions,
set `user: "1000:1000"` on the Compose service or pass `--user 1000:1000` to
`docker run`, replacing the numbers with your UID and GID. Make sure those IDs
can read the source and write to the backup directory.

| Variable | Value |
| --- | --- |
| `DB_CHORES_ENGINE` | `sqlite` |
| `DB_CHORES_SQLITE_PATH` | Path to the live database, e.g. `/source/app.db` |
| `DB_CHORES_OUTPUT` | Backup file path, e.g. `/backups/app.db` |
| `DB_CHORES_CRON` | Five-field cron expression, e.g. `0 3 * * *` for 03:00 daily |
| `DB_CHORES_TZ` | IANA time zone, e.g. `Europe/Berlin`. Defaults to UTC. |

The service waits for the next match at startup. It skips missed runs and runs
that overlap another backup. Failures are logged and the service keeps running.
`SIGTERM` cancels an active backup. During daylight saving changes, missing times
are skipped and repeated times can run twice.

Set the container command to `run-once` to take one backup and exit. This mode
ignores the schedule settings. For a local binary, build with Go 1.27 or newer
using `go build -o db-chores ./cmd/db-chores` and keep `sqlite3` on `PATH`.

## Restore

Copy the backup to a fresh path and check it with `sqlite3`:

```sh
sqlite3 -readonly restored.db 'PRAGMA quick_check;'
```

If it prints `ok`, confirm the expected data before switching the application
to the restored file.

## Tests

Run the local tests:

```sh
go test ./...
```

On Linux, Compose also tests live WAL on a read-only mount, publication on a
bind mount, and running out of disk space:

```sh
docker compose -f examples/sqlite/compose.yaml run --build --rm restore-test
docker compose -f examples/sqlite/compose.yaml down --volumes
```

The tests generate synthetic databases in temporary directories.
