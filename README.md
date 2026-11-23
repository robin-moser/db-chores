# db-chores

A database backup sidecar.

## SQLite

Build with Go 1.27+ and keep `sqlite3` on `PATH`:

```sh
go build -o db-chores ./cmd/db-chores
export DB_CHORES_ENGINE=sqlite
export DB_CHORES_SQLITE_PATH=/source/app.db
export DB_CHORES_OUTPUT=/backups/app.db
./db-chores run-once
```

Mount the live source directory read-only and the existing output directory
read-write. The output filesystem must support atomic rename and file locking.
Mount the directory, not the output file. Keep the private `.db-chores` directory
in the output directory for locks and staging.

To restore, copy the backup to a fresh path and open it with `sqlite3`.

## Schedule backups

Set the same target variables as above and start `db-chores` without arguments:

```sh
DB_CHORES_CRON='0 3 * * *' DB_CHORES_TZ=Europe/Berlin ./db-chores
```

`DB_CHORES_CRON` requires five fields: minute, hour, day of month, month, and day
of week. `DB_CHORES_TZ` is an IANA time zone and defaults to UTC. During daylight
saving changes, missing local times are skipped and repeated times can run twice.

The service waits for the next match at startup. It skips missed runs and runs
that overlap another backup. Failures are logged and the service keeps running.
`SIGTERM` cancels an active backup. `run-once` ignores both schedule settings.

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
