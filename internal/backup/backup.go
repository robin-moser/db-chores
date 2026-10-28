package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var ErrBusy = errors.New("backup already running")

const stateDir = ".db-chores"

// Run publishes a dump at output. The dump must create, check, and close the
// file at the supplied staging path before returning success.
func Run(ctx context.Context, output string, dump func(context.Context, string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	parent, err := filepath.EvalSymlinks(filepath.Dir(output))
	if err != nil {
		return fmt.Errorf("resolve output directory: %w", err)
	}
	parent, err = filepath.Abs(parent)
	if err != nil {
		return err
	}
	name := filepath.Base(output)
	output = filepath.Join(parent, name)
	for _, component := range strings.Split(output, string(os.PathSeparator)) {
		if strings.EqualFold(component, stateDir) {
			return fmt.Errorf("output uses reserved directory name %q", stateDir)
		}
	}
	if err := checkOutput(output); err != nil {
		return err
	}

	state := filepath.Join(parent, stateDir)
	lockPath := filepath.Join(state, name)
	for _, dir := range []string{state, lockPath} {
		if err := ensurePrivateDir(dir); err != nil {
			return fmt.Errorf("prepare backup state: %w", err)
		}
	}
	lock, err := os.Open(lockPath)
	if err != nil {
		return fmt.Errorf("open backup lock: %w", err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return fmt.Errorf("%w for %q", ErrBusy, output)
		}
		return fmt.Errorf("lock backup: %w", err)
	}

	stage, err := newStage(lockPath)
	if err != nil {
		return fmt.Errorf("prepare backup staging: %w", err)
	}
	defer os.RemoveAll(stage)
	path := filepath.Join(stage, "dump")

	if err := dump(ctx, path); err != nil {
		return fmt.Errorf("dump backup: %w", err)
	}
	if err := syncDump(path); err != nil {
		return fmt.Errorf("finish staged backup: %w", err)
	}
	dir, err := os.Open(parent)
	if err != nil {
		return fmt.Errorf("open output directory: %w", err)
	}
	defer dir.Close()

	if err := checkOutput(output); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(path, output); err != nil {
		return fmt.Errorf("replace backup: %w", err)
	}
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("backup replaced but durability is uncertain: sync output directory: %w", err)
	}
	return nil
}

func checkOutput(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check backup output: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("backup output must be a regular file: %q", path)
	}
	return nil
}

func ensurePrivateDir(path string) error {
	err := os.Mkdir(path, 0o700)
	if !errors.Is(err, os.ErrExist) {
		return err
	}

	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("not a private directory: %q", path)
	}
	return nil
}

func newStage(lockPath string) (string, error) {
	const prefix = "stage-"
	entries, err := os.ReadDir(lockPath)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), prefix) {
			if err := os.RemoveAll(filepath.Join(lockPath, entry.Name())); err != nil {
				return "", err
			}
		}
	}

	// Give each attempt its own path in case a killed runner left a client alive.
	return os.MkdirTemp(lockPath, prefix)
}

func syncDump(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("staged dump must be a nonempty regular file")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	syncErr := f.Sync()
	return errors.Join(syncErr, f.Close())
}
