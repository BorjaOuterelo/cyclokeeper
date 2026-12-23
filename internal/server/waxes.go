package server

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

// waxChangesDue lists the pots in use that have a limit.
func waxChangesDue(waxes []maintenance.Wax) []dueOut {
	var out []dueOut
	for _, w := range waxes {
		if r := w.Evaluate(); w.EmptiedOn == nil && len(r.Usage) > 0 {
			out = append(out, dueOut{Job: "Change the wax", Part: w.Label(), Status: string(r.Status), Usage: r.Usage, Missing: r.Missing, Notes: w.Notes})
		}
	}
	return out
}

type saveWaxIn struct {
	ID          int64                  `json:"id,omitempty" jsonschema:"to change a filling: its id from list_waxes; omit for fresh wax"`
	Replaces    int64                  `json:"replaces,omitempty" jsonschema:"for fresh wax in a pot already listed: the id of the old wax, which ends that day; name, product, notes and limits are kept unless given"`
	Name        *string                `json:"name,omitempty" jsonschema:"what the user calls the pot, such as Pot 1"`
	Product     *string                `json:"product,omitempty" jsonschema:"brand and name of the wax"`
	FilledOn    string                 `json:"filled_on,omitempty" jsonschema:"YYYY-MM-DD; today if omitted for fresh wax"`
	EmptiedOn   string                 `json:"emptied_on,omitempty" jsonschema:"YYYY-MM-DD, if it was thrown away and not replaced"`
	MaxWaxings  *int                   `json:"max_waxings,omitempty" jsonschema:"change it after this many waxings; 0 removes it"`
	MaxKm       *float64               `json:"max_km,omitempty" jsonschema:"change it after its chains rode this many km before their waxings; 0 removes it"`
	LastsFactor *float64               `json:"lasts_factor,omitempty" jsonschema:"how many times a job's every_km a waxing with it lasts, such as 1.5 with an additive for endurance; 1 is plain wax. Required with add, and then counts for waxings from now on; without add it corrects every waxing with this wax"`
	Add         []maintenance.Additive `json:"add,omitempty" jsonschema:"additives that went in now"`
	Additives   []maintenance.Additive `json:"additives,omitempty" jsonschema:"to correct the additives: replaces the whole list"`
	PastJob     string                 `json:"past_job,omitempty" jsonschema:"a job name, such as Wax chain: every time it was logged on any bike while this wax was in the pot counts as a waxing in it, except those with another wax"`
	Notes       *string                `json:"notes,omitempty"`
}

type waxingOut struct {
	Date      string   `json:"date"`
	Bike      string   `json:"bike"`
	Part      string   `json:"part,omitempty"`
	BroughtKm *float64 `json:"km_before,omitempty" jsonschema:"km since that chain was waxed before"`
	LastedKm  *float64 `json:"lasted_km,omitempty" jsonschema:"km until it was waxed again"`
}

type waxOut struct {
	ID          int64                  `json:"id" jsonschema:"its permanent number"`
	Name        string                 `json:"name"`
	Product     string                 `json:"product,omitempty"`
	FilledOn    string                 `json:"filled_on"`
	EmptiedOn   string                 `json:"emptied_on,omitempty" jsonschema:"missing while it is in use"`
	Additives   []maintenance.Additive `json:"additives,omitempty"`
	MaxWaxings  int                    `json:"max_waxings,omitempty"`
	MaxKm       float64                `json:"max_km,omitempty"`
	LastsFactor float64                `json:"lasts_factor,omitempty" jsonschema:"list_due multiplies every_km by this for chains waxed with it"`
	Status      string                 `json:"status,omitempty" jsonschema:"whether to change it: due, soon or ok; missing if it has no limit or is no longer in use"`
	Usage       []string               `json:"usage,omitempty"`
	Missing     []string               `json:"missing,omitempty"`
	Times       int                    `json:"times" jsonschema:"how many waxings"`
	Km          *float64               `json:"km,omitempty" jsonschema:"km its chains had ridden before their waxings, added up"`
	AverageKm   *float64               `json:"average_lasted_km,omitempty" jsonschema:"how far a waxing with it lasts on average"`
	Waxings     []waxingOut            `json:"waxings,omitempty" jsonschema:"oldest first"`
	Notes       string                 `json:"notes,omitempty"`
}

func toWaxOut(w maintenance.Wax) waxOut {
	out := waxOut{ID: w.ID, Name: w.Name, Product: w.Product, FilledOn: w.FilledOn.Format(maintenance.DateLayout), EmptiedOn: dateString(w.EmptiedOn),
		Additives: w.Additives, MaxWaxings: w.MaxWaxings, MaxKm: w.MaxKm, LastsFactor: w.LastsFactor, Times: len(w.Waxings), Km: round(w.Km()), Notes: w.Notes}
	if r := w.Evaluate(); w.EmptiedOn == nil && len(r.Usage) > 0 {
		out.Status, out.Usage, out.Missing = string(r.Status), r.Usage, r.Missing
	}
	var sum, n float64
	for _, x := range w.Waxings {
		o := waxingOut{Date: x.DoneOn.Format(maintenance.DateLayout), Bike: x.Bike, Part: x.Part}
		if x.BroughtKm != nil {
			o.BroughtKm = round(*x.BroughtKm)
		}
		if x.LastedKm != nil {
			o.LastedKm = round(*x.LastedKm)
			sum += *x.LastedKm
			n++
		}
		out.Waxings = append(out.Waxings, o)
	}
	if n > 0 {
		out.AverageKm = round(sum / n)
	}
	return out
}

func (t *tools) saveWax(ctx context.Context, _ *mcp.CallToolRequest, in saveWaxIn) (*mcp.CallToolResult, waxOut, error) {
	filled, err := t.optionalDate(in.FilledOn)
	if err != nil {
		return nil, waxOut{}, err
	}
	if filled == nil && in.ID == 0 {
		today, err := t.dateOrToday("")
		if err != nil {
			return nil, waxOut{}, err
		}
		filled = &today
	}
	emptied, err := t.optionalDate(in.EmptiedOn)
	if err != nil {
		return nil, waxOut{}, err
	}
	for _, list := range [][]maintenance.Additive{in.Add, in.Additives} {
		for i := range list {
			on, err := t.dateOrToday(list[i].AddedOn)
			if err != nil {
				return nil, waxOut{}, err
			}
			list[i].AddedOn = on.Format(maintenance.DateLayout)
		}
	}
	w, err := t.store.SaveWax(ctx, store.WaxChange{
		ID: in.ID, Replaces: in.Replaces, Name: in.Name, Product: in.Product, Notes: in.Notes, FilledOn: filled, EmptiedOn: emptied,
		MaxWaxings: in.MaxWaxings, MaxKm: in.MaxKm, LastsFactor: in.LastsFactor, Add: in.Add, Additives: in.Additives, PastJob: in.PastJob,
	})
	if err != nil {
		return nil, waxOut{}, err
	}
	return nil, toWaxOut(w), nil
}

type listWaxesOut struct {
	Waxes []waxOut `json:"waxes" jsonschema:"in use first, then past ones"`
}

func (t *tools) listWaxes(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, listWaxesOut, error) {
	out := listWaxesOut{Waxes: []waxOut{}}
	waxes, err := t.store.Waxes(ctx)
	for _, w := range waxes {
		out.Waxes = append(out.Waxes, toWaxOut(w))
	}
	return nil, out, err
}
