package server

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

type measureIn struct {
	What  string   `json:"what" jsonschema:"what was measured or set, always worded the same way, such as chain wear, rear pad, sag or saddle height"`
	Value *float64 `json:"value,omitempty" jsonschema:"required unless remove"`
	Unit  string   `json:"unit,omitempty" jsonschema:"such as %, mm, bar or clicks"`
}

type saveMeasurementsIn struct {
	Bike         string      `json:"bike,omitempty" jsonschema:"the bike's name in the log; only needed without part_id"`
	PartID       int64       `json:"part_id,omitempty" jsonschema:"the part that was measured, from list_parts"`
	PartType     string      `json:"part_type,omitempty" jsonschema:"instead of part_id, for the part of this type now on the bike, such as Chain"`
	Date         string      `json:"date,omitempty" jsonschema:"YYYY-MM-DD; today if omitted"`
	Measurements []measureIn `json:"measurements" jsonschema:"one value for each name; if it was measured in several places, the worst"`
	Remove       bool        `json:"remove,omitempty" jsonschema:"true deletes the ones of that day with these names"`
}

type measuredOut struct {
	What      string  `json:"what"`
	Value     float64 `json:"value"`
	Unit      string  `json:"unit,omitempty"`
	Date      string  `json:"date"`
	Bike      string  `json:"bike,omitempty"`
	Part      string  `json:"part,omitempty"`
	PartID    int64   `json:"part_id,omitempty"`
	ServiceID int64   `json:"service_id,omitempty" jsonschema:"measured in this service; correct it with update_service"`
}

func toMeasuredOut(m maintenance.Measured) measuredOut {
	return measuredOut{m.What, m.Value, m.Unit, m.On.Format(maintenance.DateLayout), m.Bike, m.Part, deref(m.PartID), m.ServiceID}
}

type saveMeasurementsOut struct {
	Saved   []measuredOut `json:"saved" jsonschema:"or, with remove, what was deleted"`
	Due     []dueOut      `json:"due,omitempty" jsonschema:"how the jobs stand that have a limit for this; tell the user"`
	Similar []string      `json:"similar,omitempty" jsonschema:"names used before that are almost the same; if one means the same, save it under that name and remove this one, or the series is split"`
}

func (t *tools) saveMeasurements(ctx context.Context, _ *mcp.CallToolRequest, in saveMeasurementsIn) (*mcp.CallToolResult, saveMeasurementsOut, error) {
	out := saveMeasurementsOut{Saved: []measuredOut{}}
	on, err := t.dateOrToday(in.Date)
	if err != nil {
		return nil, out, err
	}
	c := store.MeasureChange{Bike: in.Bike, PartID: in.PartID, PartType: in.PartType, On: on, Remove: in.Remove}
	for _, m := range in.Measurements {
		if m.Value == nil && !in.Remove {
			return nil, out, fmt.Errorf("%s needs a value", m.What)
		}
		c.List = append(c.List, maintenance.Measurement{What: m.What, Value: deref(m.Value), Unit: m.Unit})
	}
	saved, err := t.store.SaveMeasurements(ctx, c)
	if err != nil {
		return nil, out, err
	}
	l, err := t.readLogbook(ctx, nil, nil)
	if err != nil {
		return nil, out, err
	}
	var names []string // used before
	for _, m := range l.measured {
		if !slices.ContainsFunc(saved, func(s maintenance.Measured) bool { return s.ID == m.ID }) {
			names = append(names, m.What)
		}
	}
	for _, m := range saved {
		out.Saved = append(out.Saved, toMeasuredOut(m))
		if in.Remove || slices.ContainsFunc(names, func(n string) bool { return key(n) == key(m.What) }) {
			continue
		}
		for _, name := range maintenance.SimilarNames(m.What, names) {
			if !slices.Contains(out.Similar, name) {
				out.Similar = append(out.Similar, name)
			}
		}
	}
	for _, j := range l.jobs {
		if j.Paused || l.retired[j.Bike] || !slices.ContainsFunc(saved, func(m maintenance.Measured) bool { return l.limits(j, m) }) {
			continue
		}
		out.Due = append(out.Due, l.due(j, nil))
	}
	return nil, out, nil
}

// limits says if a job has a limit for a measurement on its bike or part.
func (l *logbook) limits(j maintenance.Job, m maintenance.Measured) bool {
	if j.Measure == "" || key(j.Measure) != key(m.What) {
		return false
	}
	if m.PartID == nil {
		return m.Bike == j.Bike
	}
	if j.PartType == "" {
		return m.Bike == j.Bike
	}
	part, ok := l.followed(j)
	return ok && part.ID == *m.PartID
}

// latestOf picks the last value of each thing measured on a bike and on the parts
// that are on it now, newest first.
func latestOf(all []maintenance.Measured, bike string, parts []bikePartOut) []measuredOut {
	var out []measuredOut
	for _, m := range slices.Backward(all) {
		on := m.PartID == nil && m.Bike == bike ||
			m.PartID != nil && slices.ContainsFunc(parts, func(p bikePartOut) bool { return p.ID == *m.PartID })
		if on && !slices.ContainsFunc(out, func(o measuredOut) bool { return key(o.What) == key(m.What) && o.PartID == deref(m.PartID) }) {
			out = append(out, toMeasuredOut(m))
		}
	}
	return out
}

// measurementsAbout picks a series of measurements, newest first.
func (t *tools) measurementsAbout(ctx context.Context, in historyIn, jobs []maintenance.Job) ([]measuredOut, error) {
	all, err := t.store.Measurements(ctx)
	if err != nil {
		return nil, err
	}
	ofJob := func(what string) bool { // the limit of a job says what is measured for it
		return slices.ContainsFunc(jobs, func(j maintenance.Job) bool {
			return key(j.Name) == key(in.Job) && key(j.Measure) == key(what) && (key(in.Bike) == "" || key(j.Bike) == key(in.Bike))
		})
	}
	var out []measuredOut
	for _, m := range slices.Backward(all) {
		if (key(in.Bike) == "" || key(m.Bike) == key(in.Bike)) && (in.PartID == 0 || deref(m.PartID) == in.PartID) &&
			(strings.TrimSpace(in.Job) == "" || m.About(in.Job) || ofJob(m.What)) {
			out = append(out, toMeasuredOut(m))
		}
	}
	return out, nil
}
