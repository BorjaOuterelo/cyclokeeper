package maintenance

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// PartTypes are the kinds of part that can be tracked, named as Strava names
// them. A bike holds one part of each type at a time.
var PartTypes = []string{
	"Bottom Bracket", "Cassette", "Chain", "Chainrings", "Crankset", "Fork", "Frame",
	"Front Brake", "Front Brake Cable", "Front Brake Lever", "Front Brake Pads", "Front Brake Rotor",
	"Front Derailleur", "Front Shifter Cable", "Front Shock", "Front Tire", "Front Wheel",
	"Handlebar", "Headset", "Pedals",
	"Rear Brake", "Rear Brake Cable", "Rear Brake Lever", "Rear Brake Pads", "Rear Brake Rotor",
	"Rear Derailleur", "Rear Shifter Cable", "Rear Shock", "Rear Tire", "Rear Wheel",
	"Saddle", "Seatpost", "Shift Levers", "Stem",
}

// ParsePartType returns the official spelling of a part type.
func ParsePartType(s string) (string, error) {
	want := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "tyre", "tire")
	i := slices.IndexFunc(PartTypes, func(t string) bool { return strings.ToLower(t) == want })
	if i < 0 {
		return "", fmt.Errorf("unknown part type %q; use one of: %s", s, strings.Join(PartTypes, ", "))
	}
	return PartTypes[i], nil
}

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
	ID        int64 // permanent, and shown to the rider as #ID
	Type      string
	Name      string // the rider's own label, such as "Chain 2"
	Brand     string
	Model     string
	Notes     string
	WeightKg  float64
	ReplaceKm float64 // remind to replace it after this many km; 0 is never
	Price     *float64
	Seller    string // where it was bought
	Set       string // parts with the same set name are swapped together
	Retired   bool
	Uses      []Use // oldest first
}

// Validate reports whether the part's own details make sense.
func (p Part) Validate() error {
	if !(p.WeightKg >= 0 && p.ReplaceKm >= 0) || (p.Price != nil && !(*p.Price >= 0)) { // also catches NaN
		return errors.New("weight, price and replacement distance cannot be negative")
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
	if details := strings.TrimSpace(p.Brand + " " + p.Model); details != "" {
		label += " (" + details + ")"
	}
	return label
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

// Spare says whether a part waiting on the shelf is ready to go on, as far as a
// job is concerned: a chain is ready if it was waxed after its last ride.
func Spare(j Job, p Part, last *PartService) string {
	km := p.FinishedKm()
	since := km
	if last != nil {
		since = km - last.PartKm
	}
	if since < 0.5 { // less than any ride, so only rounding
		return p.Label() + " is on the shelf, ready to fit"
	}
	return fmt.Sprintf("%s is on the shelf but not ready: %.0f km since %q was last done", p.Label(), since, j.Name)
}

// Logged is an odometer reading kept with a service or a fitted part.
type Logged struct {
	Km float64
	On *time.Time // nil if the date is unknown
}

// LastLogged finds the highest reading kept for a bike, which is its latest. It
// returns nil if there is none.
func LastLogged(bike string, visits []Visit, parts []Part) *Logged {
	var last *Logged
	add := func(on string, km *float64, day *time.Time) {
		if km == nil || odometerKey(on) != odometerKey(bike) {
			return
		}
		later := last == nil || *km > last.Km
		if !later && *km == last.Km && day != nil {
			later = last.On == nil || day.After(*last.On)
		}
		if later {
			last = &Logged{Km: *km, On: day}
		}
	}
	for _, v := range visits {
		add(v.Bike, v.OdometerKm, &v.DoneOn)
	}
	for _, p := range parts {
		for _, u := range p.Uses {
			add(u.Bike, u.FittedKm, u.FittedOn)
		}
	}
	return last
}
