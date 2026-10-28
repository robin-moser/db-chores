package sqlite

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Snapshot creates a checked standalone SQLite file in a private directory
// under stagingDir. The caller owns that directory on success.
func Snapshot(ctx context.Context, source, stagingDir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}

	source, err := filepath.Abs(source)
	if err != nil {
		return "", err
	}
	stagingDir, err = filepath.Abs(stagingDir)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(stagingDir, ".sqlite-")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()

	// Some SQLite builds require the VACUUM INTO destination not to exist.
	path := filepath.Join(dir, "snapshot.db")
	sql := "VACUUM INTO '" + strings.ReplaceAll(path, "'", "''") + "';"
	if _, err := readOnlyQuery(ctx, source, sql); err != nil {
		return "", fmt.Errorf("snapshot SQLite source: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return "", err
	}
	result, err := readOnlyQuery(ctx, path, "PRAGMA quick_check;")
	if err != nil {
		return "", fmt.Errorf("check SQLite snapshot: %w", err)
	}
	if result != "ok" {
		return "", fmt.Errorf("SQLite snapshot quick_check: %q", result)
	}
	keep = true
	return path, nil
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
