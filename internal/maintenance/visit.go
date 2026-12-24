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
	Advice     string  // something to do later
	AdviceDone bool    // it is no open to-do any more
	Closes     []int64 // the to-dos that this work settled, when saving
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

// Titled says if this is one-off work whose title means the same as a name.
func (w Work) Titled(name string) bool {
	return w.Title != "" && (strings.EqualFold(strings.TrimSpace(w.Title), strings.TrimSpace(name)) || len(SimilarNames(name, []string{w.Title})) > 0)
}

// Recap sums up how often something was done to a bike, or to one part of it.
type Recap struct {
	Bike, What, Part string
	PartID           int64 // 0 if it was not noted on a part
	Times            int
	Last             time.Time
	LastKm           *float64 // the odometer that day, or the part's km
	AverageDays      int      // between one time and the next; 0 if done once
	AverageKm        *float64
}

// Recaps sums up the work picked by a rule, latest first. visits come newest
// first. Top-ups don't count, as they don't restart a job.
func Recaps(visits []Visit, pick func(Work) bool) []Recap {
	type record struct {
		Recap
		first   time.Time
		firstKm *float64
	}
	var all []*record
	for _, v := range visits {
		for _, w := range v.Work {
			if w.TopUp || !pick(w) {
				continue
			}
			what, km, id := cmp.Or(w.Job, w.Title), v.OdometerKm, int64(0)
			if w.PartID != nil {
				id, km = *w.PartID, w.PartKm
			}
			i := slices.IndexFunc(all, func(r *record) bool {
				return strings.EqualFold(r.What, what) && r.PartID == id && (id != 0 || r.Bike == v.Bike)
			})
			if i < 0 {
				i = len(all)
				all = append(all, &record{Recap: Recap{Bike: v.Bike, What: what, Part: w.Part, PartID: id, Last: v.DoneOn, LastKm: km}})
			}
			r := all[i]
			r.Times++
			r.first, r.firstKm = v.DoneOn, km
		}
	}
	var out []Recap
	for _, r := range all {
		if n := r.Times - 1; n > 0 {
			r.AverageDays = DaysBetween(r.first, r.Last) / n
			if r.LastKm != nil && r.firstKm != nil && *r.LastKm >= *r.firstKm {
				km := (*r.LastKm - *r.firstKm) / float64(n)
				r.AverageKm = &km
			}
		}
		out = append(out, r.Recap)
	}
	return out
}
