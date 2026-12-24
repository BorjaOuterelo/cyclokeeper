package server

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

// workFields describe one thing that was done.
type workFields struct {
	Job          string                    `json:"job,omitempty" jsonschema:"job name from list_jobs"`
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
	Bike string `json:"bike" jsonschema:"bike name from list_jobs"`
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
	Advice         string       `json:"advice,omitempty" jsonschema:"something to do later, such as replace the cassette with the next chain; list_due repeats it until it is done"`
}

type logServiceOut struct {
	Logged serviceOut `json:"logged"`
	Jobs   []jobOut   `json:"jobs,omitempty" jsonschema:"the jobs that were done, with their intervals"`

	Warnings []string `json:"warnings,omitempty" jsonschema:"ask the user about these"`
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
		Cost: in.Cost, LabourCost: in.LabourCost, PartsCost: in.PartsCost, Note: in.Note, Advice: in.Advice,
	}, others)
	if err != nil {
		return nil, logServiceOut{}, err
	}
	out := logServiceOut{Logged: toServiceOut(v)}
	jobs, err := t.store.Jobs(ctx)
	if err != nil {
		return nil, out, err
	}
	for _, j := range jobs {
		if j.Bike == v.Bike && slices.ContainsFunc(v.Work, func(w maintenance.Work) bool { return w.Job == j.Name }) {
			out.Jobs = append(out.Jobs, toJobOut(j))
		}
	}
	past, err := t.store.History(ctx, store.VisitFilter{Bike: v.Bike})
	for _, again := range v.Repeats(past) {
		out.Warnings = append(out.Warnings, fmt.Sprintf("%s. If this is the same one, delete the new one, service %d, with delete_service.", again, v.ID))
	}
	return nil, out, err
}

type updateServiceIn struct {
	ID             int64        `json:"id" jsonschema:"service id from get_history or log_service"`
	Work           []workIn     `json:"work,omitempty" jsonschema:"replaces the whole list of work"`
	Date           string       `json:"date,omitempty" jsonschema:"YYYY-MM-DD"`
	OdometerKm     *float64     `json:"odometer_km,omitempty"`
	OtherOdometers []odometerIn `json:"other_odometers,omitempty" jsonschema:"with work, total km at that moment of the bikes that share the part"`
	DoneBy         *string      `json:"done_by,omitempty"`
	Cost           *float64     `json:"cost,omitempty"`
	LabourCost     *float64     `json:"labour_cost,omitempty"`
	PartsCost      *float64     `json:"parts_cost,omitempty"`
	Note           *string      `json:"note,omitempty"`
	Advice         *string      `json:"advice,omitempty"`
	AdviceDone     *bool        `json:"advice_done,omitempty" jsonschema:"true once the advice was followed or no longer matters"`
	Clear          []string     `json:"clear,omitempty" jsonschema:"fields to empty: odometer_km, cost, labour_cost, parts_cost"`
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
		DoneBy: in.DoneBy, Note: in.Note, Advice: in.Advice, AdviceDone: in.AdviceDone, Work: toWork(in.Work), Others: others, Clear: in.Clear,
	})
	if err != nil {
		return nil, serviceOut{}, err
	}
	return nil, toServiceOut(v), nil
}

type historyIn struct {
	Bike   string `json:"bike,omitempty" jsonschema:"only this bike"`
	Job    string `json:"job,omitempty" jsonschema:"only this job"`
	PartID int64  `json:"part_id,omitempty" jsonschema:"only this part"`
	Limit  int    `json:"limit,omitempty" jsonschema:"how many to return, newest first; 50 if omitted, 500 at most"`
}

type historyOut struct {
	Services []serviceOut `json:"services"`
}

func (t *tools) history(ctx context.Context, _ *mcp.CallToolRequest, in historyIn) (*mcp.CallToolResult, historyOut, error) {
	out := historyOut{Services: []serviceOut{}}
	if in.Limit <= 0 {
		in.Limit = 50
	}
	list, err := t.store.History(ctx, store.VisitFilter{Bike: in.Bike, Job: in.Job, PartID: in.PartID, Limit: min(in.Limit, 500)})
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
	v, err := t.store.DeleteVisit(ctx, in.ID)
	if err != nil {
		return nil, deleteServiceOut{}, err
	}
	return nil, deleteServiceOut{Deleted: toServiceOut(v)}, nil
}
