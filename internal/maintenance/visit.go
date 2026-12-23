package maintenance

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// Measurement is a value read during a service, such as chain wear 0.3 %.
type Measurement struct {
	What  string  `json:"what" jsonschema:"what was measured, always worded the same way, such as chain wear, rear pad or front pressure"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit,omitempty" jsonschema:"such as %, mm, bar or ml"`
}

// Work is one thing done in a visit: a recurring job, or one-off work with a title.
type Work struct {
	Job          string
	Title        string
	TopUp        bool // a quick top-up of the job, not the full thing
	Products     string
	Note         string
	Measurements []Measurement
	PartID       *int64   // the part it was done on, if any
	PartKm       *float64 // that part's total km at that moment
	Part         string   // the part's label, filled in when reading
	WaxID        *int64   // the filling of the pot it used, if any; 0 when saving says none
	WaxFactor    float64  // the LastsFactor of that wax when it was used
	Wax          string   // the wax's label, filled in when reading
}

// Visit is everything done to a bike in one go, at home or in a workshop.
type Visit struct {
	ID         int64
	Bike       string
	DoneOn     time.Time
	OdometerKm *float64
	DoneBy     string
	Cost       *float64 // the total
	LabourCost *float64
	PartsCost  *float64
	Note       string
	Advice     string // something to do later
	AdviceDone bool
	Work       []Work
}

// Check validates the visit and works out the total cost from its two halves.
func (v *Visit) Check() error {
	if len(v.Work) == 0 {
		return errors.New("say what was done: a job, or a title for one-off work")
	}
	for _, w := range v.Work {
		switch hasJob, hasTitle := strings.TrimSpace(w.Job) != "", strings.TrimSpace(w.Title) != ""; {
		case hasJob == hasTitle:
			return errors.New("each piece of work needs either a job or a title")
		case w.TopUp && !hasJob:
			return errors.New("only a recurring job can be topped up")
		}
		for _, m := range w.Measurements {
			if strings.TrimSpace(m.What) == "" || math.IsNaN(m.Value) || math.IsInf(m.Value, 0) {
				return errors.New("a measurement needs a name and a number")
			}
		}
	}
	for _, n := range []*float64{v.OdometerKm, v.Cost, v.LabourCost, v.PartsCost} {
		if n != nil && !(*n >= 0) {
			return errors.New("odometer and costs cannot be negative")
		}
	}
	if v.LabourCost == nil && v.PartsCost == nil {
		return nil
	}
	var sum float64
	for _, n := range []*float64{v.LabourCost, v.PartsCost} {
		if n != nil {
			sum += *n
		}
	}
	if v.Cost != nil && math.Abs(*v.Cost-sum) > 0.005 {
		return errors.New("cost must be the sum of labour_cost and parts_cost; leave it out to have it added up")
	}
	v.Cost = &sum
	return nil
}

// Repeats names the work of a visit that another one on the same bike and day
// has too. It may have been logged twice, which spoils costs and statistics.
func (v Visit) Repeats(others []Visit) []string {
	var out []string
	for _, w := range v.Work {
		for _, o := range others {
			if o.ID != v.ID && o.Bike == v.Bike && o.DoneOn.Equal(v.DoneOn) && slices.ContainsFunc(o.Work, w.same) {
				out = append(out, fmt.Sprintf("%s was already logged for %s, as service %d", cmp.Or(w.Job, w.Title), v.DoneOn.Format(DateLayout), o.ID))
			}
		}
	}
	return out
}

func (w Work) same(o Work) bool {
	part := func(id *int64) int64 {
		if id == nil {
			return 0
		}
		return *id
	}
	title := func(w Work) string { return strings.ToLower(strings.TrimSpace(w.Title)) }
	return strings.EqualFold(w.Job, o.Job) && title(w) == title(o) && w.TopUp == o.TopUp && part(w.PartID) == part(o.PartID)
}
