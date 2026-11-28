package sqlite

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Snapshot creates a checked standalone SQLite file at a new path in staging.
func Snapshot(ctx context.Context, source, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}

	source, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	info, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf("stat SQLite source: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("SQLite source must be a regular file")
	}
	if info.Size() == 0 {
		return errors.New("SQLite source is empty")
	}

	path, err = filepath.Abs(path)
	if err != nil {
		return err
	}

	sql := "VACUUM INTO '" + strings.ReplaceAll(path, "'", "''") + "';"
	if _, err := readOnlyQuery(ctx, source, sql); err != nil {
		return fmt.Errorf("snapshot SQLite source: %w", err)
	}
	result, err := readOnlyQuery(ctx, path, "PRAGMA quick_check;")
	if err != nil {
		return fmt.Errorf("check SQLite snapshot: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("SQLite snapshot quick_check: %q", result)
	}
	return nil
}

func readOnlyQuery(ctx context.Context, path, sql string) (string, error) {
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	out, err := exec.CommandContext(ctx, "sqlite3",
		"-init", os.DevNull, "-batch", "-bail", "-list", "-noheader",
		"-readonly", "-cmd", ".timeout 1000", uri.String(), sql).CombinedOutput()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	result := strings.TrimSpace(string(out))
	if err != nil {
		return "", fmt.Errorf("sqlite3: %w: %s", err, result)
	}
	return result, nil
}
