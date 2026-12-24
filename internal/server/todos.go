package server

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

type todoOut struct {
	ID        int64    `json:"id" jsonschema:"for save_todo and closes in log_service"`
	Bike      string   `json:"bike,omitempty" jsonschema:"missing if it is for no bike in particular"`
	What      string   `json:"what"`
	Buy       bool     `json:"buy,omitempty" jsonschema:"something to buy"`
	Status    string   `json:"status" jsonschema:"due, soon, needs_reading, open (it can wait) or done"`
	Then      string   `json:"then,omitempty" jsonschema:"only when looking ahead: the status at the end"`
	DueDate   string   `json:"due_date,omitempty"`
	DueKm     *float64 `json:"due_km,omitempty" jsonschema:"at this odometer of the bike"`
	Missing   []string `json:"missing,omitempty"`
	Part      string   `json:"part,omitempty"`
	PartID    int64    `json:"part_id,omitempty"`
	AddedOn   string   `json:"added_on,omitempty"`
	DoneOn    string   `json:"done_on,omitempty"`
	ServiceID int64    `json:"service_id,omitempty" jsonschema:"the service that advised it"`
	EntryID   int64    `json:"entry_id,omitempty" jsonschema:"the diary entry that called for it, such as a crash"`
}

func toTodoOut(t maintenance.Todo, status maintenance.Status, missing []string) todoOut {
	out := todoOut{ID: t.ID, Bike: t.Bike, What: t.What, Buy: t.Buy, Status: string(status), DueDate: dateString(t.DueOn), DueKm: t.DueKm, Missing: missing,
		Part: t.Part, PartID: deref(t.PartID), AddedOn: dateString(&t.AddedOn), DoneOn: dateString(t.DoneOn), ServiceID: deref(t.ServiceID), EntryID: deref(t.EntryID)}
	switch {
	case t.DoneOn != nil:
		out.Status, out.Missing = "done", nil
	case status == maintenance.OK:
		out.Status = "open" // "ok" would sound as if it were done
	}
	return out
}

// todo works out how urgent a to-do is, today and at the end of a forecast.
func (l *logbook) todo(t maintenance.Todo, ahead *forecast) todoOut {
	at := func(odometers maintenance.Odometers, day time.Time) maintenance.Result {
		r := t.Evaluate(odometers.Get(t.Bike), day)
		if t.DueKm != nil {
			r = r.WithOld(l.known.oldOf(t.Bike), l.today).WithDoubts(l.known.doubtsOf(t.Bike))
		}
		return r
	}
	now := at(l.known.all, l.today)
	out := toTodoOut(t, now.Status, now.Missing)
	if ahead != nil && (t.DueKm != nil || t.DueOn != nil) {
		then := at(ahead.odometers, ahead.day)
		if t.DueKm != nil {
			then = then.Without(ahead.missing(maintenance.Job{EveryKm: 1}, t.Bike))
		}
		out.Then = toTodoOut(t, then.Status, nil).Status
	}
	return out
}

// openTodos lists what is still to be done or bought, most urgent first.
func (l *logbook) openTodos(ahead *forecast) []todoOut {
	var out []todoOut
	for _, t := range l.todos {
		out = append(out, l.todo(t, ahead))
	}
	rank := func(t todoOut) int {
		if t.Status == "open" {
			return maintenance.OK.Rank()
		}
		return maintenance.Status(t.Status).Rank()
	}
	slices.SortStableFunc(out, func(a, b todoOut) int { return cmp.Compare(rank(a), rank(b)) })
	return out
}

// maySettle lists the open to-dos that some work on a bike may have settled.
func (l *logbook) maySettle(bike string, partID int64, names ...string) []todoOut {
	var out []todoOut
	for _, t := range maintenance.TodosDoneBy(l.todos, bike, partID, names...) {
		out = append(out, l.todo(t, nil))
	}
	return out
}

type saveTodoIn struct {
	ID      int64       `json:"id,omitempty" jsonschema:"to change one: its id"`
	What    *string     `json:"what,omitempty" jsonschema:"what is to be done or bought, in a few words"`
	Bike    *string     `json:"bike,omitempty" jsonschema:"the bike's name in the log; omit for something like a helmet"`
	Buy     *bool       `json:"buy,omitempty" jsonschema:"true for something to buy"`
	PartID  *int64      `json:"part_id,omitempty" jsonschema:"the part it is about, from list_parts"`
	DueDate string      `json:"due_date,omitempty" jsonschema:"YYYY-MM-DD, if the user names a day"`
	DueKm   *float64    `json:"due_km,omitempty" jsonschema:"the bike's total km at which it is due, if the user names a distance; whichever comes first"`
	Done    *bool       `json:"done,omitempty" jsonschema:"true once it is done or bought; false opens it again"`
	DoneOn  string      `json:"done_on,omitempty" jsonschema:"with done, YYYY-MM-DD; today if omitted"`
	Clear   []clearTodo `json:"clear,omitempty" jsonschema:"fields to empty"`
	Remove  bool        `json:"remove,omitempty" jsonschema:"true deletes it, if it is no longer wanted"`
}

type savedTodoOut struct {
	todoOut
	Removed bool `json:"removed,omitempty"`
}

func (t *tools) saveTodo(ctx context.Context, _ *mcp.CallToolRequest, in saveTodoIn) (*mcp.CallToolResult, savedTodoOut, error) {
	if in.Remove {
		if !reflect.DeepEqual(in, saveTodoIn{ID: in.ID, Remove: true}) {
			return nil, savedTodoOut{}, errors.New("to remove a to-do, give only id")
		}
		gone, err := t.store.RemoveTodo(ctx, in.ID)
		return nil, savedTodoOut{todoOut: toTodoOut(gone, maintenance.OK, nil), Removed: err == nil}, err
	}
	c := store.TodoChange{ID: in.ID, Bike: in.Bike, What: in.What, Buy: in.Buy, PartID: in.PartID, DueKm: in.DueKm, Clear: texts(in.Clear)}
	var err error
	if c.AddedOn, err = t.dateOrToday(""); err != nil {
		return nil, savedTodoOut{}, err
	}
	if c.DueOn, err = anyDate(in.DueDate); err != nil {
		return nil, savedTodoOut{}, err
	}
	switch {
	case deref(in.Done):
		on, err := t.dateOrToday(in.DoneOn)
		if err != nil {
			return nil, savedTodoOut{}, err
		}
		c.DoneOn = &on
	case in.DoneOn != "":
		return nil, savedTodoOut{}, errors.New("done_on needs done")
	case in.Done != nil:
		c.Clear = append(c.Clear, "done")
	}
	saved, err := t.store.SaveTodo(ctx, c)
	if err != nil {
		return nil, savedTodoOut{}, err
	}
	l, err := t.readLogbook(ctx, nil, nil)
	if err != nil {
		return nil, savedTodoOut{}, err
	}
	return nil, savedTodoOut{todoOut: l.todo(saved, nil)}, nil
}
