package maintenance

import (
	"errors"
	"fmt"
	"time"
)

// Logged is what an odometer showed on one day.
type Logged struct {
	Bike   string
	Km     float64
	On     *time.Time // nil if the date is unknown
	Source string     // where it came from, in the rider's words
}

// Validate reports whether the reading makes sense.
func (l Logged) Validate() error {
	if !(l.Km >= 0 && l.Km < 1e6) { // also catches NaN, and metres given as km
		return errors.New("an odometer must be between 0 and 1,000,000 km")
	}
	return nil
}

// CheckOrder reports readings of one bike that go down over time. They must be
// oldest first.
func CheckOrder(readings []Logged) error {
	for i := 1; i < len(readings); i++ {
		a, b := readings[i-1], readings[i]
		if _, ok := Distance(a.Km, b.Km); !ok {
			return fmt.Errorf("%s would have %.1f km on %s but %.1f km on %s; correct or remove the wrong one",
				b.Bike, a.Km, a.On.Format(DateLayout), b.Km, b.On.Format(DateLayout))
		}
	}
	return nil
}

// LastLogged finds the highest odometer known for a bike, which is its latest:
// from the odometer log, a service or a fitted part. It returns nil if there is
// none.
func LastLogged(bike string, readings []Logged, visits []Visit, parts []Part) *Logged {
	var last *Logged
	add := func(l Logged) {
		if odometerKey(l.Bike) != odometerKey(bike) {
			return
		}
		later := last == nil
		if !later {
			// Sources round differently, so within 1 km the newer one wins.
			newer := l.On != nil && (last.On == nil || l.On.After(*last.On))
			older := last.On != nil && (l.On == nil || l.On.Before(*last.On))
			gap := l.Km - last.Km
			later = gap >= 1 || (gap > -1 && (newer || (!older && gap > 0)))
		}
		if later {
			last = &l
		}
	}
	for _, r := range readings {
		add(r)
	}
	for _, v := range visits {
		if v.OdometerKm != nil {
			add(Logged{Bike: v.Bike, Km: *v.OdometerKm, On: &v.DoneOn})
		}
	}
	for _, p := range parts {
		for _, u := range p.Uses {
			if u.FittedKm != nil {
				add(Logged{Bike: u.Bike, Km: *u.FittedKm, On: u.FittedOn})
			}
		}
	}
	return last
}

// Age is how many days old a reading is. ok is false if nobody knows.
func (l Logged) Age(today time.Time) (days int, ok bool) {
	if l.On == nil {
		return 0, false
	}
	return daysBetween(*l.On, today), true
}

// WithOld corrects a result that used odometers from before today. Km only go
// up, so a job that was due still is. One that was not may be by now: that
// stands for a day, and after that it takes a new reading.
func (r Result) WithOld(old []Logged, today time.Time) Result {
	if r.Status != OK {
		return r
	}
	for _, l := range old {
		if days, ok := l.Age(today); ok && days <= 1 {
			continue
		}
		on := "an unknown date"
		if l.On != nil {
			on = l.On.Format(DateLayout)
		}
		r.Status = NeedsReading
		r.Missing = append(r.Missing, fmt.Sprintf("current odometer of %s in km; the last one known is %.0f km on %s", l.Bike, l.Km, on))
	}
	return r
}
