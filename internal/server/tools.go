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

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

const instructions = `Cyclokeeper tracks recurring bike maintenance (chain waxing, wear checks, tubeless sealant, fork service and so on) and the parts on each bike with their km.

It has no access to ride data. Take current distances from the user's own ride source, such as Strava's official connector, or ask the user.
- Odometer: the bike's total distance, in km. Convert from metres if needed.
- Hours: the moving time of rides on that bike since the date list_due gives. Never estimate it.

To see what is due, call list_due with every odometer you know. If a job comes back as needs_reading, get what "missing" asks for and call list_due again. When reporting, lead with what is due, then soon.
To log work, get the bike's odometer first and call log_service once per job. For a past date, use the odometer as it was that day.
Parts:
- fit_part puts a part on and takes off the one it replaces. Set keep_previous if that one will be used again, as with chains in rotation. To put a shelved part back, give its part_id from list_parts.
- A job with part_type follows the part of that type now on the bike and counts that part's km. Use it for chain waxing and chain wear. After waxing a chain that is off the bike, log it with its part_id.
- An indoor trainer is listed as a bike of its own. set_trainer says which bike is used on it. The chain and other parts that work indoors then count the km of both, while tyres, brakes and the bike's own cassette do not. list_jobs shows the trainers. Always give list_due and list_parts the trainer's odometer too, and give trainer_odometer_km when fitting, removing or servicing those parts. Keep their jobs on the bike, not on the trainer.
- Waxing or cleaning a chain does not make it a new part.
- To move a parts list in from elsewhere, use fit_part for parts on the bike now and add_past_part for finished ones. The odometer when a current part was fitted is the bike's total km minus the part's km.
- Translate part types and use the English names. Tyres are "Front Tire" and "Rear Tire".
Use the exact bike and job names from list_jobs. Ask before creating a bike or job the user did not mention.`

// Store is what the tools need from storage.
type Store interface {
	AddBike(ctx context.Context, name string) error
	Bikes(ctx context.Context) ([]string, error)
	Jobs(ctx context.Context) ([]maintenance.Job, error)
	SaveJob(ctx context.Context, c store.JobChange) (maintenance.Job, error)
	LogService(ctx context.Context, v maintenance.Service) (maintenance.Service, maintenance.Job, error)
	LastServices(ctx context.Context) (map[int64]maintenance.Service, error)
	History(ctx context.Context, bike, job string, limit int) ([]maintenance.Service, error)
	DeleteService(ctx context.Context, id int64) (maintenance.Service, error)
	Parts(ctx context.Context) ([]maintenance.Part, error)
	PartServices(ctx context.Context) ([]maintenance.Service, error)
	FitPart(ctx context.Context, f store.Fit) (maintenance.Part, *maintenance.Part, error)
	RemovePart(ctx context.Context, id int64, on time.Time, odometerKm float64, trainerKm *float64, retire bool) (maintenance.Part, error)
	AddPastUse(ctx context.Context, u store.PastUse) (maintenance.Part, error)
	UpdatePart(ctx context.Context, id int64, c store.PartChange) (maintenance.Part, error)
	DeletePart(ctx context.Context, id int64) (maintenance.Part, error)
	Trainers(ctx context.Context) ([]store.Trainer, error)
	SetTrainer(ctx context.Context, trainer, bike string, on time.Time, trainerKm float64) error
	Ping(ctx context.Context) error
}

type tools struct {
	store Store
	now   func() time.Time
}

type jobOut struct {
	Bike       string  `json:"bike"`
	Job        string  `json:"job"`
	EveryKm    float64 `json:"every_km,omitempty"`
	EveryHours float64 `json:"every_hours,omitempty"`
	EveryDays  int     `json:"every_days,omitempty"`
	Notes      string  `json:"notes,omitempty"`
	Paused     bool    `json:"paused,omitempty"`
	PartType   string  `json:"part_type,omitempty"`
}

func toJobOut(j maintenance.Job) jobOut {
	return jobOut{j.Bike, j.Name, j.EveryKm, j.EveryHours, j.EveryDays, j.Notes, j.Paused, j.PartType}
}

type serviceOut struct {
	ID         int64    `json:"id"`
	Bike       string   `json:"bike"`
	Job        string   `json:"job"`
	Date       string   `json:"date"`
	OdometerKm *float64 `json:"odometer_km,omitempty"`
	Cost       *float64 `json:"cost,omitempty"`
	Note       string   `json:"note,omitempty"`
	Part       string   `json:"part,omitempty"`
	PartID     *int64   `json:"part_id,omitempty"`
	PartKm     *float64 `json:"part_km,omitempty"`
}

func toServiceOut(v maintenance.Service) serviceOut {
	return serviceOut{v.ID, v.Bike, v.Job, v.DoneOn.Format(maintenance.DateLayout), v.OdometerKm, v.Cost, v.Note, v.Part, v.PartID, v.PartKm}
}

type empty struct{}

type trainerOut struct {
	Trainer string `json:"trainer"`
	Bike    string `json:"bike" jsonschema:"the bike used on it"`
}

type listJobsOut struct {
	Bikes    []string     `json:"bikes"`
	Trainers []trainerOut `json:"trainers,omitempty"`
	Jobs     []jobOut     `json:"jobs"`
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
	trainers, err := t.store.Trainers(ctx)
	if err != nil {
		return nil, out, err
	}
	out.Bikes = append(out.Bikes, bikes...)
	for _, l := range trainers {
		out.Trainers = append(out.Trainers, trainerOut(l))
	}
	for _, j := range jobs {
		out.Jobs = append(out.Jobs, toJobOut(j))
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
	Bike     string   `json:"bike"`
	Job      string   `json:"job"`
	Part     string   `json:"part,omitempty"`
	Status   string   `json:"status" jsonschema:"due, soon, needs_reading, never_logged or ok"`
	Usage    []string `json:"usage,omitempty"`
	LastDone string   `json:"last_done,omitempty"`
	Missing  []string `json:"missing,omitempty"`
	Notes    string   `json:"notes,omitempty"`
}

type listDueOut struct {
	Today string   `json:"today"`
	Jobs  []dueOut `json:"jobs"`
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
	last, err := t.store.LastServices(ctx)
	if err != nil {
		return nil, out, err
	}

	parts, err := t.store.Parts(ctx)
	if err != nil {
		return nil, out, err
	}
	partLast, err := t.lastPartServices(ctx)
	if err != nil {
		return nil, out, err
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
		if j.Paused {
			continue
		}
		if j.PartType != "" {
			out.Jobs = append(out.Jobs, partJobDue(j, parts, partLast, odometers, today))
			continue
		}
		reading := maintenance.Reading{OdometerKm: odometers.Get(j.Bike)}
		if h, ok := hours[key(j.Bike, j.Name)]; ok {
			reading.Hours = &h
		}
		d := dueOut{Bike: j.Bike, Job: j.Name, Notes: j.Notes}
		var lastDone *maintenance.Service
		if v, ok := last[j.ID]; ok {
			lastDone = &v
			d.LastDone = v.DoneOn.Format(maintenance.DateLayout)
		}
		r := maintenance.Evaluate(j, lastDone, reading, today)
		d.Status, d.Usage, d.Missing = string(r.Status), r.Usage, r.Missing
		out.Jobs = append(out.Jobs, d)
	}
	out.Jobs = append(out.Jobs, replacementsDue(parts, odometers, today)...)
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

type logServiceIn struct {
	Bike       string   `json:"bike" jsonschema:"bike name from list_jobs"`
	Job        string   `json:"job" jsonschema:"job name from list_jobs"`
	Date       string   `json:"date,omitempty" jsonschema:"day it was done, YYYY-MM-DD; today if omitted"`
	OdometerKm *float64 `json:"odometer_km,omitempty" jsonschema:"total km on the bike when it was done; required for jobs counted in km"`
	TrainerKm  *float64 `json:"trainer_odometer_km,omitempty" jsonschema:"total km on the bike's trainer at that moment; required if list_jobs shows a trainer for the bike and the part works on it"`
	PartID     *int64   `json:"part_id,omitempty" jsonschema:"only for jobs that follow a part: which part, if not the one now on the bike"`
	PartKm     *float64 `json:"part_km,omitempty" jsonschema:"only for jobs that follow a part: that part's total km when it was done, if the odometer cannot tell"`
	Cost       *float64 `json:"cost,omitempty" jsonschema:"what it cost, if the user said"`
	Note       string   `json:"note,omitempty" jsonschema:"details such as a measurement (chain at 0.3%), product or workshop"`
}

type logServiceOut struct {
	Logged serviceOut `json:"logged"`
	Job    jobOut     `json:"job"`
}

func (t *tools) logService(ctx context.Context, _ *mcp.CallToolRequest, in logServiceIn) (*mcp.CallToolResult, logServiceOut, error) {
	doneOn, err := t.dateOrToday(in.Date)
	if err != nil {
		return nil, logServiceOut{}, err
	}
	v, job, err := t.store.LogService(ctx, maintenance.Service{
		Bike: in.Bike, Job: in.Job, DoneOn: doneOn, OdometerKm: in.OdometerKm, Cost: in.Cost, Note: in.Note,
		PartID: in.PartID, PartKm: in.PartKm, TrainerKm: in.TrainerKm,
	})
	if err != nil {
		return nil, logServiceOut{}, err
	}
	return nil, logServiceOut{Logged: toServiceOut(v), Job: toJobOut(job)}, nil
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

type saveJobIn struct {
	Bike       string   `json:"bike" jsonschema:"an existing bike"`
	Job        string   `json:"job" jsonschema:"short name, such as Wax chain"`
	EveryKm    *float64 `json:"every_km,omitempty" jsonschema:"due after this many km; 0 removes it"`
	EveryHours *float64 `json:"every_hours,omitempty" jsonschema:"due after this many riding hours; 0 removes it"`
	EveryDays  *int     `json:"every_days,omitempty" jsonschema:"due after this many days; 0 removes it"`
	Notes      *string  `json:"notes,omitempty" jsonschema:"how to do it: products, pressures, limits"`
	Paused     *bool    `json:"paused,omitempty" jsonschema:"true stops reminders and keeps the history"`
	PartType   *string  `json:"part_type,omitempty" jsonschema:"make the job follow the part of this type on the bike, such as Chain, and count its km; empty string stops that"`
}

func (t *tools) saveJob(ctx context.Context, _ *mcp.CallToolRequest, in saveJobIn) (*mcp.CallToolResult, jobOut, error) {
	j, err := t.store.SaveJob(ctx, store.JobChange{
		Bike: in.Bike, Name: in.Job, EveryKm: in.EveryKm, EveryHours: in.EveryHours,
		EveryDays: in.EveryDays, Notes: in.Notes, Paused: in.Paused, PartType: in.PartType,
	})
	return nil, toJobOut(j), err
}

type historyIn struct {
	Bike  string `json:"bike,omitempty" jsonschema:"only this bike"`
	Job   string `json:"job,omitempty" jsonschema:"only this job"`
	Limit int    `json:"limit,omitempty" jsonschema:"how many to return, newest first; 50 if omitted, 500 at most"`
}

type historyOut struct {
	Services []serviceOut `json:"services"`
}

func (t *tools) history(ctx context.Context, _ *mcp.CallToolRequest, in historyIn) (*mcp.CallToolResult, historyOut, error) {
	out := historyOut{Services: []serviceOut{}}
	if in.Limit <= 0 {
		in.Limit = 50
	}
	list, err := t.store.History(ctx, in.Bike, in.Job, min(in.Limit, 500))
	for _, v := range list {
		out.Services = append(out.Services, toServiceOut(v))
	}
	return nil, out, err
}

type deleteServiceIn struct {
	ID int64 `json:"id" jsonschema:"service id from get_history or log_service"`
}

type deleteServiceOut struct {
	Deleted serviceOut `json:"deleted"`
}

func (t *tools) deleteService(ctx context.Context, _ *mcp.CallToolRequest, in deleteServiceIn) (*mcp.CallToolResult, deleteServiceOut, error) {
	v, err := t.store.DeleteService(ctx, in.ID)
	if err != nil {
		return nil, deleteServiceOut{}, err
	}
	return nil, deleteServiceOut{Deleted: toServiceOut(v)}, nil
}

func (t *tools) register(s *mcp.Server) {
	no := false
	read := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}
	add := &mcp.ToolAnnotations{DestructiveHint: &no, OpenWorldHint: &no}
	edit := &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: &no}

	mcp.AddTool(s, &mcp.Tool{Name: "list_due", Annotations: read,
		Description: "Work out which maintenance jobs are due, given current odometers. Most urgent first. Readings are used for this answer only and are not stored."}, t.listDue)
	mcp.AddTool(s, &mcp.Tool{Name: "list_jobs", Annotations: read,
		Description: "List bikes and their recurring jobs with intervals, paused ones included."}, t.listJobs)
	mcp.AddTool(s, &mcp.Tool{Name: "log_service", Annotations: add,
		Description: "Record that a job was done, which restarts its interval."}, t.logService)
	mcp.AddTool(s, &mcp.Tool{Name: "get_history", Annotations: read,
		Description: "List past services, newest first, with odometer, cost and notes."}, t.history)
	mcp.AddTool(s, &mcp.Tool{Name: "add_bike", Annotations: add,
		Description: "Add a bike. Adding one that exists changes nothing."}, t.addBike)
	mcp.AddTool(s, &mcp.Tool{Name: "save_job", Annotations: edit,
		Description: "Create a recurring job or change an existing one by the same name. Omitted fields keep their value. With several intervals, whichever runs out first makes it due."}, t.saveJob)
	mcp.AddTool(s, &mcp.Tool{Name: "delete_service", Annotations: edit,
		Description: "Permanently delete one service logged by mistake."}, t.deleteService)
	mcp.AddTool(s, &mcp.Tool{Name: "list_parts", Annotations: read,
		Description: "List the parts on each bike and on the shelf, with total km and services done on each. Include retired parts to see how long past ones lasted."}, t.listParts)
	mcp.AddTool(s, &mcp.Tool{Name: "fit_part", Annotations: edit,
		Description: "Put a new or shelved part on a bike. Any part of the same type already there comes off, with its km worked out."}, t.fitPart)
	mcp.AddTool(s, &mcp.Tool{Name: "remove_part", Annotations: edit,
		Description: "Take a part off its bike without fitting another."}, t.removePart)
	mcp.AddTool(s, &mcp.Tool{Name: "add_past_part", Annotations: add,
		Description: "Record a finished stretch of a part on a bike, for bringing in history. Give part_id to add it to a part already listed."}, t.addPastPart)
	mcp.AddTool(s, &mcp.Tool{Name: "update_part", Annotations: edit,
		Description: "Change a part's name, brand, model, notes, weight or replacement reminder, or retire a shelved part. Omitted fields keep their value."}, t.updatePart)
	mcp.AddTool(s, &mcp.Tool{Name: "set_trainer", Annotations: edit,
		Description: "Say which bike is used on an indoor trainer, so that its chain and other working parts also count the trainer's km. Omit bike when the trainer is no longer used."}, t.setTrainer)
	mcp.AddTool(s, &mcp.Tool{Name: "delete_part", Annotations: edit,
		Description: "Permanently delete a part entered by mistake, with its history and the services logged on it. To stop using a part, retire it instead."}, t.deletePart)
}
