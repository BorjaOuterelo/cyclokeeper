// Package server exposes the maintenance log to AI assistants over MCP.
package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

// instructions reach the assistant when it connects. Some clients cut them at
// maxInstructions, or read only the first 512 characters with care, so the
// details are in the guides.
const instructions = `Cyclokeeper is the diary of the user's bikes: what each is like, its parts and their km, the services done, and which recurring jobs are due (sealant, brakes, chain, suspension and so on). It works out what is due: report its answer and do not recalculate it. It fetches no rides itself: you bring the distances from the user's own ride source, whichever they use (such as Strava's MCP server, a bike computer's app or a file), or from the user.

This is the short version. Before the first task of a kind, call get_guide with its topic:
- services: logging work, workshop visits, top-ups, jobs never logged.
- parts: fitting, swapping, sharing, importing or merging parts, and trainers.
- wet_rides: rain, mud and how they count.
- wax: waxing, pots, additives, intervals and any advice about them.

Readings:
- Odometer: the bike's total distance, in km. Convert from metres if needed. For a past date, use the odometer as it was that day.
- Get today's yourself and save them with save_odometers before list_due or list_parts, which then use them. For a part used on two bikes, save both. Ask the user only if you have no ride source.
- An answer with as_of or last_known_km rests on an older reading: give its date.
- warnings about odometers mean that one of two is wrong: ask the user which, and correct it.
- Hours: the moving time of rides on that bike since the date list_due gives. Never estimate it.

About a bike: call show_bike and tell the user about the whole bike, not only its chain. Save details they mention, such as size or weight, with update_bike.

What is due:
- Call list_due. If a job comes back as needs_reading, get what "missing" asks for and call it again.
- First look at the rides since each chain was last waxed. If one may have been wet or muddy and list_rides does not say so or has it as wet_unknown, ask the user once whether the chain got wet, and save the answer with log_ride. If you cannot ask, say so and save nothing.
- Lead with what is due, then soon, then open advice. If a part is due, say whether a spare is ready. If a waxing job shows wet km, say to dry the chain and wax it again soon.

Logging:
- Call log_service once per occasion, with the odometer. Save what the user tells you, such as costs, products, measurements or how the chain sounded. Do not ask for all of it.
- A quick top-up is not the full job: set top_up.
- For a waxing, give the wax_id of the pot used, from list_waxes. When the wax changes or something is added to it, call save_wax and do not change the job.
- Fitting a part takes off the one it replaces. Waxing a chain does not make it a new part.
- For parts used on two bikes, give the odometer of both.
- If something was entered wrong, undo_last takes back the latest change. For older mistakes use update_service, update_part or correct_use. Say what was undone.

Use the exact bike and job names from list_jobs. Ask before creating a bike or job the user did not mention, or changing an interval.`

// Store is what the tools need from storage.
type Store interface {
	AddBike(ctx context.Context, name string) error
	Bikes(ctx context.Context) ([]store.Bike, error)
	UpdateBike(ctx context.Context, name string, c store.BikeChange) error
	Jobs(ctx context.Context) ([]maintenance.Job, error)
	SaveJob(ctx context.Context, c store.JobChange) (store.SavedJob, error)
	RemoveJob(ctx context.Context, bike, name string) error
	LogVisit(ctx context.Context, v maintenance.Visit, others maintenance.Odometers) (maintenance.Visit, error)
	UpdateVisit(ctx context.Context, id int64, c store.VisitChange) (maintenance.Visit, error)
	DeleteVisit(ctx context.Context, id int64) (maintenance.Visit, error)
	History(ctx context.Context, f store.VisitFilter) ([]maintenance.Visit, error)
	JobRecords(ctx context.Context) (map[int64]store.JobRecord, error)
	Parts(ctx context.Context) ([]maintenance.Part, error)
	PartWork(ctx context.Context) ([]store.PartWork, error)
	FitPart(ctx context.Context, f store.Fit) (maintenance.Part, *maintenance.Part, error)
	RemovePart(ctx context.Context, id int64, on time.Time, odometerKm float64, others maintenance.Odometers, retire bool, reason string) (maintenance.Part, error)
	FitSet(ctx context.Context, set, bike string, on time.Time, odometerKm float64, others maintenance.Odometers) (fitted, removed []maintenance.Part, err error)
	ImportParts(ctx context.Context, bike string, odometerKm float64, others maintenance.Odometers, list []store.ImportedPart) ([]maintenance.Part, error)
	UpdateUse(ctx context.Context, partID, useID int64, c store.UseChange) (maintenance.Part, error)
	AddPastUse(ctx context.Context, u store.PastUse) (maintenance.Part, error)
	UpdatePart(ctx context.Context, id int64, c store.PartChange) (maintenance.Part, error)
	MergeParts(ctx context.Context, into int64, others []int64, job string) (maintenance.Part, error)
	DeletePart(ctx context.Context, id int64) (maintenance.Part, error)
	Shares(ctx context.Context) ([]store.Share, error)
	ShareParts(ctx context.Context, bike, with string, types []string, on time.Time, withKm float64) error
	StopSharing(ctx context.Context, bike, with string, types []string, on time.Time, withKm float64) error
	SaveRide(ctx context.Context, id int64, r maintenance.Ride) (maintenance.Ride, error)
	Rides(ctx context.Context, bike string, since *time.Time) ([]maintenance.Ride, error)
	SaveWax(ctx context.Context, c store.WaxChange) (maintenance.Wax, error)
	Waxes(ctx context.Context) ([]maintenance.Wax, error)
	SaveOdometers(ctx context.Context, changes []store.OdometerChange) error
	Odometers(ctx context.Context, bike string, since *time.Time) ([]maintenance.Logged, error)
	KnownOdometers(ctx context.Context) ([]maintenance.Logged, error)
	ImportRides(ctx context.Context, rides []maintenance.Ride) (added, updated int, err error)
	UndoLast(ctx context.Context) (undone store.Change, previous *store.Change, err error)
	Ping(ctx context.Context) error
}

type tools struct {
	store Store
	now   func() time.Time
}

type jobOut struct {
	Bike       string   `json:"bike"`
	Job        string   `json:"job"`
	EveryKm    float64  `json:"every_km,omitempty"`
	EveryHours float64  `json:"every_hours,omitempty"`
	EveryDays  int      `json:"every_days,omitempty"`
	Notes      string   `json:"notes,omitempty"`
	Paused     bool     `json:"paused,omitempty"`
	PartType   string   `json:"part_type,omitempty"`
	TopUpKm    float64  `json:"top_up_km,omitempty"`
	WetFactor  float64  `json:"wet_factor,omitempty" jsonschema:"how many km each wet km counts for"`
	StartDate  string   `json:"start_date,omitempty"`
	StartKm    *float64 `json:"start_km,omitempty"`
}

func toJobOut(j maintenance.Job) jobOut {
	return jobOut{j.Bike, j.Name, j.EveryKm, j.EveryHours, j.EveryDays, j.Notes, j.Paused, j.PartType, j.TopUpKm, j.WetFactor, dateString(j.StartOn), j.StartKm}
}

type empty struct{}

type sharedOut struct {
	Bike  string   `json:"bike" jsonschema:"the bike the parts belong to"`
	With  string   `json:"with" jsonschema:"the bike that also uses them"`
	Types []string `json:"types"`
}

type listJobsOut struct {
	Bikes        []string    `json:"bikes"`
	RetiredBikes []string    `json:"retired_bikes,omitempty"`
	Shared       []sharedOut `json:"shared,omitempty"`
	Jobs         []jobOut    `json:"jobs"`
}

func (t *tools) listJobs(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, listJobsOut, error) {
	out := listJobsOut{Bikes: []string{}, Jobs: []jobOut{}}
	bikes, err := t.store.Bikes(ctx)
	if err != nil {
		return nil, out, err
	}
	jobs, err := t.store.Jobs(ctx)
	if err != nil {
		return nil, out, err
	}
	shares, err := t.store.Shares(ctx)
	if err != nil {
		return nil, out, err
	}
	for _, b := range bikes {
		if b.Retired {
			out.RetiredBikes = append(out.RetiredBikes, b.Name)
		} else {
			out.Bikes = append(out.Bikes, b.Name)
		}
	}
	for _, sh := range shares { // sorted by bike, then with
		if n := len(out.Shared); n == 0 || out.Shared[n-1].Bike != sh.Bike || out.Shared[n-1].With != sh.With {
			out.Shared = append(out.Shared, sharedOut{Bike: sh.Bike, With: sh.With})
		}
		last := &out.Shared[len(out.Shared)-1]
		last.Types = append(last.Types, sh.PartType)
	}
	for _, j := range jobs {
		if !slices.Contains(out.RetiredBikes, j.Bike) {
			out.Jobs = append(out.Jobs, toJobOut(j))
		}
	}
	return nil, out, nil
}

type odometerIn struct {
	Bike string  `json:"bike" jsonschema:"bike name from list_jobs"`
	Km   float64 `json:"km" jsonschema:"total distance on the bike, in km"`
}

type hoursIn struct {
	Bike  string  `json:"bike" jsonschema:"bike name from list_jobs"`
	Job   string  `json:"job" jsonschema:"job name from list_jobs"`
	Hours float64 `json:"hours" jsonschema:"riding hours on the bike since this job was last done"`
}

type listDueIn struct {
	Odometers []odometerIn `json:"odometers,omitempty" jsonschema:"current total km of a bike, if it is not saved with save_odometers"`
	Hours     []hoursIn    `json:"hours,omitempty" jsonschema:"riding hours, for jobs counted in hours"`
}

type dueOut struct {
	Bike     string   `json:"bike" jsonschema:"empty for the wax in a pot, which serves any bike"`
	Job      string   `json:"job"`
	Part     string   `json:"part,omitempty" jsonschema:"the part, or the pot of wax"`
	Status   string   `json:"status" jsonschema:"due, soon, needs_reading, never_logged or ok"`
	Usage    []string `json:"usage,omitempty"`
	AsOf     string   `json:"as_of,omitempty" jsonschema:"the km are from this day, not from today"`
	LastDone string   `json:"last_done,omitempty" jsonschema:"for a job never logged, where it counts from"`
	Missing  []string `json:"missing,omitempty"`
	Notes    string   `json:"notes,omitempty"`
	Spares   []string `json:"spares,omitempty" jsonschema:"parts on the shelf that could go on instead, and whether they are ready"`
}

type adviceOut struct {
	ServiceID int64  `json:"service_id" jsonschema:"when it is dealt with, call update_service with this id and advice_done"`
	Bike      string `json:"bike"`
	Date      string `json:"date"`
	Advice    string `json:"advice"`
}

type listDueOut struct {
	Today  string      `json:"today"`
	Jobs   []dueOut    `json:"jobs"`
	Advice []adviceOut `json:"advice,omitempty" jsonschema:"advice from past services, still open"`

	Warnings []string `json:"warnings,omitempty" jsonschema:"odometers in the log that contradict each other; tell the user and offer to correct the wrong one"`
}

func (t *tools) listDue(ctx context.Context, _ *mcp.CallToolRequest, in listDueIn) (*mcp.CallToolResult, listDueOut, error) {
	today := t.now()
	out := listDueOut{Today: today.Format(maintenance.DateLayout), Jobs: []dueOut{}}
	bikes, err := t.store.Bikes(ctx)
	if err != nil {
		return nil, out, err
	}
	jobs, err := t.store.Jobs(ctx)
	if err != nil {
		return nil, out, err
	}
	records, err := t.store.JobRecords(ctx)
	if err != nil {
		return nil, out, err
	}

	parts, err := t.store.Parts(ctx)
	if err != nil {
		return nil, out, err
	}
	partRecords, err := t.partRecords(ctx)
	if err != nil {
		return nil, out, err
	}
	rides, err := t.store.Rides(ctx, "", nil)
	if err != nil {
		return nil, out, err
	}
	advice, err := t.store.History(ctx, store.VisitFilter{OpenAdvice: true})
	if err != nil {
		return nil, out, err
	}
	waxes, err := t.store.Waxes(ctx)
	if err != nil {
		return nil, out, err
	}
	retired := map[string]bool{}
	for _, b := range bikes {
		retired[b.Name] = b.Retired
	}

	// A misspelt name must fail loudly, or a due job would go unnoticed.
	given, err := readOdometers(in.Odometers, bikes)
	if err != nil {
		return nil, out, err
	}
	known, err := t.known(ctx, given, bikes)
	if err != nil {
		return nil, out, err
	}
	hours := map[string]float64{}
	for _, h := range in.Hours {
		if !slices.ContainsFunc(jobs, func(j maintenance.Job) bool { return key(j.Bike, j.Name) == key(h.Bike, h.Job) }) {
			return nil, out, unknownJob(h, jobs, bikes)
		}
		if h.Hours < 0 {
			return nil, out, errors.New("hours cannot be negative")
		}
		hours[key(h.Bike, h.Job)] = h.Hours
	}

	for _, j := range jobs {
		if j.Paused || retired[j.Bike] {
			continue
		}
		if j.PartType != "" {
			out.Jobs = append(out.Jobs, partJobDue(j, parts, partRecords, rides, known, today))
			continue
		}
		reading := maintenance.Reading{OdometerKm: known.all.Get(j.Bike)}
		if h, ok := hours[key(j.Bike, j.Name)]; ok {
			reading.Hours = &h
		}
		d := dueOut{Bike: j.Bike, Job: j.Name, Notes: j.Notes}
		rec := records[j.ID]
		since := j.StartOn
		if rec.Last != nil {
			since = &rec.Last.DoneOn
		}
		reading.WetKm = maintenance.WetKm(rides, j.Bike, since, nil)
		if rec.TopUp != nil {
			reading.TopUpKm, reading.TopUpWetKm = rec.TopUp.OdometerKm, maintenance.WetKm(rides, j.Bike, since, &rec.TopUp.DoneOn)
		}
		if rec.Last != nil {
			d.LastDone = rec.Last.DoneOn.Format(maintenance.DateLayout)
		} else if j.StartOn != nil {
			d.LastDone = "never, counted from " + dateString(j.StartOn)
		}
		var old []maintenance.Logged
		var doubts []string
		if j.EveryKm > 0 {
			old = known.oldOf(j.Bike)
			d.AsOf = asOf(old)
			doubts = known.doubtsOf(j.Bike)
		}
		r := maintenance.Evaluate(j, rec.Last, reading, today).WithOld(old, today).WithDoubts(doubts)
		d.Status, d.Usage, d.Missing = string(r.Status), r.Usage, r.Missing
		out.Jobs = append(out.Jobs, d)
	}
	out.Jobs = append(out.Jobs, replacementsDue(parts, retired, known, today)...)
	out.Jobs = append(out.Jobs, waxChangesDue(waxes)...)
	out.Warnings = clashTexts(known.doubts)
	for _, v := range advice {
		out.Advice = append(out.Advice, adviceOut{v.ID, v.Bike, v.DoneOn.Format(maintenance.DateLayout), v.Advice})
	}
	slices.SortStableFunc(out.Jobs, func(a, b dueOut) int {
		return cmp.Compare(maintenance.Status(a.Status).Rank(), maintenance.Status(b.Status).Rank())
	})
	return nil, out, nil
}

func unknownJob(h hoursIn, jobs []maintenance.Job, bikes []store.Bike) error {
	if _, err := readOdometers([]odometerIn{{Bike: h.Bike}}, bikes); err != nil {
		return err
	}
	var names []string
	for _, j := range jobs {
		if key(j.Bike) == key(h.Bike) {
			names = append(names, j.Name)
		}
	}
	return fmt.Errorf("job %q: %w; jobs of %s: %s", h.Job, store.ErrNotFound, h.Bike, strings.Join(names, ", "))
}

func key(parts ...string) string {
	for i, p := range parts {
		parts[i] = strings.ToLower(strings.TrimSpace(p))
	}
	return strings.Join(parts, "\x00")
}

func (t *tools) dateOrToday(s string) (time.Time, error) {
	today := t.now().Format(maintenance.DateLayout)
	if s == "" {
		s = today
	}
	d, err := time.Parse(maintenance.DateLayout, s)
	if err != nil {
		return d, fmt.Errorf("date %q is not YYYY-MM-DD", s)
	}
	if s > today {
		return d, fmt.Errorf("date %s is in the future", s)
	}
	return d, nil
}

// optionalDate reads a date that may be left out.
func (t *tools) optionalDate(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	d, err := t.dateOrToday(s)
	return &d, err
}

type saveJobIn struct {
	Bike       string   `json:"bike" jsonschema:"an existing bike"`
	Job        string   `json:"job" jsonschema:"short name, such as Wax chain"`
	EveryKm    *float64 `json:"every_km,omitempty" jsonschema:"due after this many km; 0 removes it"`
	EveryHours *float64 `json:"every_hours,omitempty" jsonschema:"due after this many riding hours; 0 removes it"`
	EveryDays  *int     `json:"every_days,omitempty" jsonschema:"due after this many days; 0 removes it"`
	Notes      *string  `json:"notes,omitempty" jsonschema:"how to do it: products, pressures, limits"`
	Paused     *bool    `json:"paused,omitempty" jsonschema:"true stops reminders and keeps the history"`
	PartType   *string  `json:"part_type,omitempty" jsonschema:"make the job follow the part of this type on the bike, such as Chain, and count its km; empty string stops that"`
	TopUpKm    *float64 `json:"top_up_km,omitempty" jsonschema:"how many km a quick top-up is good for, such as wax from a bottle; 0 removes it"`
	WetFactor  *float64 `json:"wet_factor,omitempty" jsonschema:"count each km ridden wet as this many, such as 3 for waxing or 2 for brake pads; 0 removes it"`
	StartDate  string   `json:"start_date,omitempty" jsonschema:"YYYY-MM-DD; if nobody knows when it was last done, count from this day, such as when the bike was new"`
	StartKm    *float64 `json:"start_km,omitempty" jsonschema:"total km on the bike on start_date; needed if the job counts km"`
	NewName    *string  `json:"new_name,omitempty" jsonschema:"rename the job; one that follows a part is renamed on every bike, as parts take their record along by its name"`
	Clear      []string `json:"clear,omitempty" jsonschema:"fields to empty: start_date, start_km"`
	Remove     bool     `json:"remove,omitempty" jsonschema:"true deletes a job made by mistake, if it was never logged; otherwise use paused"`
}

type savedJobOut struct {
	jobOut
	Created     bool     `json:"created,omitempty" jsonschema:"this is a new job"`
	Similar     []string `json:"similar,omitempty" jsonschema:"existing jobs with almost the same name; if it is the same job, use that name instead, or its history is split"`
	AlsoRenamed []string `json:"also_renamed_on,omitempty" jsonschema:"other bikes whose job got the new name too"`
	Removed     bool     `json:"removed,omitempty"`
}

func (t *tools) removeJob(ctx context.Context, in saveJobIn) (savedJobOut, error) {
	if !reflect.DeepEqual(in, saveJobIn{Bike: in.Bike, Job: in.Job, Remove: true}) {
		return savedJobOut{}, errors.New("to remove a job, give only bike and job")
	}
	return savedJobOut{jobOut: jobOut{Bike: in.Bike, Job: in.Job}, Removed: true}, t.store.RemoveJob(ctx, in.Bike, in.Job)
}

func (t *tools) saveJob(ctx context.Context, _ *mcp.CallToolRequest, in saveJobIn) (*mcp.CallToolResult, savedJobOut, error) {
	if in.Remove {
		out, err := t.removeJob(ctx, in)
		return nil, out, err
	}
	start, err := t.optionalDate(in.StartDate)
	if err != nil {
		return nil, savedJobOut{}, err
	}
	j, err := t.store.SaveJob(ctx, store.JobChange{
		Bike: in.Bike, Name: in.Job, EveryKm: in.EveryKm, EveryHours: in.EveryHours,
		EveryDays: in.EveryDays, Notes: in.Notes, Paused: in.Paused, PartType: in.PartType,
		TopUpKm: in.TopUpKm, WetFactor: in.WetFactor, StartOn: start, StartKm: in.StartKm, NewName: in.NewName,
		Clear: in.Clear,
	})
	if err != nil {
		return nil, savedJobOut{}, err
	}
	out := savedJobOut{jobOut: toJobOut(j.Job), Created: j.Created, AlsoRenamed: j.AlsoOn}
	if j.Created || in.NewName != nil {
		jobs, err := t.store.Jobs(ctx)
		if err != nil {
			return nil, out, err
		}
		var names []string
		for _, o := range jobs {
			names = append(names, o.Name)
		}
		out.Similar = maintenance.SimilarNames(j.Name, names)
	}
	return nil, out, nil
}

type undoOut struct {
	Undone string `json:"undone"`
	MadeAt string `json:"made_at" jsonschema:"when that change was made, in UTC"`
	Next   string `json:"next,omitempty" jsonschema:"what another undo_last would take back"`
}

func (t *tools) undoLast(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, undoOut, error) {
	undone, previous, err := t.store.UndoLast(ctx)
	if err != nil {
		return nil, undoOut{}, err
	}
	out := undoOut{Undone: undone.What, MadeAt: undone.MadeAt}
	if previous != nil {
		out.Next = previous.What
	}
	return nil, out, nil
}

// addTool registers a tool whose answers may gain fields. Clients keep an old
// copy of the output schema, and by default it would make them refuse an answer
// with a field added since.
func addTool[In, Out any](s *mcp.Server, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	schema, err := jsonschema.For[Out](nil)
	if err != nil {
		panic(fmt.Sprintf("output schema of %s: %v", t.Name, err)) // a mistake in the types, caught by any test
	}
	allowNewFields(schema)
	t.OutputSchema = schema
	mcp.AddTool(s, t, h)
}

func allowNewFields(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if s.Properties != nil {
		s.AdditionalProperties = nil
	}
	for _, p := range s.Properties {
		allowNewFields(p)
	}
	allowNewFields(s.Items)
}

func (t *tools) register(s *mcp.Server) {
	no := false
	read := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}
	add := &mcp.ToolAnnotations{DestructiveHint: &no, OpenWorldHint: &no}
	edit := &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: &no}
	change := &mcp.ToolAnnotations{OpenWorldHint: &no}

	addTool(s, &mcp.Tool{Name: "list_due", Annotations: read,
		Description: "Work out which maintenance jobs are due, from the saved odometers. Most urgent first. Also says which spare parts are ready and what advice is still open."}, t.listDue)
	addTool(s, &mcp.Tool{Name: "get_guide", Annotations: read,
		Description: "Read how to handle one topic: services, parts, wet_rides or wax. Call it before the first task of that kind, and before giving advice on it."}, getGuide)
	addTool(s, &mcp.Tool{Name: "list_jobs", Annotations: read,
		Description: "List bikes, the parts they share, and their recurring jobs with intervals, paused ones included."}, t.listJobs)
	addTool(s, &mcp.Tool{Name: "log_service", Annotations: add,
		Description: "Record work done on a bike, at home or in a workshop. Doing a job restarts its interval, unless it was only a top-up."}, t.logService)
	addTool(s, &mcp.Tool{Name: "get_history", Annotations: read,
		Description: "List past services, newest first, with work, measurements, costs and notes."}, t.history)
	addTool(s, &mcp.Tool{Name: "update_service", Annotations: edit,
		Description: "Correct a past service, or mark its advice as done. Omitted fields keep their value."}, t.updateService)
	addTool(s, &mcp.Tool{Name: "delete_service", Annotations: edit,
		Description: "Delete one service logged by mistake, with all its work."}, t.deleteService)
	addTool(s, &mcp.Tool{Name: "add_bike", Annotations: add,
		Description: "Add a bike. Adding one that exists changes nothing. Save its details with update_bike."}, t.addBike)
	addTool(s, &mcp.Tool{Name: "update_bike", Annotations: edit,
		Description: "Save what a bike is like (kind, brand, model, size, weight, price, notes), rename it, retire it, or bring it back. Omitted fields keep their value."}, t.updateBike)
	addTool(s, &mcp.Tool{Name: "show_bike", Annotations: read,
		Description: "Show everything about one bike: what it is like, its odometer, the parts on it with their km, what is due, km and costs per year, and its diary of services, part changes and noted rides."}, t.showBike)
	addTool(s, &mcp.Tool{Name: "save_job", Annotations: edit,
		Description: "Create a recurring job, change an existing one by the same name, or remove one made by mistake. Omitted fields keep their value. With several intervals, whichever runs out first makes it due."}, t.saveJob)
	addTool(s, &mcp.Tool{Name: "list_parts", Annotations: read,
		Description: "List the parts on each bike and on the shelf, with total km, services done on each and how many km each service lasted. Include retired parts to see how long past ones lasted and why they came off."}, t.listParts)
	addTool(s, &mcp.Tool{Name: "fit_part", Annotations: change,
		Description: "Put a new, shelved or moved part on a bike. Any part of the same type already there comes off, with its km worked out."}, t.fitPart)
	addTool(s, &mcp.Tool{Name: "fit_set", Annotations: edit,
		Description: "Swap in a whole set of parts, such as the winter wheels with their tyres and cassette. What they replace goes to the shelf."}, t.fitSet)
	addTool(s, &mcp.Tool{Name: "remove_part", Annotations: edit,
		Description: "Take a part off its bike without fitting another."}, t.removePart)
	addTool(s, &mcp.Tool{Name: "import_parts", Annotations: add,
		Description: "Bring in a whole parts list for one bike, current and past parts together. If one line is wrong, nothing is imported."}, t.importParts)
	addTool(s, &mcp.Tool{Name: "add_past_part", Annotations: add,
		Description: "Record one finished stretch of a part on a bike. Give part_id to add it to a part already listed."}, t.addPastPart)
	addTool(s, &mcp.Tool{Name: "update_part", Annotations: edit,
		Description: "Change a part's name, brand, model, notes, weight, price, seller, set or replacement reminder, or retire a shelved part. Omitted fields keep their value."}, t.updatePart)
	addTool(s, &mcp.Tool{Name: "correct_use", Annotations: edit,
		Description: "Correct the dates, km or reason of one stretch of a part on a bike."}, t.correctUse)
	addTool(s, &mcp.Tool{Name: "merge_parts", Annotations: change,
		Description: "Join entries that are really one part, such as a chain entered as new at every waxing. Their km, dates and services add up on the part that stays."}, t.mergeParts)
	addTool(s, &mcp.Tool{Name: "delete_part", Annotations: edit,
		Description: "Delete a part entered by mistake, with its history and the services logged on it. To stop using a part, retire it instead."}, t.deletePart)
	addTool(s, &mcp.Tool{Name: "share_parts", Annotations: edit,
		Description: "Say that types of part on one bike are also used on another, such as an indoor trainer or a second bike with the same pedals, so they count the km of both. New parts of those types are shared too. Set stop to end it."}, t.shareParts)
	addTool(s, &mcp.Tool{Name: "save_odometers", Annotations: edit,
		Description: "Save the total km of one or more bikes, from any source, today or on past days. One reading is kept per bike and day; saving that day again corrects it. list_due and list_parts use the latest."}, t.saveOdometers)
	addTool(s, &mcp.Tool{Name: "list_odometers", Annotations: read,
		Description: "List the saved odometers, oldest first, such as to work out the km of a month."}, t.listOdometers)
	addTool(s, &mcp.Tool{Name: "import_rides", Annotations: edit,
		Description: "Add rides from any ride log to the bike's diary, when the user asks for it. A ride that is already there is updated and keeps the user's notes. It does not change odometers."}, t.importRides)
	addTool(s, &mcp.Tool{Name: "log_ride", Annotations: edit,
		Description: "Save whether a ride was wet or muddy, with its weather and the user's note. Wet km count extra for jobs with a wet_factor; real km stay as they are. Logging the same ride again corrects it."}, t.logRide)
	addTool(s, &mcp.Tool{Name: "list_rides", Annotations: read,
		Description: "List the logged rides, newest first, with what is known of their conditions. Rides that nobody logged are not in it."}, t.listRides)
	addTool(s, &mcp.Tool{Name: "save_wax", Annotations: change,
		Description: "Record fresh wax in a pot, or change a filling: its product, additives such as chips, and when to change it."}, t.saveWax)
	addTool(s, &mcp.Tool{Name: "list_waxes", Annotations: read,
		Description: "List the wax in each pot, with additives, how much it has been used, whether to change it, and how far each waxing lasted. Past fillings are included, to compare waxes."}, t.listWaxes)
	addTool(s, &mcp.Tool{Name: "undo_last", Annotations: change,
		Description: "Take back the latest change to the log, whatever it was. Each call goes one change further back, up to 100."}, t.undoLast)
}
