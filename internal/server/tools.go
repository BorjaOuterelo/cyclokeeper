// Package server exposes the maintenance log to AI assistants over MCP.
package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

const instructions = `Cyclokeeper tracks recurring bike maintenance (chain waxing, wear checks, tubeless sealant, fork service and so on) and the parts on each bike with their km.

It has no access to ride data. Take current distances from the user's own ride source, such as Strava's official connector, or ask the user.
- Odometer: the bike's total distance, in km. Convert from metres if needed.
- Hours: the moving time of rides on that bike since the date list_due gives. Never estimate it.

To see what is due, call list_due with every odometer you know. If a job comes back as needs_reading, get what "missing" asks for and call list_due again. When reporting, lead with what is due, then soon, then any advice still open. If a chain or other part is due, say whether a spare is ready.

Services:
- To log work, get the bike's odometer first, then call log_service once per occasion. One job goes in job. A workshop visit with several things done goes in work, where one-off work has a title instead of a job. For a past date, use the odometer as it was that day.
- Record what the user tells you: who did it, costs, where a part was bought, products, measurements and advice for later. Do not ask for all of it. Always name a measurement the same way, such as "chain wear" in %.
- A quick top-up, such as wax from a bottle on the go, is not the full job: set top_up. It buys the km in the job's top_up_km and does not restart the interval.
- If the user does not know when a job was last done, save start_date and start_km on the job, such as when the bike was new. Do not invent a service.

Parts:
- Every part has a permanent number, shown as #12. Use it to tell apart parts of the same brand and model.
- fit_part puts a part on and takes off the one it replaces. Set keep_previous if that one will be used again, as with chains in rotation. Otherwise ask why it came off if the user did not say, and give previous_reason. To put a shelved part back, or move one from another bike, give its part_id. For another one just like it, give same_as.
- A job with part_type follows the part of that type now on the bike and counts that part's km. Use it for chain waxing and chain wear. After waxing a chain that is off the bike, log it with its part_id.
- Parts swapped together, such as a wheel with its tyre, cassette and rotor, get the same set name. fit_set then swaps them all.
- share_parts is for parts used on two bikes without recording each swap: a bike on an indoor trainer, or one pair of pedals moved for each ride. They then count the km of both bikes. For a direct-drive trainer, where the rear wheel is off, share Bottom Bracket, Chain, Chainrings, Crankset, Front Derailleur, Front Shifter Cable, Pedals, Rear Derailleur, Rear Shifter Cable, Saddle and Shift Levers. The trainer is a bike of its own and keeps its own cassette.
- list_jobs shows what is shared. Always give list_due and list_parts the odometer of both bikes, and give the other bike's in other_odometers when fitting, removing or servicing a shared part. Keep the jobs of a shared part on the bike it belongs to.
- Waxing or cleaning a chain does not make it a new part.
- To bring in a parts list from elsewhere, use import_parts once per bike.
- In such a list, several entries may be one part with a service number in the name, such as "2-w1" and "2-w2" for two waxes of chain 2. Ask the user. If they are one part, import the list as it is, then call merge_parts for each real part, with the job.
- If an answer has warnings about two parts on a bike at the same time, tell the user, ask which date is right and use correct_use.
- list_parts gives the km each waxing lasted. If they are often well above or below the job's interval, say so and suggest another interval.
- Translate part types and use the English names. Tyres are "Front Tire" and "Rear Tire".

Wet and muddy rides:
- They strip wax and wear brake pads sooner. Before reporting what is due, look at the rides since each chain was last waxed. If the ride source gives rain, or the title or description mentions rain or mud, and list_rides does not have that ride yet, ask the user once whether the bike got wet or muddy. The weather alone is no proof. If you cannot ask, say that the ride may have been wet, and save nothing.
- Wet means rain, standing water or mud that reached the chain. A light spray or a damp road is not wet: save it as not wet, with the user's words.
- After a wet ride, tell the user to dry the chain and wax it again soon, or top it up if they cannot, because a waxed chain can rust. When list_due shows wet km on a waxing job, repeat this even if the job is not due.
- Save the answer with log_ride, whether yes or no: the source's weather as it is, and what the user said in their own words in note. Also save a ride the user calls wet unasked.
- A job with wet_factor counts each wet km as that many km, so list_due makes it due sooner. The real km never change: do not adjust an odometer for the weather. If the waxing or brake pad job of a bike with wet rides has no wet_factor, offer 3 for waxing and 2 for brake pads as a first guess.

Wax in the pot:
- A pot is reused for many waxings, and each chain brings some dirt in. If the user waxes in a pot, offer to track it with save_wax: product, day it was filled, additives. If chains waxed in it are already logged, ask, then give past_job to count them.
- Give wax_id with every waxing in a pot. With two pots, give the clean one the chain goes in last.
- list_due says when to change the wax, if it has limits. Offer to set them from the maker's guidance for that product. If there is none, a common guide is 30 waxings or 8000 km on the road, and 5000 km off-road or in frequent rain.
- Fresh wax in the same pot is a new filling: save_wax with replaces. Additives do not carry over, so ask what went in.
- Record an additive with add, and its maker's limit in max_pieces. For example, Silca's StripChip takes one piece for each factory-new chain and at most 6 in a pot. Its EnduranceChip and SpeedChip go in once, 1 or 2 for each 250 g of wax.
- The job's every_km is for plain wax. An additive that makes a waxing last longer goes in lasts_factor, such as 1.5. Each chain keeps the factor of the wax it was last waxed in, so list_due is right on its own: do not change the job when the wax changes, and do not adjust the answer.
- The log shows when the user chose to wax, not when the wax ran out. If they say how the chain was, such as silent or starting to sound dry, save it in the note of that waxing. If they did not say, you may ask once. Read those notes with get_history before suggesting another interval or lasts_factor: often noisy means shorter, always silent means it could be longer.
- Any brand works. Never assume one: ask what the user uses, and take advice on intervals, additives and top-ups from that maker. A maker's distance is for good, dry conditions, so the user's own record of how far waxings last counts for more.
- After a change of wax or additive, compare in list_waxes how far waxings last, and suggest another lasts_factor or interval only when there are several to compare.

If something was entered wrong, undo_last takes back the latest change. For older mistakes use update_service, update_part or correct_use. Say what was undone.
Use the exact bike and job names from list_jobs. Ask before creating a bike or job the user did not mention.`

// Store is what the tools need from storage.
type Store interface {
	AddBike(ctx context.Context, name string) error
	Bikes(ctx context.Context) ([]store.Bike, error)
	UpdateBike(ctx context.Context, name string, newName *string, retired *bool) error
	Jobs(ctx context.Context) ([]maintenance.Job, error)
	SaveJob(ctx context.Context, c store.JobChange) (maintenance.Job, error)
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
	Odometers []odometerIn `json:"odometers,omitempty" jsonschema:"current total km of each bike"`
	Hours     []hoursIn    `json:"hours,omitempty" jsonschema:"riding hours, for jobs counted in hours"`
}

type dueOut struct {
	Bike     string   `json:"bike" jsonschema:"empty for the wax in a pot, which serves any bike"`
	Job      string   `json:"job"`
	Part     string   `json:"part,omitempty" jsonschema:"the part, or the pot of wax"`
	Status   string   `json:"status" jsonschema:"due, soon, needs_reading, never_logged or ok"`
	Usage    []string `json:"usage,omitempty"`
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
	odometers, err := readOdometers(in.Odometers, bikes)
	if err != nil {
		return nil, out, err
	}
	hours := map[string]float64{}
	for _, h := range in.Hours {
		if !slices.ContainsFunc(jobs, func(j maintenance.Job) bool { return key(j.Bike, j.Name) == key(h.Bike, h.Job) }) {
			return nil, out, fmt.Errorf("job %q on bike %q: %w", h.Job, h.Bike, store.ErrNotFound)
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
			out.Jobs = append(out.Jobs, partJobDue(j, parts, partRecords, rides, odometers, today))
			continue
		}
		reading := maintenance.Reading{OdometerKm: odometers.Get(j.Bike)}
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
		r := maintenance.Evaluate(j, rec.Last, reading, today)
		d.Status, d.Usage, d.Missing = string(r.Status), r.Usage, r.Missing
		out.Jobs = append(out.Jobs, d)
	}
	out.Jobs = append(out.Jobs, replacementsDue(parts, retired, odometers, today)...)
	out.Jobs = append(out.Jobs, waxChangesDue(waxes)...)
	for _, v := range advice {
		out.Advice = append(out.Advice, adviceOut{v.ID, v.Bike, v.DoneOn.Format(maintenance.DateLayout), v.Advice})
	}
	slices.SortStableFunc(out.Jobs, func(a, b dueOut) int {
		return cmp.Compare(maintenance.Status(a.Status).Rank(), maintenance.Status(b.Status).Rank())
	})
	return nil, out, nil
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

type addBikeIn struct {
	Name string `json:"name" jsonschema:"use the same name as in the user's ride source"`
}

func (t *tools) addBike(ctx context.Context, _ *mcp.CallToolRequest, in addBikeIn) (*mcp.CallToolResult, listJobsOut, error) {
	if err := t.store.AddBike(ctx, in.Name); err != nil {
		return nil, listJobsOut{}, err
	}
	return t.listJobs(ctx, nil, empty{})
}

type updateBikeIn struct {
	Bike    string  `json:"bike" jsonschema:"bike name from list_jobs"`
	NewName *string `json:"new_name,omitempty"`
	Retired *bool   `json:"retired,omitempty" jsonschema:"true stops its reminders and keeps its history; false brings it back"`
}

func (t *tools) updateBike(ctx context.Context, _ *mcp.CallToolRequest, in updateBikeIn) (*mcp.CallToolResult, listJobsOut, error) {
	if err := t.store.UpdateBike(ctx, in.Bike, in.NewName, in.Retired); err != nil {
		return nil, listJobsOut{}, err
	}
	return t.listJobs(ctx, nil, empty{})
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
	NewName    *string  `json:"new_name,omitempty" jsonschema:"rename the job"`
}

func (t *tools) saveJob(ctx context.Context, _ *mcp.CallToolRequest, in saveJobIn) (*mcp.CallToolResult, jobOut, error) {
	start, err := t.optionalDate(in.StartDate)
	if err != nil {
		return nil, jobOut{}, err
	}
	j, err := t.store.SaveJob(ctx, store.JobChange{
		Bike: in.Bike, Name: in.Job, EveryKm: in.EveryKm, EveryHours: in.EveryHours,
		EveryDays: in.EveryDays, Notes: in.Notes, Paused: in.Paused, PartType: in.PartType,
		TopUpKm: in.TopUpKm, WetFactor: in.WetFactor, StartOn: start, StartKm: in.StartKm, NewName: in.NewName,
	})
	return nil, toJobOut(j), err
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
		Description: "Work out which maintenance jobs are due, given current odometers. Most urgent first. Also says which spare parts are ready and what advice is still open. Readings are used for this answer only and are not stored."}, t.listDue)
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
		Description: "Add a bike. Adding one that exists changes nothing."}, t.addBike)
	addTool(s, &mcp.Tool{Name: "update_bike", Annotations: edit,
		Description: "Rename a bike, retire it, or bring it back."}, t.updateBike)
	addTool(s, &mcp.Tool{Name: "save_job", Annotations: edit,
		Description: "Create a recurring job or change an existing one by the same name. Omitted fields keep their value. With several intervals, whichever runs out first makes it due."}, t.saveJob)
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
	addTool(s, &mcp.Tool{Name: "log_ride", Annotations: edit,
		Description: "Save whether a ride was wet or muddy, with its weather and the user's note. Wet km count extra for jobs with a wet_factor; real km stay as they are. Logging the same ride again corrects it."}, t.logRide)
	addTool(s, &mcp.Tool{Name: "list_rides", Annotations: read,
		Description: "List the rides whose conditions were saved, wet or not, newest first. It is not a list of all rides."}, t.listRides)
	addTool(s, &mcp.Tool{Name: "save_wax", Annotations: change,
		Description: "Record fresh wax in a pot, or change a filling: its product, additives such as chips, and when to change it."}, t.saveWax)
	addTool(s, &mcp.Tool{Name: "list_waxes", Annotations: read,
		Description: "List the wax in each pot, with additives, how much it has been used, whether to change it, and how far each waxing lasted. Past fillings are included, to compare waxes."}, t.listWaxes)
	addTool(s, &mcp.Tool{Name: "undo_last", Annotations: change,
		Description: "Take back the latest change to the log, whatever it was. Each call goes one change further back, up to 100."}, t.undoLast)
}
