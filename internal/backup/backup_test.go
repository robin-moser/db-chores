package backup

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	output := filepath.Join(outputDir(t), "backup")
	if err := Run(ctx, output, writeDump("first")); err != nil {
		t.Fatal(err)
	}
	assertDump(t, output, "first")
	before, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode().Perm() != 0o600 {
		t.Fatalf("published mode = %o, want 600", before.Mode().Perm())
	}

	started := make(chan error, 1)
	finish := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, output, func(ctx context.Context, path string) error {
			err := writeDump("second")(ctx, path)
			started <- err
			select {
			case <-finish:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case err := <-started:
		if err != nil {
			t.Fatal(err)
		}
	case err := <-done:
		t.Fatalf("replacement exited before writing: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	assertDump(t, output, "first")
	reader, err := os.Open(output)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	old, err := io.ReadAll(reader)
	if err != nil || string(old) != "first" {
		t.Fatalf("open reader got %q: %v", old, err)
	}
	assertDump(t, output, "second")
}

func TestRunFailure(t *testing.T) {
	output := filepath.Join(outputDir(t), "backup")
	failed := errors.New("dump failed")
	partial := func(ctx context.Context, path string) error {
		if err := writeDump("partial")(ctx, path); err != nil {
			return err
		}
		return failed
	}

	if err := Run(t.Context(), output, partial); !errors.Is(err, failed) {
		t.Fatalf("first failed run: %v", err)
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("first failed run left a published file: %v", err)
	}
	if err := Run(t.Context(), output, writeDump("good")); err != nil {
		t.Fatal(err)
	}
	if err := Run(t.Context(), output, partial); !errors.Is(err, failed) {
		t.Fatalf("failed replacement: %v", err)
	}
	assertDump(t, output, "good")

	if err := Run(t.Context(), output, writeDump("")); err == nil {
		t.Fatal("empty dump was accepted")
	}
	assertDump(t, output, "good")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := Run(ctx, output, func(ctx context.Context, path string) error {
		err := writeDump("canceled")(ctx, path)
		cancel()
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled replacement: %v", err)
	}
	assertDump(t, output, "good")
}

func TestRunDiskFull(t *testing.T) {
	root := os.Getenv("DB_CHORES_TEST_DISK_FULL_ROOT")
	if root == "" {
		t.Skip("requires the small Linux test mount")
	}
	output := filepath.Join(tempDir(t, root), "backup")
	if err := Run(t.Context(), output, writeDump("good")); err != nil {
		t.Fatal(err)
	}

	err := Run(t.Context(), output, func(_ context.Context, path string) error {
		return os.WriteFile(path, bytes.Repeat([]byte{'x'}, 2<<20), 0o600)
	})
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("expected ENOSPC, got %v", err)
	}
	assertDump(t, output, "good")
}

func TestRunKilled(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	if output := os.Getenv("DB_CHORES_TEST_KILL_OUTPUT"); output != "" {
		err := Run(ctx, output, func(ctx context.Context, path string) error {
			if err := writeDump("partial")(ctx, path); err != nil {
				return err
			}
			fmt.Println(path)
			<-ctx.Done()
			return ctx.Err()
		})
		t.Fatal(err)
	}

	output := filepath.Join(outputDir(t), "backup")
	if err := Run(ctx, output, writeDump("good")); err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRunKilled$")
	child.Env = append(os.Environ(), "DB_CHORES_TEST_KILL_OUTPUT="+output)
	child.Stderr = os.Stderr
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}

	lines := bufio.NewScanner(stdout)
	ready := lines.Scan()
	staged := lines.Text()
	var competeErr error
	if ready {
		competeErr = Run(ctx, output, writeDump("competitor"))
	}
	killErr := child.Process.Kill()
	waitErr := child.Wait()
	if !ready || killErr != nil || waitErr == nil {
		t.Fatalf("could not kill staged run: stdout %q, kill %v, wait %v", staged, killErr, waitErr)
	}
	if !errors.Is(competeErr, ErrBusy) {
		t.Fatalf("competing run: %v", competeErr)
	}
	assertDump(t, staged, "partial")
	assertDump(t, output, "good")

	if err := Run(ctx, output, writeDump("recovered")); err != nil {
		t.Fatal(err)
	}
	assertDump(t, output, "recovered")
	if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandoned staging file remains: %v", err)
	}
}

func writeDump(contents string) func(context.Context, string) error {
	return func(_ context.Context, path string) error {
		return os.WriteFile(path, []byte(contents), 0o644)
	}
}

func assertDump(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s: got %q, want %q, error: %v", path, got, want, err)
	}
}

func outputDir(t *testing.T) string {
	t.Helper()
	return tempDir(t, os.Getenv("DB_CHORES_TEST_OUTPUT_ROOT"))
}

func tempDir(t *testing.T, root string) string {
	t.Helper()
	if root == "" {
		return t.TempDir()
	}
	dir, err := os.MkdirTemp(root, "db-chores-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return dir
}
