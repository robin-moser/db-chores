package sqlite

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	schema = `
		CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
		CREATE INDEX items_name ON items (name);
		INSERT INTO items VALUES (1, 'first'), (2, 'second');
	`

	initialRows = "1|first\n2|second"
)

func TestSnapshot(t *testing.T) {
	t.Run("rollback journal", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "a directory's files")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		source := filepath.Join(dir, "source's #1? 100%.db")
		query(t, source, schema)
		assertRows(t, takeSnapshot(t, source, dir), initialRows)
	})

	t.Run("wal", func(t *testing.T) {
		source := filepath.Join(t.TempDir(), "source.db")
		query(t, source, schema)
		write := openWriter(t, source)

		write(`
			PRAGMA journal_mode = WAL;
			PRAGMA wal_autocheckpoint = 0;
			PRAGMA wal_checkpoint(TRUNCATE);
			INSERT INTO items VALUES (3, 'wal only');
		`)

		base := copyDatabase(t, source)
		assertRows(t, base, initialRows)
		if root := os.Getenv("DB_CHORES_TEST_READONLY_ROOT"); root != "" {
			relative, err := filepath.Rel(os.TempDir(), source)
			if err != nil {
				t.Fatal(err)
			}
			source = filepath.Join(root, relative)
			for _, path := range []string{source, source + "-wal", source + "-shm"} {
				f, err := os.OpenFile(path, os.O_RDWR, 0)
				if err == nil {
					f.Close()
				}
				if !errors.Is(err, syscall.EROFS) {
					t.Fatalf("%s must be on a read-only mount: %v", path, err)
				}
			}
		}
		assertRows(t, takeSnapshot(t, source, t.TempDir()), initialRows+"\n3|wal only")
	})
}

func TestSnapshotWithOpenTransaction(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source.db")
	query(t, source, schema)
	write := openWriter(t, source)

	write(`
		PRAGMA journal_mode = WAL;
		BEGIN;
		INSERT INTO items VALUES (3, 'third');
	`)
	assertRows(t, takeSnapshot(t, source, t.TempDir()), initialRows)

	write(`
		INSERT INTO items VALUES (4, 'fourth');
		COMMIT;
	`)
	assertRows(t, takeSnapshot(t, source, t.TempDir()), initialRows+"\n3|third\n4|fourth")
}

func TestSnapshotFailure(t *testing.T) {
	t.Run("missing source", func(t *testing.T) {
		source := filepath.Join(t.TempDir(), "missing.db")
		err := failedSnapshot(t, testContext(t), source)
		if !strings.Contains(err.Error(), "unable to open database") {
			t.Fatal(err)
		}
		if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected source to remain missing: %v", err)
		}
	})

	t.Run("invalid source", func(t *testing.T) {
		source := filepath.Join(t.TempDir(), "invalid.db")
		if err := os.WriteFile(source, []byte("not a database"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := failedSnapshot(t, testContext(t), source)
		if !strings.Contains(err.Error(), "file is not a database") {
			t.Fatal(err)
		}
	})

	t.Run("locked source", func(t *testing.T) {
		source := filepath.Join(t.TempDir(), "source.db")
		query(t, source, schema)
		write := openWriter(t, source)
		write("BEGIN EXCLUSIVE;")

		t.Run("busy timeout", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err := failedSnapshot(t, ctx, source)
			if !strings.Contains(err.Error(), "database is locked") {
				t.Fatal(err)
			}
		})

		t.Run("cancellation", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			if err := failedSnapshot(t, ctx, source); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
		})
	})
}

func failedSnapshot(t *testing.T, ctx context.Context, source string) error {
	t.Helper()
	dir := t.TempDir()
	path, snapshotErr := Snapshot(ctx, source, dir)
	if path != "" || snapshotErr == nil {
		t.Fatalf("expected no snapshot: path = %q, error = %v", path, snapshotErr)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("staging directory still contains %v", files)
	}
	return snapshotErr
}

func takeSnapshot(t *testing.T, source, stagingDir string) string {
	t.Helper()
	path, err := Snapshot(testContext(t), source, stagingDir)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot mode = %o, want 600", info.Mode().Perm())
	}
	return copyDatabase(t, path)
}

func copyDatabase(t *testing.T, source string) string {
	t.Helper()
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "restored.db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertRows(t *testing.T, database, rows string) {
	t.Helper()
	got := query(t, database, `
		PRAGMA quick_check;
		SELECT sql FROM sqlite_schema ORDER BY name;
		SELECT id, name FROM items ORDER BY id;
	`)

	want := "ok\nCREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)\n" +
		"CREATE INDEX items_name ON items (name)\n" + rows
	if got != want {
		t.Fatalf("restored database:\n%s\nwant:\n%s", got, want)
	}
}

func query(t *testing.T, database, sql string) string {
	t.Helper()
	out, err := exec.CommandContext(testContext(t), "sqlite3",
		"-init", os.DevNull, "-batch", "-bail", "-list", "-noheader",
		database, sql,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("sqlite3: %v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func openWriter(t *testing.T, database string) func(string) {
	t.Helper()
	cmd := exec.CommandContext(testContext(t), "sqlite3",
		"-init", os.DevNull, "-batch", "-bail", database,
	)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	})
	lines := bufio.NewScanner(stdout)
	return func(sql string) {
		t.Helper()
		if _, err := io.WriteString(stdin, sql+"\nSELECT 'ready';\n"); err != nil {
			t.Fatal(err)
		}
		for lines.Scan() {
			if lines.Text() == "ready" {
				return
			}
		}
		t.Fatalf("SQLite writer exited before acknowledging SQL: %v", lines.Err())
	}
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}
