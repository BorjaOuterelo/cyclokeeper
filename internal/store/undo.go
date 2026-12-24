package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Every change can be undone. Triggers note, for each row touched, the statement
// that puts it back, so new features are covered without code of their own.

const keepChanges = 100

// undoable are the tables that hold the rider's data. Each has an integer id.
var undoable = []string{"bikes", "shares", "jobs", "parts", "part_uses", "waxes", "visits", "work", "measurements", "rides", "entries", "todos"}

// routine are the tables with readings, which come in every day. They stay out
// of undo, where they would push out the changes a rider wants to take back.
var routine = []string{"odometers", "ride_hours"}

// Change is one past change to the log.
type Change struct {
	ID     int64
	MadeAt string // UTC
	What   string
}

// inTx runs one change to the log and makes it possible to undo it.
func (s *Store) inTx(ctx context.Context, what string, fn func(*sql.Tx) error) error {
	return s.inPlainTx(ctx, func(tx *sql.Tx) error {
		var id int64
		if err := tx.QueryRowContext(ctx, "INSERT INTO changes (made_at, what) VALUES (datetime('now'), ?) RETURNING id", what).Scan(&id); err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM changes WHERE id <= ? - ?
			OR (id = ? AND NOT EXISTS (SELECT 1 FROM undo_log WHERE change_id = ?))`, id, keepChanges, id, id)
		return err
	})
}

// UndoLast reverts the latest change and returns it, with the one before it.
func (s *Store) UndoLast(ctx context.Context) (undone Change, previous *Change, err error) {
	err = s.inPlainTx(ctx, func(tx *sql.Tx) error {
		last, err := collect(ctx, tx, func(r *sql.Rows) (c Change, err error) {
			err = r.Scan(&c.ID, &c.MadeAt, &c.What)
			return
		}, "SELECT id, made_at, what FROM changes ORDER BY id DESC LIMIT 2")
		if err != nil {
			return err
		}
		if len(last) == 0 {
			return errors.New("there is nothing to undo")
		}
		undone = last[0]
		if len(last) > 1 {
			previous = &last[1]
		}
		statements, err := collect(ctx, tx, func(r *sql.Rows) (q string, err error) {
			err = r.Scan(&q)
			return
		}, "SELECT statement FROM undo_log WHERE change_id = ? ORDER BY id DESC", undone.ID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
			return err
		}
		for _, q := range statements {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return fmt.Errorf("undo %q: %w", undone.What, err)
			}
		}
		// This also drops what the triggers noted while undoing.
		_, err = tx.ExecContext(ctx, "DELETE FROM changes WHERE id = ?", undone.ID)
		return err
	})
	return undone, previous, err
}

func (s *Store) dropUndoTriggers(ctx context.Context) error {
	names, err := collect(ctx, s.db, scanString, "SELECT name FROM sqlite_master WHERE type = 'trigger' AND name LIKE 'undo\\_%' ESCAPE '\\'")
	if err != nil {
		return err
	}
	for _, n := range names {
		if _, err := s.db.ExecContext(ctx, "DROP TRIGGER "+n); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) createUndoTriggers(ctx context.Context) error {
	for _, table := range undoable {
		columns, err := collect(ctx, s.db, scanString, "SELECT name FROM pragma_table_info(?)", table)
		if err != nil {
			return err
		}
		if !slices.Contains(columns, "id") {
			return fmt.Errorf("table %s cannot be undone: it has no id", table)
		}
		var assign, values []string
		for _, c := range columns {
			assign = append(assign, fmt.Sprintf("'%s = ' || quote(old.%s)", c, c))
			values = append(values, fmt.Sprintf("quote(old.%s)", c))
		}
		for event, reverse := range map[string]string{
			"INSERT": fmt.Sprintf("'DELETE FROM %s WHERE id = ' || new.id", table),
			"UPDATE": fmt.Sprintf("'UPDATE %s SET ' || %s || ' WHERE id = ' || new.id", table, strings.Join(assign, " || ', ' || ")),
			"DELETE": fmt.Sprintf("'INSERT INTO %s (%s) VALUES (' || %s || ')'", table, strings.Join(columns, ", "), strings.Join(values, " || ', ' || ")),
		} {
			_, err := s.db.ExecContext(ctx, fmt.Sprintf(`CREATE TRIGGER undo_%s_%s AFTER %s ON %s BEGIN
				INSERT INTO undo_log (change_id, statement) SELECT max(id), %s FROM changes; END`,
				table, strings.ToLower(event), event, table, reverse))
			if err != nil {
				return fmt.Errorf("undo trigger on %s: %w", table, err)
			}
		}
	}
	return nil
}

func scanString(r *sql.Rows) (v string, err error) {
	err = r.Scan(&v)
	return
}
