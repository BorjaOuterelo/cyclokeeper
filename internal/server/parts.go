package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

// readOdometers indexes readings by bike, refusing bikes that do not exist.
func readOdometers(in []odometerIn, bikes []string) (maintenance.Odometers, error) {
	out := maintenance.Odometers{}
	for _, o := range in {
		if !slices.ContainsFunc(bikes, func(b string) bool { return key(b) == key(o.Bike) }) {
			return nil, fmt.Errorf("bike %q: %w; known bikes: %s", o.Bike, store.ErrNotFound, strings.Join(bikes, ", "))
		}
		out.Set(o.Bike, o.Km)
	}
	return out, nil
}

type partJob struct {
	partID int64
	job    string
}

// lastPartServices finds the latest service of each job on each part. Jobs match
// by name, so a chain keeps its record when it moves to another bike.
func (t *tools) lastPartServices(ctx context.Context) (map[partJob]maintenance.PartService, error) {
	services, err := t.store.PartServices(ctx)
	out := map[partJob]maintenance.PartService{}
	for _, v := range services { // oldest first, so the latest stays
		out[partJob{*v.PartID, key(v.Job)}] = maintenance.PartService{DoneOn: v.DoneOn, PartKm: *v.PartKm}
	}
	return out, err
}

func partJobDue(j maintenance.Job, parts []maintenance.Part, last map[partJob]maintenance.PartService, odometers maintenance.Odometers, today time.Time) dueOut {
	d := dueOut{Bike: j.Bike, Job: j.Name, Notes: j.Notes}
	i := slices.IndexFunc(parts, func(p maintenance.Part) bool {
		u, fitted := p.Fitted()
		return fitted && u.Bike == j.Bike && p.Type == j.PartType
	})
	if i < 0 {
		d.Status = string(maintenance.NeedsReading)
		d.Missing = []string{fmt.Sprintf("no %s is recorded on %s; use fit_part", strings.ToLower(j.PartType), j.Bike)}
		return d
	}
	d.Part = parts[i].Label()
	var service *maintenance.PartService
	if v, ok := last[partJob{parts[i].ID, key(j.Name)}]; ok {
		service = &v
		d.LastDone = v.DoneOn.Format(maintenance.DateLayout)
	}
	r := maintenance.EvaluatePart(j, parts[i], service, odometers, today)
	d.Status, d.Usage, d.Missing = string(r.Status), r.Usage, r.Missing
	return d
}

// replacementsDue lists fitted parts that have a replacement distance.
func replacementsDue(parts []maintenance.Part, odometers maintenance.Odometers, today time.Time) []dueOut {
	var out []dueOut
	for _, p := range parts {
		u, fitted := p.Fitted()
		if !fitted || p.ReplaceKm == 0 {
			continue
		}
		job := maintenance.Job{Bike: u.Bike, Name: "Replace " + strings.ToLower(p.Type), EveryKm: p.ReplaceKm}
		r := maintenance.EvaluatePart(job, p, nil, odometers, today)
		out = append(out, dueOut{Bike: u.Bike, Job: job.Name, Part: p.Label(), Status: string(r.Status), Usage: r.Usage, Missing: r.Missing, Notes: p.Notes})
	}
	return out
}

type useOut struct {
	Bike       string   `json:"bike"`
	OnTrainer  bool     `json:"on_trainer,omitempty" jsonschema:"km added by the trainer while the part stays on its bike"`
	FittedOn   string   `json:"fitted_on,omitempty"`
	FittedAtKm *float64 `json:"fitted_at_km,omitempty"`
	RemovedOn  string   `json:"removed_on,omitempty"`
	DistanceKm *float64 `json:"distance_km,omitempty"`
}

type partServiceOut struct {
	Job     string   `json:"job"`
	Times   int      `json:"times"`
	Last    string   `json:"last"`
	KmSince *float64 `json:"km_since,omitempty"`
}

type partOut struct {
	ID             int64            `json:"id"`
	Type           string           `json:"type"`
	Name           string           `json:"name,omitempty"`
	Brand          string           `json:"brand,omitempty"`
	Model          string           `json:"model,omitempty"`
	Where          string           `json:"where" jsonschema:"the bike it is on, shelf or retired"`
	TotalKm        *float64         `json:"total_km,omitempty" jsonschema:"missing if the odometer of its bike or trainer was not given"`
	ReplaceAfterKm float64          `json:"replace_after_km,omitempty"`
	WeightKg       float64          `json:"weight_kg,omitempty"`
	Notes          string           `json:"notes,omitempty"`
	Services       []partServiceOut `json:"services,omitempty"`
	Uses           []useOut         `json:"uses,omitempty"`
}

func toPartOut(p maintenance.Part, odometers maintenance.Odometers) partOut {
	out := partOut{ID: p.ID, Type: p.Type, Name: p.Name, Brand: p.Brand, Model: p.Model, Where: "shelf",
		ReplaceAfterKm: p.ReplaceKm, WeightKg: p.WeightKg, Notes: p.Notes}
	if u, fitted := p.Fitted(); fitted {
		out.Where = u.Bike
	} else if p.Retired {
		out.Where = "retired"
	}
	if km, err := p.Km(odometers); err == nil {
		out.TotalKm = round(km)
	}
	for _, u := range p.Uses {
		o := useOut{Bike: u.Bike, OnTrainer: u.Borrowed, FittedOn: dateString(u.FittedOn), RemovedOn: dateString(u.RemovedOn), FittedAtKm: u.FittedKm}
		if u.DistanceKm != nil {
			o.DistanceKm = round(*u.DistanceKm)
		}
		out.Uses = append(out.Uses, o)
	}
	return out
}

// round hides floating point dust such as 99.99999999999.
func round(km float64) *float64 {
	km = math.Round(km*10) / 10
	return &km
}

func dateString(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(maintenance.DateLayout)
}

type listPartsIn struct {
	Bike           string       `json:"bike,omitempty" jsonschema:"only parts that are or were on this bike"`
	Odometers      []odometerIn `json:"odometers,omitempty" jsonschema:"current total km of each bike, to work out the km of fitted parts"`
	IncludeRetired bool         `json:"include_retired,omitempty" jsonschema:"also list retired parts"`
}

type listPartsOut struct {
	Parts []partOut `json:"parts"`
}

func (t *tools) listParts(ctx context.Context, _ *mcp.CallToolRequest, in listPartsIn) (*mcp.CallToolResult, listPartsOut, error) {
	out := listPartsOut{Parts: []partOut{}}
	bikes, err := t.store.Bikes(ctx)
	if err != nil {
		return nil, out, err
	}
	odometers, err := readOdometers(in.Odometers, bikes)
	if err != nil {
		return nil, out, err
	}
	if in.Bike != "" {
		if _, err := readOdometers([]odometerIn{{Bike: in.Bike}}, bikes); err != nil {
			return nil, out, err
		}
	}
	parts, err := t.store.Parts(ctx)
	if err != nil {
		return nil, out, err
	}
	services, err := t.store.PartServices(ctx)
	if err != nil {
		return nil, out, err
	}
	for _, p := range parts {
		if p.Retired && !in.IncludeRetired {
			continue
		}
		if in.Bike != "" && !slices.ContainsFunc(p.Uses, func(u maintenance.Use) bool { return key(u.Bike) == key(in.Bike) }) {
			continue
		}
		o := toPartOut(p, odometers)
		o.Services = summarise(services, p.ID, o.TotalKm)
		out.Parts = append(out.Parts, o)
	}
	return nil, out, nil
}

// summarise counts each job done on a part. services must be oldest first.
func summarise(services []maintenance.Service, partID int64, totalKm *float64) []partServiceOut {
	var out []partServiceOut
	for _, v := range services {
		if *v.PartID != partID {
			continue
		}
		i := slices.IndexFunc(out, func(o partServiceOut) bool { return key(o.Job) == key(v.Job) })
		if i < 0 {
			i = len(out)
			out = append(out, partServiceOut{Job: v.Job})
		}
		out[i].Times++
		out[i].Last = v.DoneOn.Format(maintenance.DateLayout)
		if totalKm != nil {
			out[i].KmSince = round(*totalKm - *v.PartKm)
		}
	}
	return out
}

type partDetails struct {
	Name           *string  `json:"name,omitempty" jsonschema:"the user's own label, such as Chain 2; needed only to tell similar parts apart"`
	Brand          *string  `json:"brand,omitempty"`
	Model          *string  `json:"model,omitempty"`
	Notes          *string  `json:"notes,omitempty"`
	WeightKg       *float64 `json:"weight_kg,omitempty"`
	ReplaceAfterKm *float64 `json:"replace_after_km,omitempty" jsonschema:"remind to replace it after this many km; 0 for never"`
}

func (d partDetails) change() store.PartChange {
	return store.PartChange{Name: d.Name, Brand: d.Brand, Model: d.Model, Notes: d.Notes, WeightKg: d.WeightKg, ReplaceKm: d.ReplaceAfterKm}
}

type fitPartIn struct {
	Bike         string   `json:"bike" jsonschema:"bike name from list_jobs"`
	OdometerKm   float64  `json:"odometer_km" jsonschema:"total km on the bike when the part was fitted; 0 if it came with the bike"`
	TrainerKm    *float64 `json:"trainer_odometer_km,omitempty" jsonschema:"total km on the bike's trainer at that moment; required if list_jobs shows a trainer for the bike and the part works on it"`
	PartID       int64    `json:"part_id,omitempty" jsonschema:"a shelved part from list_parts; omit for a new part"`
	Type         string   `json:"type,omitempty" jsonschema:"for a new part, such as Chain, Cassette, Front Tire or Rear Brake Pads"`
	Date         string   `json:"date,omitempty" jsonschema:"day it was fitted, YYYY-MM-DD; today if omitted"`
	DateUnknown  bool     `json:"date_unknown,omitempty" jsonschema:"true if it was there from the beginning or nobody knows"`
	KeepPrevious bool     `json:"keep_previous,omitempty" jsonschema:"true to shelve the part it replaces for later use; otherwise that part is retired"`
	partDetails
}

type fitPartOut struct {
	Fitted   partOut  `json:"fitted"`
	Replaced *partOut `json:"replaced,omitempty"`
}

func (t *tools) fitPart(ctx context.Context, _ *mcp.CallToolRequest, in fitPartIn) (*mcp.CallToolResult, fitPartOut, error) {
	f := store.Fit{Part: store.PartRef{ID: in.PartID, Type: in.Type, PartChange: in.change()},
		Bike: in.Bike, OdometerKm: in.OdometerKm, TrainerKm: in.TrainerKm, KeepPrevious: in.KeepPrevious}
	if in.DateUnknown {
		if in.Date != "" {
			return nil, fitPartOut{}, errors.New("give date or date_unknown, not both")
		}
	} else {
		on, err := t.dateOrToday(in.Date)
		if err != nil {
			return nil, fitPartOut{}, err
		}
		f.On = &on
	}
	p, old, err := t.store.FitPart(ctx, f)
	if err != nil {
		return nil, fitPartOut{}, err
	}
	now, err := p.At(in.OdometerKm, in.TrainerKm)
	if err != nil {
		return nil, fitPartOut{}, err
	}
	out := fitPartOut{Fitted: toPartOut(p, now)}
	if old != nil {
		o := toPartOut(*old, nil)
		out.Replaced = &o
	}
	return nil, out, nil
}

type removePartIn struct {
	PartID     int64    `json:"part_id" jsonschema:"id from list_parts"`
	OdometerKm float64  `json:"odometer_km" jsonschema:"total km on the bike when it came off"`
	TrainerKm  *float64 `json:"trainer_odometer_km,omitempty" jsonschema:"total km on the bike's trainer at that moment; required if list_jobs shows a trainer for the bike and the part works on it"`
	Date       string   `json:"date,omitempty" jsonschema:"day it came off, YYYY-MM-DD; today if omitted"`
	Keep       bool     `json:"keep,omitempty" jsonschema:"true to shelve it for later use; otherwise it is retired"`
}

func (t *tools) removePart(ctx context.Context, _ *mcp.CallToolRequest, in removePartIn) (*mcp.CallToolResult, partOut, error) {
	on, err := t.dateOrToday(in.Date)
	if err != nil {
		return nil, partOut{}, err
	}
	p, err := t.store.RemovePart(ctx, in.PartID, on, in.OdometerKm, in.TrainerKm, !in.Keep)
	return nil, toPartOut(p, nil), err
}

type addPastPartIn struct {
	Bike       string  `json:"bike" jsonschema:"bike name from list_jobs"`
	DistanceKm float64 `json:"distance_km" jsonschema:"km it did in this stretch"`
	PartID     int64   `json:"part_id,omitempty" jsonschema:"a part already listed; omit to create one"`
	Type       string  `json:"type,omitempty" jsonschema:"for a new part, such as Chain or Front Tire"`
	FittedOn   string  `json:"fitted_on,omitempty" jsonschema:"YYYY-MM-DD; omit if unknown"`
	RemovedOn  string  `json:"removed_on,omitempty" jsonschema:"YYYY-MM-DD; omit if unknown"`
	Keep       bool    `json:"keep,omitempty" jsonschema:"true if it is on the shelf for later use; otherwise a new part is marked retired"`
	partDetails
}

func (t *tools) addPastPart(ctx context.Context, _ *mcp.CallToolRequest, in addPastPartIn) (*mcp.CallToolResult, partOut, error) {
	u := store.PastUse{Part: store.PartRef{ID: in.PartID, Type: in.Type, PartChange: in.change()}, Bike: in.Bike, DistanceKm: in.DistanceKm}
	if in.PartID == 0 {
		retired := !in.Keep
		u.Part.Retired = &retired
	}
	for s, dst := range map[*string]**time.Time{&in.FittedOn: &u.FittedOn, &in.RemovedOn: &u.RemovedOn} {
		if *s == "" {
			continue
		}
		on, err := t.dateOrToday(*s)
		if err != nil {
			return nil, partOut{}, err
		}
		*dst = &on
	}
	p, err := t.store.AddPastUse(ctx, u)
	return nil, toPartOut(p, nil), err
}

type updatePartIn struct {
	PartID  int64 `json:"part_id" jsonschema:"id from list_parts"`
	Retired *bool `json:"retired,omitempty" jsonschema:"true if a shelved part will not be used again"`
	partDetails
}

func (t *tools) updatePart(ctx context.Context, _ *mcp.CallToolRequest, in updatePartIn) (*mcp.CallToolResult, partOut, error) {
	c := in.change()
	c.Retired = in.Retired
	p, err := t.store.UpdatePart(ctx, in.PartID, c)
	return nil, toPartOut(p, nil), err
}

type deletePartIn struct {
	PartID int64 `json:"part_id" jsonschema:"id from list_parts"`
}

type deletePartOut struct {
	Deleted partOut `json:"deleted"`
}

func (t *tools) deletePart(ctx context.Context, _ *mcp.CallToolRequest, in deletePartIn) (*mcp.CallToolResult, deletePartOut, error) {
	p, err := t.store.DeletePart(ctx, in.PartID)
	return nil, deletePartOut{Deleted: toPartOut(p, nil)}, err
}

type setTrainerIn struct {
	Trainer    string  `json:"trainer" jsonschema:"the trainer, by its bike name from list_jobs"`
	Bike       string  `json:"bike,omitempty" jsonschema:"the bike used on it; omit to end it"`
	OdometerKm float64 `json:"trainer_odometer_km" jsonschema:"total km on the trainer on that day"`
	Date       string  `json:"date,omitempty" jsonschema:"day this starts or ends, YYYY-MM-DD; today if omitted"`
}

func (t *tools) setTrainer(ctx context.Context, _ *mcp.CallToolRequest, in setTrainerIn) (*mcp.CallToolResult, listJobsOut, error) {
	on, err := t.dateOrToday(in.Date)
	if err != nil {
		return nil, listJobsOut{}, err
	}
	if err := t.store.SetTrainer(ctx, in.Trainer, in.Bike, on, in.OdometerKm); err != nil {
		return nil, listJobsOut{}, err
	}
	return t.listJobs(ctx, nil, empty{})
}
