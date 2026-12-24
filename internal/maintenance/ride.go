package maintenance

import (
	"errors"
	"slices"
	"time"
)

// Ride is one ride, from any ride log. Only the rider can
// say if the bike got wet: the weather of the ride source misses wet roads and mud.
type Ride struct {
	ID       int64
	Bike     string
	On       time.Time
	Km       float64
	Hours    float64 // moving time; 0 is unknown
	Title    string
	Wet      bool    // the rider's answer
	WetKnown bool    // false until the rider has said
	Note     string  // the rider's own words
	SourceID string  // the ride's id in its source, so that it is noted once
	Weather  Weather // as the ride source gives it
}

// Weather is what the ride source says. Nil and empty mean unknown.
type Weather struct {
	Condition    string // such as Rain
	TemperatureC *float64
	Humidity     *float64 // percent
	WindMs       *float64
}

// Validate reports whether the ride makes sense.
func (r Ride) Validate() error {
	if !(r.Km > 0 && r.Km < 5000) { // also catches NaN, and metres given as km
		return errors.New("the ride's km must be above 0 and below 5000")
	}
	if !(r.Hours >= 0 && r.Hours < 500) {
		return errors.New("the ride's hours must be between 0 and 500")
	}
	return nil
}

// within says if a ride falls between two moments, either of which may be open.
// Work done on the day of a ride counts as done after it.
func (r Ride) within(after, upTo *time.Time) bool {
	return (after == nil || DaysBetween(*after, r.On) > 0) && (upTo == nil || DaysBetween(r.On, *upTo) >= 0)
}

// ToAskAbout lists the rides on a bike after one day of which nobody has said
// whether they were wet.
func ToAskAbout(rides []Ride, bike string, after *time.Time) []Ride {
	var out []Ride
	for _, r := range rides {
		if !r.WetKnown && r.Bike == bike && r.within(after, nil) {
			out = append(out, r)
		}
	}
	return out
}

// WetKm adds up the wet rides on a bike after one day, up to and including another.
func WetKm(rides []Ride, bike string, after, upTo *time.Time) float64 {
	var km float64
	for _, r := range rides {
		if r.Wet && r.Bike == bike && r.within(after, upTo) {
			km += r.Km
		}
	}
	return km
}

// WetKm is the same for a part, on whichever bikes it was at the time.
func (p Part) WetKm(rides []Ride, after, upTo *time.Time) float64 {
	var km float64
	for _, r := range rides {
		if r.Wet && r.within(after, upTo) && p.Carried(r) {
			km += r.Km
		}
	}
	return km
}

// Carried says if the part was on the bike during a ride.
func (p Part) Carried(r Ride) bool {
	return slices.ContainsFunc(p.Uses, func(u Use) bool {
		ended := u.DistanceKm != nil
		return u.Bike == r.Bike && (!ended || u.RemovedOn != nil) && r.within(u.FittedOn, u.RemovedOn)
	})
}
