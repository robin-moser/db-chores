package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()

	dir := t.TempDir()
	binary := filepath.Join(dir, "db-chores")
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", binary, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build db-chores: %v\n%s", err, out)
	}

	source := filepath.Join(dir, "source.db")
	output := filepath.Join(dir, "backup's file.db")
	run := func(source, output string) (string, error) {
		cmd := exec.CommandContext(ctx, binary, "run-once")
		cmd.Env = append(cmd.Environ(),
			"DB_CHORES_ENGINE=sqlite",
			"DB_CHORES_SQLITE_PATH="+source,
			"DB_CHORES_OUTPUT="+output,
			"DB_CHORES_CRON=unused",
			"DB_CHORES_TZ=unused",
		)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	query := func(path, sql string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "sqlite3",
			"-init", os.DevNull, "-batch", "-bail", "-list", "-noheader", path, sql)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("sqlite3: %v\n%s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	restore := func(want string) []byte {
		t.Helper()
		out, err := run(source, output)
		if err != nil {
			t.Fatalf("run-once: %v\n%s", err, out)
		}
		data, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		restored := filepath.Join(t.TempDir(), "restored.db")
		if err := os.WriteFile(restored, data, 0o600); err != nil {
			t.Fatal(err)
		}
		got := query(restored, `
			PRAGMA quick_check;
			SELECT value FROM items ORDER BY id;
		`)
		if got != "ok\n"+want {
			t.Fatalf("restored %q, want %q", got, "ok\n"+want)
		}
		return data
	}

	query(source, `
		CREATE TABLE items (id INTEGER PRIMARY KEY, value TEXT NOT NULL);
		INSERT INTO items VALUES (1, 'first');
	`)
	restore("first")
	query(source, "INSERT INTO items VALUES (2, 'second');")
	last := restore("first\nsecond")

	bad := filepath.Join(dir, "bad.db")
	if err := os.WriteFile(bad, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(bad, output); err == nil || !strings.Contains(out, "file is not a database") {
		t.Fatalf("invalid source: %v\n%s", err, out)
	}
	if data, err := os.ReadFile(output); err != nil || !bytes.Equal(data, last) {
		t.Fatalf("invalid source changed the backup: %v", err)
	}

	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(empty, output); err == nil || !strings.Contains(out, "source is empty") {
		t.Fatalf("empty source: %v\n%s", err, out)
	}
	if data, err := os.ReadFile(output); err != nil || !bytes.Equal(data, last) {
		t.Fatalf("empty source changed the backup: %v", err)
	}

	link := filepath.Join(dir, "source alias.db")
	if err := os.Link(source, link); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(dir, "backup symlink.db")
	if err := os.Symlink(output, symlink); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{source, link, source + "-wal", symlink} {
		if out, err := run(source, target); err == nil {
			t.Errorf("accepted unsafe output %q:\n%s", target, out)
		}
	}
}

func TestScheduleConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DB_CHORES_ENGINE", "sqlite")
	t.Setenv("DB_CHORES_SQLITE_PATH", filepath.Join(dir, "source.db"))
	t.Setenv("DB_CHORES_OUTPUT", filepath.Join(dir, "backup.db"))

	for _, tt := range []struct {
		name, cron, zone, want string
	}{
		{"missing schedule", "", "", "DB_CHORES_CRON"},
		{"invalid schedule", "61 * * * *", "", "DB_CHORES_CRON"},
		{"interval", "@every 1h", "", "DB_CHORES_CRON"},
		{"invalid zone", "0 3 * * *", "Invalid/Zone", "DB_CHORES_TZ"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DB_CHORES_CRON", tt.cron)
			t.Setenv("DB_CHORES_TZ", tt.zone)
			err := run(t.Context(), nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want error for %s", err, tt.want)
			}
		})
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("invalid config touched output directory: %v, %v", entries, err)
	}
}
