package server

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

type saveEntryIn struct {
	ID         int64        `json:"id,omitempty" jsonschema:"to change one: its id"`
	Kind       *entryKind   `json:"kind,omitempty" jsonschema:"a crash also opens to-dos to check the bike and the helmet; note if omitted"`
	What       *string      `json:"what,omitempty" jsonschema:"what happened, in the user's words; required for a new one"`
	Date       string       `json:"date,omitempty" jsonschema:"day it happened, YYYY-MM-DD; required for a new one"`
	Bike       *string      `json:"bike,omitempty" jsonschema:"the bike's name in the log; omit for something like a helmet"`
	PartID     *int64       `json:"part_id,omitempty" jsonschema:"the part it is about, from list_parts"`
	OdometerKm *float64     `json:"odometer_km,omitempty" jsonschema:"total km on the bike that day, if known"`
	Cost       *float64     `json:"cost,omitempty" jsonschema:"what it cost; not the price of a part or bike, which has its own field"`
	Link       *string      `json:"link,omitempty" jsonschema:"where a receipt, photo or document is, such as a web address or a folder"`
	Clear      []clearEntry `json:"clear,omitempty" jsonschema:"fields to empty"`
	Remove     bool         `json:"remove,omitempty" jsonschema:"true deletes an entry made by mistake, with the to-dos it opened"`
}

// noteOut is an entry that the rider wrote. entryOut is a line of the diary,
// which has the services, parts and rides too.
type noteOut struct {
	ID         int64    `json:"id"`
	Date       string   `json:"date"`
	Kind       string   `json:"kind"`
	What       string   `json:"what"`
	Bike       string   `json:"bike,omitempty"`
	Part       string   `json:"part,omitempty"`
	PartID     int64    `json:"part_id,omitempty"`
	OdometerKm *float64 `json:"odometer_km,omitempty"`
	Cost       *float64 `json:"cost,omitempty"`
	Link       string   `json:"link,omitempty"`
}

func toNoteOut(e maintenance.Entry) noteOut {
	return noteOut{e.ID, e.On.Format(maintenance.DateLayout), e.Kind, e.What, e.Bike, e.Part, deref(e.PartID), e.OdometerKm, e.Cost, e.Link}
}

type savedEntryOut struct {
	Entry    noteOut   `json:"entry"`
	Todos    []todoOut `json:"todos,omitempty" jsonschema:"open checks that this entry called for; tell the user, and close each with save_todo"`
	Removed  bool      `json:"removed,omitempty"`
	Warnings []string  `json:"warnings,omitempty" jsonschema:"ask the user about these"`
}

func (t *tools) saveEntry(ctx context.Context, _ *mcp.CallToolRequest, in saveEntryIn) (*mcp.CallToolResult, savedEntryOut, error) {
	if in.Remove {
		if !reflect.DeepEqual(in, saveEntryIn{ID: in.ID, Remove: true}) {
			return nil, savedEntryOut{}, errors.New("to remove an entry, give only id")
		}
		gone, err := t.store.RemoveEntry(ctx, in.ID)
		return nil, savedEntryOut{Entry: toNoteOut(gone), Removed: err == nil}, err
	}
	if in.ID == 0 && in.Date == "" {
		return nil, savedEntryOut{}, errors.New("give the date it happened")
	}
	on, err := t.optionalDate(in.Date)
	if err != nil {
		return nil, savedEntryOut{}, err
	}
	e, err := t.store.SaveEntry(ctx, store.EntryChange{ID: in.ID, Bike: in.Bike, Kind: (*string)(in.Kind), What: in.What, PartID: in.PartID, On: on,
		OdometerKm: in.OdometerKm, Cost: in.Cost, Link: in.Link, Clear: texts(in.Clear)})
	if err != nil {
		return nil, savedEntryOut{}, err
	}
	out := savedEntryOut{Entry: toNoteOut(e)}
	l, err := t.readLogbook(ctx, nil, nil)
	if err != nil {
		return nil, out, err
	}
	for _, x := range l.openTodos(nil) {
		if x.EntryID == e.ID {
			out.Todos = append(out.Todos, x)
		}
	}
	if doubt := e.Doubt(l.parts); doubt != "" {
		out.Warnings = append(out.Warnings, doubt)
	}
	return nil, out, nil
}

// entriesAbout picks what the rider wrote about a bike, a part or a subject.
func (t *tools) entriesAbout(ctx context.Context, in historyIn) ([]noteOut, error) {
	entries, err := t.store.Entries(ctx)
	if err != nil {
		return nil, err
	}
	var out []noteOut
	for _, e := range entries {
		if (key(in.Bike) == "" || key(e.Bike) == key(in.Bike)) && (in.PartID == 0 || deref(e.PartID) == in.PartID) && (key(in.Job) == "" || e.About(in.Job)) {
			out = append(out, toNoteOut(e))
		}
	}
	return slices.Clip(out), nil
}
