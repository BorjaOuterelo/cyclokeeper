package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

const keepBackups = 14

// Backup writes a copy for the given day into dir, unless there is one already,
// and keeps the latest two weeks. It reports whether it wrote one.
func (s *Store) Backup(ctx context.Context, dir string, day time.Time) (bool, error) {
	name := "cyclokeeper-" + day.Format(maintenance.DateLayout) + ".db"
	if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
		return false, nil
	}
	if err := s.copyTo(ctx, dir, name); err != nil {
		return false, err
	}
	old, err := filepath.Glob(filepath.Join(dir, "cyclokeeper-????-??-??.db"))
	if err != nil {
		return true, err
	}
	slices.Sort(old) // by date, thanks to the name
	for len(old) > keepBackups {
		err = errors.Join(err, os.Remove(old[0]))
		old = old[1:]
	}
	return true, err
}

// copyTo writes a complete copy of the database, replacing one with that name.
func (s *Store) copyTo(ctx context.Context, dir, name string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// A copy cut short must not pass for a backup, so it gets its name last.
	partial := filepath.Join(dir, name+".partial")
	if err := os.Remove(partial); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", partial); err != nil {
		return err
	}
	return os.Rename(partial, filepath.Join(dir, name))
}
