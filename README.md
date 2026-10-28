# db-chores

A database backup sidecar.

Run the SQLite snapshot and restore tests with Go 1.27+ and `sqlite3` on `PATH`:

```sh
go test ./...
```

To exercise live WAL on a read-only directory mount in Linux:

```sh
docker compose -f examples/sqlite/compose.yaml run --build --rm restore-test
docker compose -f examples/sqlite/compose.yaml down --volumes
```

The tests generate synthetic databases in temporary directories.
