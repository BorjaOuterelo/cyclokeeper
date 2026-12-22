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

// Use is one stretch of a part on a bike. It is open while the part is still
// fitted: FittedKm is then set and DistanceKm is not. A finished use only needs
// its distance.
type Use struct {
	Bike       string
	FittedOn   *time.Time // nil if unknown, such as parts the bike came with
	FittedKm   *float64   // the bike's odometer when fitted
	RemovedOn  *time.Time
	DistanceKm *float64
}

// Part is one physical part. It can move between bikes or wait on the shelf.
type Part struct {
	ID        int64
	Type      string
	Name      string // the rider's own label, such as "Chain 2"
	Brand     string
	Model     string
	Notes     string
	WeightKg  float64
	ReplaceKm float64 // remind to replace it after this many km; 0 is never
	Retired   bool
	Uses      []Use // oldest first
}

// Validate reports whether the part's own details make sense.
func (p Part) Validate() error {
	if !(p.WeightKg >= 0 && p.ReplaceKm >= 0) { // also catches NaN
		return errors.New("weight and replacement distance cannot be negative")
	}
	return nil
}

// Label describes the part to a person.
func (p Part) Label() string {
	details := strings.TrimSpace(p.Brand + " " + p.Model)
	switch {
	case p.Name == "" && details == "":
		return p.Type
	case p.Name == "":
		return details
	case details == "":
		return p.Name
	}
	return p.Name + " (" + details + ")"
}

// Fitted returns the open use, if the part is on a bike.
func (p Part) Fitted() (Use, bool) {
	for _, u := range p.Uses {
		if u.DistanceKm == nil {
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

// Km is the part's total distance. A fitted part needs its bike's odometer.
func (p Part) Km(odometer *float64) (float64, error) {
	u, fitted := p.Fitted()
	switch {
	case !fitted:
		return p.FinishedKm(), nil
	case odometer == nil:
		return 0, fmt.Errorf("current odometer of %s in km", u.Bike)
	case *odometer < *u.FittedKm:
		return 0, fmt.Errorf("odometer reading %.1f km is below the %.1f km when %s was fitted; check it", *odometer, *u.FittedKm, p.Label())
	}
	return p.FinishedKm() + *odometer - *u.FittedKm, nil
}

// EvaluatePart works out the state of a job that counts the km of a part. last
// is the job's latest service on that same part. Without one, the job counts
// from when the part was new.
func EvaluatePart(j Job, p Part, last *PartService, odometer *float64, today time.Time) Result {
	km, err := p.Km(odometer)
	if err != nil && j.EveryKm > 0 {
		// Calendar intervals can still make it due.
		r := Result{Status: NeedsReading, Missing: []string{err.Error()}}
		if j.EveryDays > 0 {
			byDate := EvaluatePart(Job{Bike: j.Bike, Name: j.Name, EveryDays: j.EveryDays}, p, last, odometer, today)
			r.Usage = byDate.Usage
			if byDate.Status.Rank() < r.Status.Rank() {
				r.Status = byDate.Status
			}
		}
		return r
	}
	base := Service{OdometerKm: new(float64)}
	if last != nil {
		base.DoneOn, base.OdometerKm = last.DoneOn, &last.PartKm
	} else if len(p.Uses) > 0 && p.Uses[0].FittedOn != nil {
		base.DoneOn = *p.Uses[0].FittedOn
	} else if j.EveryDays > 0 {
		return Evaluate(j, nil, Reading{}, today)
	}
	return Evaluate(j, &base, Reading{OdometerKm: &km}, today)
}

// PartService is a service done on a part.
type PartService struct {
	DoneOn time.Time
	PartKm float64 // the part's total km at that moment
}
