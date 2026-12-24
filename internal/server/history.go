package server

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

type historyIn struct {
	Bike   string `json:"bike,omitempty" jsonschema:"only this bike"`
	Job    string `json:"job,omitempty" jsonschema:"only this: a job, one-off work such as true rear wheel, a type of part such as chain or tyres to see when it was changed, what a diary entry is about, such as crash or helmet, or a measurement such as chain wear"`
	PartID int64  `json:"part_id,omitempty" jsonschema:"only this part"`
	Limit  int    `json:"limit,omitempty" jsonschema:"how many to return, newest first; 50 if omitted, 500 at most"`
}

type recapOut struct {
	Bike        string   `json:"bike"`
	What        string   `json:"what"`
	Part        string   `json:"part,omitempty"`
	Times       int      `json:"times"`
	Last        string   `json:"last"`
	DaysSince   int      `json:"days_since"`
	KmSince     *float64 `json:"km_since,omitempty"`
	AsOf        string   `json:"as_of,omitempty" jsonschema:"km_since is from this day, not from today"`
	AverageDays int      `json:"average_days,omitempty" jsonschema:"from one time to the next"`
	AverageKm   *float64 `json:"average_km,omitempty" jsonschema:"from one time to the next"`
}

type partChangeOut struct {
	PartID    int64    `json:"part_id"`
	Part      string   `json:"part"`
	Type      string   `json:"type"`
	Bike      string   `json:"bike"`
	FittedOn  string   `json:"fitted_on,omitempty" jsonschema:"missing if unknown"`
	RemovedOn string   `json:"removed_on,omitempty"`
	OnNow     bool     `json:"on_now,omitempty" jsonschema:"it is still on the bike"`
	Km        *float64 `json:"km,omitempty" jsonschema:"km on this bike in that time"`
	AsOf      string   `json:"as_of,omitempty" jsonschema:"the km are from this day, not from today"`
	Days      *int     `json:"days,omitempty"`
	Reason    string   `json:"reason,omitempty" jsonschema:"why it came off"`
}

type historyOut struct {
	Services     []serviceOut    `json:"services"`
	More         int             `json:"more,omitempty" jsonschema:"how many older services were left out"`
	Summary      []recapOut      `json:"summary,omitempty" jsonschema:"when it was last done and how long it lasts, over the whole log; top-ups not counted"`
	PartChanges  []partChangeOut `json:"part_changes,omitempty" jsonschema:"for a type of part: each one that was on, newest first"`
	Entries      []noteOut       `json:"entries,omitempty" jsonschema:"what the user noted in the diary about it, such as a crash or a purchase, newest first"`
	Measurements []measuredOut   `json:"measurements,omitempty" jsonschema:"the values of a measurement, newest first"`
	Note         string          `json:"note,omitempty"`
}

func (t *tools) history(ctx context.Context, _ *mcp.CallToolRequest, in historyIn) (*mcp.CallToolResult, historyOut, error) {
	out := historyOut{Services: []serviceOut{}}
	limit := 50
	if in.Limit > 0 {
		limit = min(in.Limit, 500)
	}
	name := strings.TrimSpace(in.Job)
	jobs, err := t.store.Jobs(ctx)
	if err != nil {
		return nil, out, err
	}
	filter := store.VisitFilter{Bike: in.Bike, PartID: in.PartID}
	isJob := slices.ContainsFunc(jobs, func(j maintenance.Job) bool {
		return key(j.Name) == key(name) && (key(in.Bike) == "" || key(j.Bike) == key(in.Bike))
	})
	if isJob {
		filter.Job = name
	}
	visits, err := t.store.History(ctx, filter)
	if err != nil {
		return nil, out, err
	}
	bikes, err := t.store.Bikes(ctx)
	if err != nil {
		return nil, out, err
	}
	known, err := t.known(ctx, nil, bikes)
	if err != nil {
		return nil, out, err
	}
	if out.Entries, err = t.entriesAbout(ctx, in); err != nil {
		return nil, out, err
	}
	out.Entries = out.Entries[:min(limit, len(out.Entries))]
	if name != "" || in.PartID != 0 {
		if out.Measurements, err = t.measurementsAbout(ctx, in, jobs); err != nil {
			return nil, out, err
		}
		out.Measurements = out.Measurements[:min(limit, len(out.Measurements))]
	}
	pick := func(w maintenance.Work) bool { return key(w.Job) == key(name) }
	parts, err := t.store.Parts(ctx)
	if err != nil {
		return nil, out, err
	}
	meant, noType := maintenance.PartsLike(parts, name) // noType: this is no kind of part
	if noType == nil {
		out.PartChanges = t.partChanges(meant, in, known)
		out.PartChanges = out.PartChanges[:min(limit, len(out.PartChanges))]
	}
	if name != "" && !isJob {
		all := visits
		similar := similarJobs(name, in.Bike, jobs)
		pick = func(w maintenance.Work) bool {
			return w.Titled(name) || (noType != nil && slices.Contains(similar, w.Job))
		}
		visits = slices.DeleteFunc(slices.Clone(all), func(v maintenance.Visit) bool { return !slices.ContainsFunc(v.Work, pick) })
		var notes []string
		switch {
		case noType != nil && len(similar) > 0:
			notes = append(notes, fmt.Sprintf("no job is called %q; this is for: %s", name, strings.Join(similar, ", ")))
		case noType != nil && len(visits) == 0 && len(out.Entries)+len(out.Measurements) == 0:
			return nil, out, nothingCalled(name, in.Bike, jobs, all)
		case noType == nil && len(out.PartChanges) == 0:
			notes = append(notes, fmt.Sprintf("no %s was ever recorded here", strings.ToLower(name)))
		}
		if noType == nil && len(similar) > 0 {
			notes = append(notes, "jobs with a similar name, which can be asked for too: "+strings.Join(similar, ", "))
		}
		out.Note = strings.Join(notes, "; ")
	}
	if isJob && len(visits) == 0 {
		out.Note = fmt.Sprintf("the job %q exists, but was never logged here", name)
	}
	if name != "" {
		out.Summary = t.recaps(visits, pick, parts, known)
	}
	if len(visits) > limit {
		out.More, visits = len(visits)-limit, visits[:limit]
	}
	for _, v := range visits {
		out.Services = append(out.Services, toServiceOut(v))
	}
	return nil, out, nil
}

func similarJobs(name, bike string, jobs []maintenance.Job) []string {
	var names []string
	for _, j := range jobs {
		if key(bike) == "" || key(j.Bike) == key(bike) {
			names = append(names, j.Name)
		}
	}
	return maintenance.SimilarNames(name, names)
}

// nothingCalled refuses a name that nothing has: an empty answer would look as if
// the work was never done.
func nothingCalled(name, bike string, jobs []maintenance.Job, visits []maintenance.Visit) error {
	var names, titles []string
	for _, j := range jobs {
		if key(bike) == "" || key(j.Bike) == key(bike) {
			names = append(names, j.Name)
		}
	}
	slices.Sort(names)
	for _, v := range visits {
		for _, w := range v.Work {
			if w.Title != "" && len(titles) < 30 && !slices.Contains(titles, w.Title) {
				titles = append(titles, w.Title)
			}
		}
	}
	list := func(s []string) string { return cmp.Or(strings.Join(s, ", "), "none") }
	return fmt.Errorf("nothing called %q: %w; jobs: %s; latest one-off work: %s; or give a type of part, such as Chain or Front Tire",
		name, store.ErrNotFound, list(slices.Compact(names)), list(titles))
}

func (t *tools) recaps(visits []maintenance.Visit, pick func(maintenance.Work) bool, parts []maintenance.Part, known knownOdometers) []recapOut {
	var out []recapOut
	for _, r := range maintenance.Recaps(visits, pick) {
		o := recapOut{Bike: r.Bike, What: r.What, Part: r.Part, Times: r.Times, Last: dateString(&r.Last),
			DaysSince: maintenance.DaysBetween(r.Last, t.now()), AverageDays: r.AverageDays}
		if r.AverageKm != nil {
			o.AverageKm = round(*r.AverageKm)
		}
		now, on := known.all.Get(r.Bike), []string{r.Bike}
		if i := slices.IndexFunc(parts, func(p maintenance.Part) bool { return p.ID == r.PartID }); i >= 0 {
			now, on = nil, bikesNow(parts[i])
			if km, err := parts[i].Km(known.all); err == nil {
				now = &km
			}
		}
		if now != nil && r.LastKm != nil && len(known.doubtsOf(on...)) == 0 {
			if km, ok := maintenance.Distance(*r.LastKm, *now); ok {
				o.KmSince, o.AsOf = round(km), asOf(known.oldOf(on...))
			}
		}
		out = append(out, o)
	}
	return out
}

// partChanges lists each stretch of some parts on a bike.
func (t *tools) partChanges(parts []maintenance.Part, in historyIn, known knownOdometers) []partChangeOut {
	today := t.now()
	var out []partChangeOut
	for _, p := range parts {
		if in.PartID != 0 && p.ID != in.PartID {
			continue
		}
		for _, u := range p.Uses {
			if u.Borrowed || (key(in.Bike) != "" && key(u.Bike) != key(in.Bike)) {
				continue
			}
			then := p.As(u) // asked for the front, a tyre counts only while it was there
			then.Uses = nil
			if like, err := maintenance.PartsLike([]maintenance.Part{then}, in.Job); err == nil && len(like) == 0 {
				continue
			}
			o := partChangeOut{PartID: p.ID, Part: then.Label(), Type: then.Type, Bike: u.Bike, FittedOn: dateString(u.FittedOn),
				RemovedOn: dateString(u.RemovedOn), OnNow: u.DistanceKm == nil, Days: u.Days(today), Reason: u.Reason}
			if u.DistanceKm != nil {
				o.Km = round(*u.DistanceKm)
			} else if now := known.all.Get(u.Bike); now != nil {
				if km, ok := maintenance.Distance(*u.FittedKm, *now); ok {
					o.Km, o.AsOf = round(km), asOf(known.oldOf(u.Bike))
				}
			}
			out = append(out, o)
		}
	}
	// Newest first: by the day it went on or, if nobody knows, the day it came off.
	day := func(c partChangeOut) string { return cmp.Or(c.FittedOn, c.RemovedOn) }
	slices.SortStableFunc(out, func(a, b partChangeOut) int {
		if a.OnNow != b.OnNow && (day(a) == "" || day(b) == "") {
			return map[bool]int{true: -1, false: 1}[a.OnNow]
		}
		return strings.Compare(day(b), day(a))
	})
	return out
}

// daysOf is how long a part was in use up to a day, or nil if that is unknown.
func daysOf(p maintenance.Part, today time.Time) *int {
	if days, ok := p.Days(today); ok {
		return &days
	}
	return nil
}
