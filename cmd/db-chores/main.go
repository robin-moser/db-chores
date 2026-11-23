package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/robin-moser/db-chores/internal/backup"
	"github.com/robin-moser/db-chores/internal/sqlite"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	once := len(args) == 1 && args[0] == "run-once"
	if len(args) != 0 && !once {
		return errors.New("usage: db-chores [run-once]")
	}
	if os.Getenv("DB_CHORES_ENGINE") != "sqlite" {
		return errors.New("DB_CHORES_ENGINE must be sqlite")
	}
	source := os.Getenv("DB_CHORES_SQLITE_PATH")
	output := os.Getenv("DB_CHORES_OUTPUT")
	if source == "" || output == "" {
		return errors.New("DB_CHORES_SQLITE_PATH and DB_CHORES_OUTPUT are required")
	}
	if strings.HasSuffix(output, string(os.PathSeparator)) {
		return errors.New("DB_CHORES_OUTPUT must name a file")
	}

	output = filepath.Clean(output)
	job := func(ctx context.Context) error {
		return runBackup(ctx, source, output)
	}
	if once {
		return job(ctx)
	}
	schedule, zone, err := parseSchedule(os.Getenv("DB_CHORES_CRON"), os.Getenv("DB_CHORES_TZ"))
	if err != nil {
		return err
	}
	return runScheduled(ctx, schedule, zone, job)
}

func runBackup(ctx context.Context, source, output string) error {
	source, err := filepath.EvalSymlinks(source)
	if err != nil {
		return fmt.Errorf("resolve SQLite source: %w", err)
	}
	if err := protectSource(source, output); err != nil {
		return err
	}

	return backup.Run(ctx, output, func(ctx context.Context, path string) error {
		return sqlite.Snapshot(ctx, source, path)
	})
}

func protectSource(source, output string) error {
	sourceDir, err := os.Stat(filepath.Dir(source))
	if err != nil {
		return err
	}
	outputDir, err := os.Stat(filepath.Dir(output))
	if err != nil {
		return err
	}
	target, err := os.Lstat(output)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	sameDir := os.SameFile(sourceDir, outputDir)
	name := filepath.Base(output)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		path := source + suffix
		if sameDir && strings.EqualFold(filepath.Base(path), name) {
			return errors.New("backup output would replace a SQLite source file")
		}
		if target == nil {
			continue
		}
		info, err := os.Stat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && os.SameFile(info, target) {
			return errors.New("backup output aliases a SQLite source file")
		}
	}
	return nil
}
