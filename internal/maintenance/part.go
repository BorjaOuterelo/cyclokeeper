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

// wornOnTrainer are the types that work while the bike is on a direct-drive
// trainer. The rear wheel is off, taking its cassette, tyre and rotor with it,
// and nothing else rolls or brakes.
var wornOnTrainer = []string{
	"Bottom Bracket", "Chain", "Chainrings", "Crankset", "Front Derailleur", "Front Shifter Cable",
	"Pedals", "Rear Derailleur", "Rear Shifter Cable", "Saddle", "Shift Levers",
}

// WornOnTrainer reports whether trainer km count for this type of part.
func WornOnTrainer(partType string) bool { return slices.Contains(wornOnTrainer, partType) }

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
	// Borrowed marks the use on a trainer of a part that stays on its bike. The
	// part then has two open uses, and both add to its km.
	Borrowed bool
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

// At pairs the readings taken at one moment with the bike the part is on and
// the trainer that bike is used on, if any. The trainer's reading is then required.
func (p Part) At(bikeKm float64, trainerKm *float64) (Odometers, error) {
	o := Odometers{}
	for _, u := range p.Uses {
		switch {
		case u.DistanceKm != nil:
		case !u.Borrowed:
			o.Set(u.Bike, bikeKm)
		case trainerKm == nil:
			return o, fmt.Errorf("%s is also used on the trainer %s, so trainer_odometer_km is required: the total km of %s at that moment", p.Label(), u.Bike, u.Bike)
		default:
			o.Set(u.Bike, *trainerKm)
		}
	}
	return o, nil
}

// Km is the part's total distance. It needs the odometer of every bike and
// trainer the part is on now. The error has one line for each problem.
func (p Part) Km(odometers Odometers) (float64, error) {
	km := p.FinishedKm()
	var problems []error
	for _, u := range p.Uses {
		if u.DistanceKm != nil {
			continue
		}
		now := odometers.Get(u.Bike)
		switch {
		case now == nil:
			problems = append(problems, fmt.Errorf("current odometer of %s in km", u.Bike))
		case !(*now >= *u.FittedKm):
			problems = append(problems, fmt.Errorf("odometer reading %.1f km of %s is below the %.1f km when %s was fitted; check it", *now, u.Bike, *u.FittedKm, p.Label()))
		default:
			km += *now - *u.FittedKm
		}
	}
	if len(problems) > 0 {
		return 0, errors.Join(problems...)
	}
	return km, nil
}

// EvaluatePart works out the state of a job that counts the km of a part. last
// is the job's latest service on that same part. Without one, the job counts
// from when the part was new.
func EvaluatePart(j Job, p Part, last *PartService, odometers Odometers, today time.Time) Result {
	km, err := p.Km(odometers)
	if err != nil && j.EveryKm > 0 {
		// Calendar intervals can still make it due.
		r := Result{Status: NeedsReading, Missing: strings.Split(err.Error(), "\n")}
		if j.EveryDays > 0 {
			byDate := EvaluatePart(Job{Bike: j.Bike, Name: j.Name, EveryDays: j.EveryDays}, p, last, odometers, today)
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
