package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// EntryChange describes a new diary entry or an edit. Nil fields keep their value.
type EntryChange struct {
	ID               int64 // 0 for a new one
	Bike, Kind, What *string
	PartID           *int64
	On               *time.Time // required for a new one
	OdometerKm, Cost *float64
	Link             *string
	Clear            []string // fields to empty: bike, part_id, odometer_km, cost
}

const selectEntries = `SELECT e.id, coalesce(b.name, ''), e.part_id, e.happened_on, e.kind, e.what, e.odometer_km, e.cost, e.link
	FROM entries e LEFT JOIN bikes b ON b.id = e.bike_id `

func scanEntry(r *sql.Rows) (e maintenance.Entry, err error) {
	var on string
	if err = r.Scan(&e.ID, &e.Bike, &e.PartID, &on, &e.Kind, &e.What, &e.OdometerKm, &e.Cost, &e.Link); err != nil {
		return
	}
	e.On, err = time.Parse(maintenance.DateLayout, on)
	return
}

// Entries lists what the rider wrote in the diary, newest first.
func (s *Store) Entries(ctx context.Context) ([]maintenance.Entry, error) {
	return loadEntries(ctx, s.db, "")
}

func loadEntries(ctx context.Context, q querier, where string, args ...any) ([]maintenance.Entry, error) {
	entries, err := collect(ctx, q, scanEntry, selectEntries+where+" ORDER BY e.happened_on DESC, e.id DESC", args...)
	if err != nil {
		return nil, err
	}
	labels, err := partLabels(ctx, q)
	for i, e := range entries {
		if e.PartID != nil {
			entries[i].Part = labels[*e.PartID]
		}
	}
	return entries, err
}

func oneEntry(ctx context.Context, q querier, id int64) (maintenance.Entry, error) {
	found, err := loadEntries(ctx, q, "WHERE e.id = ?", id)
	if err != nil {
		return maintenance.Entry{}, err
	}
	if len(found) == 0 {
		return maintenance.Entry{}, fmt.Errorf("diary entry %d: %w", id, ErrNotFound)
	}
	return found[0], nil
}

// SaveEntry writes in the diary or changes what is there. A crash on a bike opens
// to-dos to check it, which go if the entry is removed.
func (s *Store) SaveEntry(ctx context.Context, c EntryChange) (out maintenance.Entry, err error) {
	what := fmt.Sprintf("save diary entry %d", c.ID)
	if c.ID == 0 {
		what = fmt.Sprintf("add diary entry %q", strings.TrimSpace(deref(c.What)))
	}
	err = s.inOdometerTx(ctx, what, func(tx *sql.Tx) error {
		e := maintenance.Entry{Kind: "note"}
		if c.ID != 0 {
			if e, err = oneEntry(ctx, tx, c.ID); err != nil {
				return err
			}
		} else if c.On == nil {
			return fmt.Errorf("say on which day it happened")
		}
		wasCrash := e.Kind == "crash"
		if err := clearFields(c.Clear, map[string]func(){
			"bike":        func() { e.Bike = "" },
			"part_id":     func() { e.PartID = nil },
			"odometer_km": func() { e.OdometerKm = nil },
			"cost":        func() { e.Cost = nil },
		}); err != nil {
			return err
		}
		set(&e.Bike, c.Bike)
		set(&e.Kind, c.Kind)
		set(&e.What, c.What)
		set(&e.Link, c.Link)
		set(&e.On, c.On)
		give(&e.PartID, c.PartID)
		give(&e.OdometerKm, c.OdometerKm)
		give(&e.Cost, c.Cost)
		for _, text := range []*string{&e.Bike, &e.What, &e.Link} {
			*text = strings.TrimSpace(*text)
		}
		if err := e.Validate(); err != nil {
			return err
		}
		bikeID, err := aboutWhat(ctx, tx, e.Bike, e.PartID)
		if err != nil {
			return err
		}
		var id any
		if e.ID != 0 {
			id = e.ID
		}
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO entries (id, bike_id, part_id, happened_on, kind, what, odometer_km, cost, link) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET bike_id = excluded.bike_id, part_id = excluded.part_id, happened_on = excluded.happened_on,
				kind = excluded.kind, what = excluded.what, odometer_km = excluded.odometer_km, cost = excluded.cost, link = excluded.link
			RETURNING id`,
			id, bikeID, e.PartID, dateOrNil(&e.On), e.Kind, e.What, e.OdometerKm, e.Cost, e.Link).Scan(&e.ID); err != nil {
			return err
		}
		if e.Kind == "crash" && !wasCrash && e.Bike != "" {
			for _, t := range maintenance.CrashChecks(e) {
				t.EntryID = &e.ID
				if _, err := writeTodo(ctx, tx, t); err != nil {
					return err
				}
			}
		}
		out, err = oneEntry(ctx, tx, e.ID)
		return err
	})
	return out, err
}

// RemoveEntry deletes a diary entry and returns what it was.
func (s *Store) RemoveEntry(ctx context.Context, id int64) (gone maintenance.Entry, err error) {
	err = s.inTx(ctx, fmt.Sprintf("remove diary entry %d", id), func(tx *sql.Tx) error {
		if gone, err = oneEntry(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM entries WHERE id = ?", id)
		return err
	})
	return gone, err
}
