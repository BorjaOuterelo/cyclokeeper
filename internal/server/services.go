package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

// workFields describe one thing that was done.
type workFields struct {
	Job          string                    `json:"job,omitempty" jsonschema:"the job's name in the log, such as Wax chain"`
	TopUp        bool                      `json:"top_up,omitempty" jsonschema:"true for a quick top-up instead of the full job"`
	Products     string                    `json:"products,omitempty" jsonschema:"what was used, such as the sealant and how much"`
	Measurements []maintenance.Measurement `json:"measurements,omitempty"`
	PartID       *int64                    `json:"part_id,omitempty" jsonschema:"which part, if not the one now on the bike; also for one-off work on a part"`
	PartKm       *float64                  `json:"part_km,omitempty" jsonschema:"that part's total km when it was done, if the odometer cannot tell"`
	WaxID        *int64                    `json:"wax_id,omitempty" jsonschema:"for a waxing, the wax used, from list_waxes; 0 if it was none of those"`
}

type workIn struct {
	Title string `json:"title,omitempty" jsonschema:"one-off work that is not a recurring job, such as True rear wheel"`
	workFields
	Note string `json:"note,omitempty"`
}

func (w workFields) work() maintenance.Work {
	return maintenance.Work{Job: w.Job, TopUp: w.TopUp, Products: w.Products, Measurements: w.Measurements, PartID: w.PartID, PartKm: w.PartKm, WaxID: w.WaxID}
}

func toWork(in []workIn) []maintenance.Work {
	var out []maintenance.Work
	for _, w := range in {
		x := w.work()
		x.Title, x.Note = w.Title, w.Note
		out = append(out, x)
	}
	return out
}

type workOut struct {
	Job          string                    `json:"job,omitempty"`
	Title        string                    `json:"title,omitempty"`
	TopUp        bool                      `json:"top_up,omitempty"`
	Products     string                    `json:"products,omitempty"`
	Measurements []maintenance.Measurement `json:"measurements,omitempty"`
	Note         string                    `json:"note,omitempty"`
	Part         string                    `json:"part,omitempty"`
	PartID       *int64                    `json:"part_id,omitempty"`
	PartKm       *float64                  `json:"part_km,omitempty"`
	Wax          string                    `json:"wax,omitempty"`
	WaxID        *int64                    `json:"wax_id,omitempty"`
}

type serviceOut struct {
	ID         int64     `json:"id"`
	Bike       string    `json:"bike"`
	Date       string    `json:"date"`
	OdometerKm *float64  `json:"odometer_km,omitempty"`
	DoneBy     string    `json:"done_by,omitempty"`
	Work       []workOut `json:"work"`
	Cost       *float64  `json:"cost,omitempty" jsonschema:"the total"`
	LabourCost *float64  `json:"labour_cost,omitempty"`
	PartsCost  *float64  `json:"parts_cost,omitempty"`
	Note       string    `json:"note,omitempty"`
	Advice     string    `json:"advice,omitempty"`
	AdviceDone bool      `json:"advice_done,omitempty"`
}

func toServiceOut(v maintenance.Visit) serviceOut {
	out := serviceOut{ID: v.ID, Bike: v.Bike, Date: v.DoneOn.Format(maintenance.DateLayout), OdometerKm: v.OdometerKm, DoneBy: v.DoneBy,
		Work: []workOut{}, Cost: v.Cost, LabourCost: v.LabourCost, PartsCost: v.PartsCost, Note: v.Note, Advice: v.Advice, AdviceDone: v.AdviceDone}
	for _, w := range v.Work {
		o := workOut{Job: w.Job, Title: w.Title, TopUp: w.TopUp, Products: w.Products, Measurements: w.Measurements, Note: w.Note, Part: w.Part, PartID: w.PartID, Wax: w.Wax, WaxID: w.WaxID}
		if w.PartKm != nil {
			o.PartKm = round(*w.PartKm)
		}
		out.Work = append(out.Work, o)
	}
	return out
}

type logServiceIn struct {
	Bike string `json:"bike" jsonschema:"the bike's name in the log"`
	workFields
	Work           []workIn     `json:"work,omitempty" jsonschema:"use this instead of job when several things were done, or for one-off work"`
	Date           string       `json:"date,omitempty" jsonschema:"day it was done, YYYY-MM-DD; today if omitted"`
	OdometerKm     *float64     `json:"odometer_km,omitempty" jsonschema:"total km on the bike when it was done; required for jobs counted in km"`
	OtherOdometers []odometerIn `json:"other_odometers,omitempty" jsonschema:"total km at that moment of the bikes that share the part, as list_jobs shows"`
	DoneBy         string       `json:"done_by,omitempty" jsonschema:"me, or the name of the workshop"`
	Cost           *float64     `json:"cost,omitempty" jsonschema:"what it cost in total, if the user said"`
	LabourCost     *float64     `json:"labour_cost,omitempty" jsonschema:"if the bill splits it"`
	PartsCost      *float64     `json:"parts_cost,omitempty" jsonschema:"if the bill splits it"`
	Note           string       `json:"note,omitempty"`
	Advice         string       `json:"advice,omitempty" jsonschema:"what the workshop or the user said to do later, such as replace the cassette with the next chain; it becomes a to-do"`
	Closes         []int64      `json:"closes,omitempty" jsonschema:"ids of the to-dos that this work settled"`
}

type logServiceOut struct {
	Logged    serviceOut `json:"logged"`
	Jobs      []jobOut   `json:"jobs,omitempty" jsonschema:"the jobs that were done, with their intervals"`
	Due       []dueOut   `json:"due,omitempty" jsonschema:"how those jobs stand now: tell the user when each is next, and whether a spare is ready"`
	MaySettle []todoOut  `json:"may_settle,omitempty" jsonschema:"open to-dos that this work may have settled: ask the user, and close them with save_todo"`
	Assumed   []string   `json:"assumed,omitempty" jsonschema:"what was filled in for the user; tell them"`
	Warnings  []string   `json:"warnings,omitempty" jsonschema:"ask the user about these"`
}

func (t *tools) logService(ctx context.Context, _ *mcp.CallToolRequest, in logServiceIn) (*mcp.CallToolResult, logServiceOut, error) {
	doneOn, err := t.dateOrToday(in.Date)
	if err != nil {
		return nil, logServiceOut{}, err
	}
	others, err := t.otherOdometers(ctx, in.OtherOdometers)
	if err != nil {
		return nil, logServiceOut{}, err
	}
	work := toWork(in.Work)
	if len(work) == 0 {
		work = []maintenance.Work{in.work()}
	} else if in.Job != "" || in.TopUp || in.Products != "" || in.Measurements != nil || in.PartID != nil || in.PartKm != nil || in.WaxID != nil {
		return nil, logServiceOut{}, errors.New("give job and its details, or work, not both")
	}
	v, err := t.store.LogVisit(ctx, maintenance.Visit{
		Bike: in.Bike, DoneOn: doneOn, OdometerKm: in.OdometerKm, DoneBy: in.DoneBy, Work: work,
		Cost: in.Cost, LabourCost: in.LabourCost, PartsCost: in.PartsCost, Note: in.Note, Advice: in.Advice, Closes: in.Closes,
	}, others)
	if err != nil {
		// Nobody should look up an odometer for work that is there already.
		if past, e := t.store.History(ctx, store.VisitFilter{Bike: in.Bike}); e == nil {
			if again := (maintenance.Visit{Bike: bikeNamed(past, in.Bike), DoneOn: doneOn, Work: work}).Repeats(past); len(again) > 0 {
				err = fmt.Errorf("%s. If this is the same one, there is nothing to log: tell the user. If not: %w", strings.Join(again, "; "), err)
			}
		}
		return nil, logServiceOut{}, err
	}
	out := logServiceOut{Logged: toServiceOut(v)}
	for i, w := range v.Work {
		if w.WaxID != nil && work[i].WaxID == nil {
			out.Assumed = append(out.Assumed, fmt.Sprintf("%s was done with %s, the only wax in use. If it was another, correct the work with update_service and its wax_id, or 0 for none of those listed.", w.Job, w.Wax))
		}
	}
	l, err := t.readLogbook(ctx, nil, nil)
	if err != nil {
		return nil, out, err
	}
	for _, w := range v.Work {
		for _, x := range l.maySettle(v.Bike, deref(w.PartID), w.Job, w.Title) {
			if x.ServiceID != v.ID && !slices.ContainsFunc(out.MaySettle, func(o todoOut) bool { return o.ID == x.ID }) {
				out.MaySettle = append(out.MaySettle, x)
			}
		}
	}
	for _, j := range l.jobs {
		if j.Bike == v.Bike && slices.ContainsFunc(v.Work, func(w maintenance.Work) bool { return w.Job == j.Name }) {
			out.Jobs = append(out.Jobs, toJobOut(j))
			if j.TopUpKm == 0 && slices.ContainsFunc(v.Work, func(w maintenance.Work) bool { return w.Job == j.Name && w.TopUp }) {
				out.Warnings = append(out.Warnings, unknownTopUp(j))
			}
			if !j.Paused && !l.retired[j.Bike] {
				out.Due = append(out.Due, l.due(j, nil))
			}
		}
	}
	for _, d := range waxChangesDue(slices.DeleteFunc(l.waxes, func(x maintenance.Wax) bool {
		return !slices.ContainsFunc(v.Work, func(w maintenance.Work) bool { return w.WaxID != nil && *w.WaxID == x.ID })
	})) {
		if d.Status != string(maintenance.OK) {
			out.Due = append(out.Due, d)
		}
	}
	past, err := t.store.History(ctx, store.VisitFilter{Bike: v.Bike})
	for _, again := range v.Repeats(past) {
		out.Warnings = append(out.Warnings, fmt.Sprintf("%s. If this is the same one, delete the new one, service %d, with delete_service.", again, v.ID))
	}
	if err != nil || v.Cost == nil {
		return nil, out, err
	}
	for _, p := range l.parts { // fitted first and then billed
		out.Warnings = append(out.Warnings, maintenance.BillDoubts(p, l.parts, []maintenance.Visit{v})...)
	}
	return nil, out, nil
}

// unknownTopUp says what a top-up is worth when nobody has said it.
func unknownTopUp(j maintenance.Job) string {
	if j.EveryKm == 0 {
		return fmt.Sprintf("The top-up is in the diary, but it does not postpone %s.", j.Name)
	}
	return fmt.Sprintf("The top-up is in the diary, but it does not postpone %s, as nobody has said how far one carries. If the user knows, save it as top_up_km with save_job; it counts for this one too.", j.Name)
}

// bikeNamed gives the name of a bike as the log spells it.
func bikeNamed(visits []maintenance.Visit, name string) string {
	for _, v := range visits {
		if key(v.Bike) == key(name) {
			return v.Bike
		}
	}
	return name
}

type updateServiceIn struct {
	ID             int64          `json:"id" jsonschema:"service id from get_history or log_service"`
	Work           []workIn       `json:"work,omitempty" jsonschema:"replaces the whole list of work"`
	Date           string         `json:"date,omitempty" jsonschema:"YYYY-MM-DD"`
	OdometerKm     *float64       `json:"odometer_km,omitempty"`
	OtherOdometers []odometerIn   `json:"other_odometers,omitempty" jsonschema:"with work, total km at that moment of the bikes that share the part"`
	DoneBy         *string        `json:"done_by,omitempty"`
	Cost           *float64       `json:"cost,omitempty"`
	LabourCost     *float64       `json:"labour_cost,omitempty"`
	PartsCost      *float64       `json:"parts_cost,omitempty"`
	Note           *string        `json:"note,omitempty"`
	Advice         *string        `json:"advice,omitempty"`
	AdviceDone     *bool          `json:"advice_done,omitempty" jsonschema:"true once the advice was followed or no longer matters"`
	Clear          []clearService `json:"clear,omitempty" jsonschema:"fields to empty"`
}

func (t *tools) updateService(ctx context.Context, _ *mcp.CallToolRequest, in updateServiceIn) (*mcp.CallToolResult, serviceOut, error) {
	doneOn, err := t.optionalDate(in.Date)
	if err != nil {
		return nil, serviceOut{}, err
	}
	others, err := t.otherOdometers(ctx, in.OtherOdometers)
	if err != nil {
		return nil, serviceOut{}, err
	}
	v, err := t.store.UpdateVisit(ctx, in.ID, store.VisitChange{
		DoneOn: doneOn, OdometerKm: in.OdometerKm, Cost: in.Cost, LabourCost: in.LabourCost, PartsCost: in.PartsCost,
		DoneBy: in.DoneBy, Note: in.Note, Advice: in.Advice, AdviceDone: in.AdviceDone, Work: toWork(in.Work), Others: others, Clear: texts(in.Clear),
	})
	if err != nil {
		return nil, serviceOut{}, err
	}
	return nil, toServiceOut(v), nil
}

type deleteServiceIn struct {
	ID int64 `json:"id" jsonschema:"service id from get_history or log_service"`
}

type deleteServiceOut struct {
	Deleted serviceOut `json:"deleted"`
}

func (t *tools) deleteService(ctx context.Context, req *mcp.CallToolRequest, in deleteServiceIn) (*mcp.CallToolResult, deleteServiceOut, error) {
	v, err := t.store.Visit(ctx, in.ID)
	if err != nil {
		return nil, deleteServiceOut{}, err
	}
	if form, err := confirm(req, fmt.Sprintf("Delete this service of %s on %s? %s", v.Bike, v.DoneOn.Format(maintenance.DateLayout), v.Summary())); form != nil || err != nil {
		return form, deleteServiceOut{}, err
	}
	if v, err = t.store.DeleteVisit(ctx, in.ID); err != nil {
		return nil, deleteServiceOut{}, err
	}
	return nil, deleteServiceOut{Deleted: toServiceOut(v)}, nil
}
