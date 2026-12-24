package maintenance

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Reasons are why a part came off.
var Reasons = []string{"worn", "damaged", "swapped", "upgraded", "sold", "other"}

// ParseReason checks a reason. Empty means unknown.
func ParseReason(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s != "" && !slices.Contains(Reasons, s) {
		return "", fmt.Errorf("unknown reason %q; use one of: %s", s, strings.Join(Reasons, ", "))
	}
	return s, nil
}

// Use is one stretch of a part on a bike. It is open while the part is still
// fitted: FittedKm is then set and DistanceKm is not. A finished use only needs
// its distance.
type Use struct {
	ID         int64
	Bike       string
	Type       string     // what it was then, as a tyre can move from front to rear; empty is as now
	FittedOn   *time.Time // nil if unknown, such as parts the bike came with
	FittedKm   *float64   // the bike's odometer when fitted
	RemovedOn  *time.Time
	DistanceKm *float64
	Reason     string // why it came off, one of Reasons or empty
	// Borrowed marks the use on another bike that shares the part, such as an
	// indoor trainer. The part then has several open uses, and all add to its km.
	Borrowed bool
}

// Part is one physical part. It can move between bikes or wait on the shelf.
type Part struct {
	ID        int64  // permanent, and shown to the rider as #ID
	Type      string // for one that fits at both ends of a bike, the end where it is or was last
	Name      string // the rider's own label, such as "Chain 2"
	Brand     string
	Model     string
	Notes     string
	WeightKg  float64
	ReplaceKm float64 // remind to replace it after this many km; 0 is never
	Price     *float64
	Seller    string // where it was bought
	Set       string // parts with the same set name are swapped together

	Serial        string // shown only when the rider asks
	BoughtOn      *time.Time
	WarrantyUntil *time.Time
	BilledIn      *int64 // the visit whose bill has its price already

	Retired bool
	ForBike string // the bike that a new spare was bought for; empty is any
	Uses    []Use  // oldest first
}

// Validate reports whether the part's own details make sense.
func (p Part) Validate() error {
	if !(p.WeightKg >= 0 && p.ReplaceKm >= 0) || (p.Price != nil && !(*p.Price >= 0)) { // also catches NaN
		return errors.New("weight, price and replacement distance cannot be negative")
	}
	if p.Type == Other && strings.TrimSpace(p.Name) == "" {
		return errors.New("a part of type Other needs a name that says what it is, such as Bell")
	}
	return nil
}

// Label describes the part to a person. The number tells apart parts of the
// same brand and model.
func (p Part) Label() string {
	label := p.Name
	if label == "" {
		label = p.Type
	}
	if p.ID != 0 {
		label += fmt.Sprintf(" #%d", p.ID)
	}
	if details := p.model(); details != "" {
		label += " (" + details + ")"
	}
	return label
}

// As is the part as it was in one of its uses: a front tyre, if it was in front.
func (p Part) As(u Use) Part {
	p.Type = cmp.Or(u.Type, p.Type)
	return p
}

// Fitted returns the open use on the part's own bike, if it is on one.
func (p Part) Fitted() (Use, bool) {
	for _, u := range p.Uses {
		if u.DistanceKm == nil && !u.Borrowed {
			return u, true
		}
	}
	return Use{}, false
}

// WasOn finds the stretch of a part on a bike that a day falls in. An unknown
// date doesn't rule a stretch out.
func (p Part) WasOn(bike string, day time.Time) (Use, bool) {
	for _, u := range slices.Backward(p.Uses) {
		if u.Bike == bike && (u.FittedOn == nil || !day.Before(*u.FittedOn)) && (u.RemovedOn == nil || !day.After(*u.RemovedOn)) {
			return u, true
		}
	}
	return Use{}, false
}

// FinishedKm is the distance of every finished use.
func (p Part) FinishedKm() float64 {
	var km float64
	for _, u := range p.Uses {
		if u.DistanceKm != nil {
			km += *u.DistanceKm
		}
	}
	return km
}

// Days is how long the part was on a bike, up to today if it still is. ok is
// false if a date is unknown.
func (p Part) Days(today time.Time) (days int, ok bool) {
	for _, u := range p.Uses {
		if u.Borrowed {
			continue // the same days as on its own bike
		}
		d := u.Days(today)
		if d == nil {
			return 0, false
		}
		days += *d
	}
	return days, len(p.Uses) > 0
}

// Days is how long this stretch lasted, up to today if it is still open, or nil
// if a date is unknown.
func (u Use) Days(today time.Time) *int {
	to := u.RemovedOn
	if u.DistanceKm == nil {
		to = &today
	}
	if u.FittedOn == nil || to == nil {
		return nil
	}
	days := DaysBetween(*u.FittedOn, *to)
	return &days
}

// Life sums up how long parts of one type lasted.
type Life struct {
	Type, Model                      string // the model is empty for all of the type together
	Parts                            int
	AverageKm, ShortestKm, LongestKm float64
	AverageDays                      int // of those with known dates; 0 is unknown
	LeftOut                          int // retired before they were worn out
}

// Lives sums up the retired parts by type, and by model if there are several.
// One that was sold, upgraded or swapped says nothing about how long it lasts.
func Lives(parts []Part) []Life {
	type sum struct {
		Life
		days, dated int
	}
	var all []sum
	add := func(p Part, model string) {
		kind := p.lifeType()
		i := slices.IndexFunc(all, func(s sum) bool { return s.Type == kind && s.Model == model })
		if i < 0 {
			i = len(all)
			all = append(all, sum{Life: Life{Type: kind, Model: model}})
		}
		s := &all[i]
		if reason := p.Uses[len(p.Uses)-1].Reason; reason != "" && reason != "worn" && reason != "damaged" {
			s.LeftOut++
			return
		}
		km := p.FinishedKm()
		if s.Parts == 0 || km < s.ShortestKm {
			s.ShortestKm = km
		}
		s.LongestKm = max(s.LongestKm, km)
		s.AverageKm = (s.AverageKm*float64(s.Parts) + km) / float64(s.Parts+1)
		s.Parts++
		if days, ok := p.Days(time.Time{}); ok {
			s.days += days
			s.dated++
			s.AverageDays = s.days / s.dated
		}
	}
	models := map[string]map[string]bool{}
	for _, p := range parts {
		if _, fitted := p.Fitted(); !p.Retired || fitted || len(p.Uses) == 0 {
			continue
		}
		add(p, "")
		if model := p.model(); model != "" {
			add(p, model)
			kind := p.lifeType()
			if models[kind] == nil {
				models[kind] = map[string]bool{}
			}
			models[kind][model] = true
		}
	}
	var out []Life
	for _, s := range all {
		if s.Parts > 0 && (s.Model == "" || len(models[s.Type]) > 1) {
			out = append(out, s.Life)
		}
	}
	slices.SortStableFunc(out, func(a, b Life) int {
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.Model, b.Model))
	})
	return out
}

// lifeType tells apart the front and the rear, which do not wear alike, and the
// parts that were at both ends.
func (p Part) lifeType() string {
	for _, u := range p.Uses {
		if p.As(u).Type != p.Type {
			return eitherEnd(p.Type) + ", at both ends"
		}
	}
	return p.Type
}

func (p Part) model() string { return strings.TrimSpace(p.Brand + " " + p.Model) }

// Odometers are current bike distances in km. Build them with Set.
type Odometers map[string]float64

func odometerKey(bike string) string { return strings.ToLower(strings.TrimSpace(bike)) }

// Set records the odometer of a bike.
func (o Odometers) Set(bike string, km float64) { o[odometerKey(bike)] = km }

// Get returns the odometer of a bike, or nil if unknown.
func (o Odometers) Get(bike string) *float64 {
	if km, ok := o[odometerKey(bike)]; ok {
		return &km
	}
	return nil
}

// Distance is the km between two readings of an odometer. Sources round
// differently, so a reading less than 1 km lower counts as no distance. ok is
// false if it is lower than that, or not a number.
func Distance(from, to float64) (km float64, ok bool) {
	if !(to > from-1) {
		return 0, false
	}
	return max(0, to-from), true
}

// Km is the part's total distance. It needs the odometer of every bike the
// part is used on now. The error has one line for each problem.
func (p Part) Km(odometers Odometers) (float64, error) {
	km := p.FinishedKm()
	var problems []error
	for _, u := range p.Uses {
		if u.DistanceKm != nil {
			continue
		}
		now := odometers.Get(u.Bike)
		if now == nil {
			problems = append(problems, fmt.Errorf("current odometer of %s in km", u.Bike))
			continue
		}
		done, ok := Distance(*u.FittedKm, *now)
		if !ok {
			problems = append(problems, fmt.Errorf("odometer reading %.1f km of %s is below the %.1f km when %s was fitted; check it", *now, u.Bike, *u.FittedKm, p.Label()))
		}
		km += done
	}
	if len(problems) > 0 {
		return 0, errors.Join(problems...)
	}
	return km, nil
}

// EvaluatePart works out the state of a job that counts the km of a part. last
// is the job's latest service on that same part and topUp its latest top-up.
// Without a service, the job counts from when the part was new.
func EvaluatePart(j Job, p Part, last, topUp *PartService, rides []Ride, odometers Odometers, today time.Time) Result {
	km, err := p.Km(odometers)
	if err != nil && j.EveryKm > 0 {
		// Calendar intervals can still make it due.
		r := Result{Status: NeedsReading, Missing: strings.Split(err.Error(), "\n")}
		if j.EveryDays > 0 {
			byDate := EvaluatePart(Job{Bike: j.Bike, Name: j.Name, EveryDays: j.EveryDays}, p, last, topUp, rides, odometers, today)
			r.Usage = byDate.Usage
			if byDate.Status.Rank() < r.Status.Rank() {
				r.Status = byDate.Status
			}
		}
		return r
	}
	base := Service{OdometerKm: new(float64)}
	if last != nil {
		base.DoneOn, base.OdometerKm, base.Lasts = last.DoneOn, &last.PartKm, last.Lasts
	} else if len(p.Uses) > 0 && p.Uses[0].FittedOn != nil {
		base.DoneOn = *p.Uses[0].FittedOn
	} else if j.EveryDays > 0 {
		return Evaluate(j, nil, Reading{}, today)
	}
	r := Reading{OdometerKm: &km}
	var since *time.Time
	if last != nil {
		since = &last.DoneOn
	}
	r.WetKm = p.WetKm(rides, since, nil)
	if topUp != nil {
		r.TopUpKm, r.TopUpWetKm = &topUp.PartKm, p.WetKm(rides, since, &topUp.DoneOn)
	}
	return Evaluate(j, &base, r, today)
}

// PartService is a service done on a part.
type PartService struct {
	DoneOn time.Time
	PartKm float64 // the part's total km at that moment
	Lasts  float64 // as in Service
}

// Lasted returns the km between each service and the next, oldest first. The
// stretch since the last one is not over, so it is left out.
func Lasted(services []PartService) []float64 {
	var km, out []float64
	for _, s := range services {
		km = append(km, s.PartKm)
	}
	slices.Sort(km) // a service may be logged late, or with a wrong date
	for i := 1; i < len(km); i++ {
		out = append(out, km[i]-km[i-1])
	}
	return out
}

// SpareFor says if a part waits on the shelf for a bike: one that was on it
// before, or a new one that was not bought for another.
func (p Part) SpareFor(bike string) bool {
	if _, fitted := p.Fitted(); fitted || p.Retired {
		return false
	}
	if len(p.Uses) == 0 {
		return p.ForBike == "" || p.ForBike == bike
	}
	return slices.ContainsFunc(p.Uses, func(u Use) bool { return u.Bike == bike })
}

// OnShelf describes a spare.
func (p Part) OnShelf() string {
	if len(p.Uses) == 0 {
		return p.Label() + " is on the shelf, new"
	}
	return fmt.Sprintf("%s is on the shelf, with %.0f km", p.Label(), p.FinishedKm())
}

// Spare says whether a part waiting on the shelf is ready to go on, as far as a
// job is concerned: a chain is ready if it was waxed after its last ride, and a
// tyre if its sealant is not too old.
func Spare(j Job, p Part, last *PartService, today time.Time) string {
	label := p.Label()
	if last == nil && len(p.Uses) == 0 {
		// A chain from the factory is not waxed yet.
		return fmt.Sprintf("%s; %q was never logged on it", p.OnShelf(), j.Name)
	}
	if j.EveryDays > 0 {
		if last == nil {
			return fmt.Sprintf("%s is on the shelf but not ready: %q was never logged on it", label, j.Name)
		}
		if days := DaysBetween(last.DoneOn, today); days >= j.EveryDays {
			return fmt.Sprintf("%s is on the shelf but not ready: %d of %d days since %q was last done", label, days, j.EveryDays, j.Name)
		}
	}
	since := p.FinishedKm()
	if last != nil {
		since -= last.PartKm
	}
	if j.EveryKm == 0 || since < 0.5 { // less than any ride, so only rounding
		return label + " is on the shelf, ready to fit"
	}
	return fmt.Sprintf("%s is on the shelf but not ready: %.0f km since %q was last done", label, since, j.Name)
}
