package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// Columns that hold a list as JSON.
var listColumns = []string{"measurements", "additives"} // the first in files from before it was a table

// Export writes everything in a database as JSON: a list of rows for each table.
// It only reads, so it can run beside a server that has the same file open.
func Export(ctx context.Context, path string, w io.Writer) (err error) {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(ctx, nil) // one moment for all tables
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = tx.Rollback() }()
	there, err := collect(ctx, tx, scanString, "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	sep := "{\n"
	for _, table := range append(slices.Clone(undoable), routine...) {
		if !slices.Contains(there, table) {
			continue // a database that this version has not upgraded yet
		}
		if _, err := fmt.Fprintf(w, "%s%q: [", sep, table); err != nil {
			return err
		}
		sep = ",\n"
		if err := exportTable(ctx, tx, table, w); err != nil {
			return fmt.Errorf("export %s: %w", table, err)
		}
	}
	_, err = io.WriteString(w, "\n}\n")
	return err
}

func exportTable(ctx context.Context, q querier, table string, w io.Writer) error {
	var columns []string
	rows, err := collect(ctx, q, func(r *sql.Rows) (string, error) {
		var err error
		if columns == nil {
			if columns, err = r.Columns(); err != nil {
				return "", err
			}
		}
		values := make([]any, len(columns))
		into := make([]any, len(columns))
		for i := range values {
			into[i] = &values[i]
		}
		if err := r.Scan(into...); err != nil {
			return "", err
		}
		var fields []string
		for i, c := range columns {
			v := values[i]
			if text, ok := v.(string); ok && slices.Contains(listColumns, c) && json.Valid([]byte(text)) {
				v = json.RawMessage(text)
			}
			b, err := json.Marshal(v)
			if err != nil {
				return "", err
			}
			fields = append(fields, fmt.Sprintf("%q: %s", c, b))
		}
		return "\n  {" + strings.Join(fields, ", ") + "}", nil
	}, "SELECT * FROM "+table+" ORDER BY id")
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, strings.Join(rows, ",")+"\n]")
	return err
}
