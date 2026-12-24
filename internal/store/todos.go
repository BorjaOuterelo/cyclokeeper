package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// TodoChange describes a new to-do or an edit. Nil fields keep their value.
type TodoChange struct {
	ID         int64 // 0 for a new one
	Bike, What *string
	Buy        *bool
	PartID     *int64
	DueOn      *time.Time
	DueKm      *float64
	AddedOn    time.Time // for a new one
	DoneOn     *time.Time
	Clear      []string // fields to empty: bike, part_id, due_date, due_km, done
}

const selectTodos = `SELECT t.id, coalesce(b.name, ''), t.part_id, t.visit_id, t.entry_id, t.what, t.buy, t.due_on, t.due_km, t.added_on, t.done_on
	FROM todos t LEFT JOIN bikes b ON b.id = t.bike_id `

func scanTodo(r *sql.Rows) (t maintenance.Todo, err error) {
	var due, added, done sql.NullString
	if err = r.Scan(&t.ID, &t.Bike, &t.PartID, &t.ServiceID, &t.EntryID, &t.What, &t.Buy, &due, &t.DueKm, &added, &done); err != nil {
		return
	}
	var addedOn *time.Time
	if err = parseDates(map[**time.Time]sql.NullString{&t.DueOn: due, &addedOn: added, &t.DoneOn: done}); err == nil && addedOn != nil {
		t.AddedOn = *addedOn
	}
	return
}

// Todos lists the to-dos, oldest first. The open ones leave out retired bikes.
func (s *Store) Todos(ctx context.Context, open bool) ([]maintenance.Todo, error) {
	return loadTodos(ctx, s.db, "WHERE NOT ? OR (t.done_on IS NULL AND NOT coalesce(b.retired, 0))", open)
}

func loadTodos(ctx context.Context, q querier, where string, args ...any) ([]maintenance.Todo, error) {
	todos, err := collect(ctx, q, scanTodo, selectTodos+where+" ORDER BY t.added_on, t.id", args...)
	if err != nil {
		return nil, err
	}
	labels, err := partLabels(ctx, q)
	for i, t := range todos {
		if t.PartID != nil {
			todos[i].Part = labels[*t.PartID]
		}
	}
	return todos, err
}

func partLabels(ctx context.Context, q querier) (map[int64]string, error) {
	parts, err := loadParts(ctx, q, "")
	out := map[int64]string{}
	for _, p := range parts {
		out[p.ID] = p.Label()
	}
	return out, err
}

// SaveTodo adds a to-do or changes one.
func (s *Store) SaveTodo(ctx context.Context, c TodoChange) (out maintenance.Todo, err error) {
	what := fmt.Sprintf("save to-do %d", c.ID)
	if c.ID == 0 {
		what = fmt.Sprintf("add to-do %q", strings.TrimSpace(deref(c.What)))
	}
	err = s.inTx(ctx, what, func(tx *sql.Tx) error {
		out, err = changeTodo(ctx, tx, c)
		return err
	})
	return out, err
}

func oneTodo(ctx context.Context, q querier, id int64) (maintenance.Todo, error) {
	found, err := loadTodos(ctx, q, "WHERE t.id = ?", id)
	if err != nil {
		return maintenance.Todo{}, err
	}
	if len(found) == 0 {
		return maintenance.Todo{}, fmt.Errorf("to-do %d: %w", id, ErrNotFound)
	}
	return found[0], nil
}

func changeTodo(ctx context.Context, tx *sql.Tx, c TodoChange) (maintenance.Todo, error) {
	t := maintenance.Todo{AddedOn: c.AddedOn}
	if c.ID != 0 {
		var err error
		if t, err = oneTodo(ctx, tx, c.ID); err != nil {
			return t, err
		}
	}
	if err := clearFields(c.Clear, map[string]func(){
		"bike":     func() { t.Bike = "" },
		"part_id":  func() { t.PartID = nil },
		"due_date": func() { t.DueOn = nil },
		"due_km":   func() { t.DueKm = nil },
		"done":     func() { t.DoneOn = nil },
	}); err != nil {
		return t, err
	}
	set(&t.Bike, c.Bike)
	set(&t.What, c.What)
	set(&t.Buy, c.Buy)
	give(&t.PartID, c.PartID)
	give(&t.DueOn, c.DueOn)
	give(&t.DueKm, c.DueKm)
	give(&t.DoneOn, c.DoneOn)
	return writeTodo(ctx, tx, t)
}

func writeTodo(ctx context.Context, tx *sql.Tx, t maintenance.Todo) (maintenance.Todo, error) {
	t.Bike, t.What = strings.TrimSpace(t.Bike), strings.TrimSpace(t.What)
	if err := t.Validate(); err != nil {
		return t, err
	}
	bikeID, err := aboutWhat(ctx, tx, t.Bike, t.PartID)
	if err != nil {
		return t, err
	}
	var id any
	if t.ID != 0 {
		id = t.ID
	}
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO todos (id, bike_id, part_id, visit_id, entry_id, what, buy, due_on, due_km, added_on, done_on)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET bike_id = excluded.bike_id, part_id = excluded.part_id, what = excluded.what, buy = excluded.buy,
			due_on = excluded.due_on, due_km = excluded.due_km, done_on = excluded.done_on
		RETURNING id`,
		id, bikeID, t.PartID, t.ServiceID, t.EntryID, t.What, t.Buy, dateOrNil(t.DueOn), t.DueKm, dateOrNil(&t.AddedOn), dateOrNil(t.DoneOn)).Scan(&t.ID); err != nil {
		return t, err
	}
	return oneTodo(ctx, tx, t.ID)
}

// aboutWhat checks the bike and part that a to-do or an entry is about, each of
// which may be left out, and gives the id of the bike or nil.
func aboutWhat(ctx context.Context, tx *sql.Tx, bike string, partID *int64) (any, error) {
	if partID != nil {
		if _, err := onePart(ctx, tx, *partID); err != nil {
			return nil, err
		}
	}
	if bike == "" {
		return nil, nil
	}
	id, _, err := findBike(ctx, tx, bike)
	if err != nil {
		return nil, err
	}
	return id, nil
}

// RemoveTodo deletes a to-do that is no longer wanted, and returns what it was.
func (s *Store) RemoveTodo(ctx context.Context, id int64) (gone maintenance.Todo, err error) {
	err = s.inTx(ctx, fmt.Sprintf("remove to-do %d", id), func(tx *sql.Tx) error {
		if gone, err = oneTodo(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM todos WHERE id = ?", id)
		return err
	})
	return gone, err
}
