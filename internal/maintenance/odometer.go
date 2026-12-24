package maintenance

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Logged is what an odometer showed on one day.
type Logged struct {
	Bike   string
	Km     float64
	On     *time.Time // nil if the date is unknown
	Source string     // where a saved reading came from, in the rider's words
	Record string     // what else it was saved with, such as "service 12"
}

func (l Logged) String() string {
	on := "an unknown date"
	if l.On != nil {
		on = l.On.Format(DateLayout)
	}
	return fmt.Sprintf("%s at %.1f km on %s (%s)", l.Bike, l.Km, on, cmp.Or(l.Record, "saved odometer"))
}

// Validate reports whether the reading makes sense.
func (l Logged) Validate() error {
	if !(l.Km >= 0 && l.Km < 1e6) { // also catches NaN, and metres given as km
		return errors.New("an odometer must be between 0 and 1,000,000 km")
	}
	return nil
}

// Known puts together every odometer in the log: the saved readings, and those
// that came with a service, a part, the start of a job or a diary entry.
func Known(readings []Logged, visits []Visit, parts []Part, jobs []Job, entries []Entry) []Logged {
	out := slices.Clone(readings)
	for _, v := range visits {
		if v.OdometerKm != nil {
			out = append(out, Logged{Bike: v.Bike, Km: *v.OdometerKm, On: &v.DoneOn, Record: fmt.Sprintf("service %d", v.ID)})
		}
	}
	for _, p := range parts {
		for _, u := range p.Uses {
			if u.FittedKm == nil {
				continue
			}
			out = append(out, Logged{Bike: u.Bike, Km: *u.FittedKm, On: u.FittedOn, Record: "when " + p.Label() + " went on"})
			if u.RemovedOn != nil && u.DistanceKm != nil {
				out = append(out, Logged{Bike: u.Bike, Km: *u.FittedKm + *u.DistanceKm, On: u.RemovedOn, Record: "when " + p.Label() + " came off"})
			}
		}
	}
	for _, j := range jobs {
		if j.StartKm != nil {
			out = append(out, Logged{Bike: j.Bike, Km: *j.StartKm, On: j.StartOn, Record: fmt.Sprintf("start of %q", j.Name)})
		}
	}
	for _, e := range entries {
		if e.OdometerKm != nil {
			out = append(out, Logged{Bike: e.Bike, Km: *e.OdometerKm, On: &e.On, Record: fmt.Sprintf("diary entry %d", e.ID)})
		}
	}
	return out
}

// ofBike picks the odometers of one bike, oldest first. Those without a date
// come before all others.
func ofBike(bike string, known []Logged) []Logged {
	var out []Logged
	for _, l := range known {
		if odometerKey(l.Bike) == odometerKey(bike) {
			out = append(out, l)
		}
	}
	slices.SortStableFunc(out, func(a, b Logged) int {
		switch {
		case a.On == nil && b.On != nil:
			return -1
		case a.On != nil && b.On == nil:
			return 1
		case a.On != nil && !a.On.Equal(*b.On):
			return a.On.Compare(*b.On)
		}
		return cmp.Compare(a.Km, b.Km)
	})
	return out
}

// LastLogged is the latest odometer known for a bike, by date and not by km: a
// number typed too high must not hide all the right ones after it. It returns
// nil if there is none.
func LastLogged(bike string, known []Logged) *Logged {
	all := ofBike(bike, known)
	if len(all) == 0 {
		return nil
	}
	return &all[len(all)-1]
}

// maxKmPerDay is more than anyone rides, so a bigger step is a wrong number.
const maxKmPerDay = 1000

// Clash is two odometers of one bike that cannot both be right.
type Clash struct{ Before, After Logged }

func (c Clash) String() string {
	return fmt.Sprintf("%s, but %s: one of them is wrong", c.Before, c.After)
}

func fits(a, b Logged) bool {
	days := DaysBetween(*a.On, *b.On)
	if days > 0 && b.Km <= a.Km-1 { // sources round differently
		return false
	}
	return b.Km-a.Km <= maxKmPerDay*float64(days+1)
}

// Clashes finds the odometers that go down over time, or up faster than anyone
// rides. On one day any order is possible.
func Clashes(known []Logged) []Clash {
	var out []Clash
	var done []string
	for _, l := range known {
		if slices.Contains(done, odometerKey(l.Bike)) {
			continue
		}
		done = append(done, odometerKey(l.Bike))
		all := ofBike(l.Bike, known)
		for i := 1; i < len(all); i++ {
			if a, b := all[i-1], all[i]; a.On != nil && !fits(a, b) {
				out = append(out, Clash{a, b})
			}
		}
	}
	return out
}

// NewClash refuses a change to the odometers if one that it brings in cannot be
// right beside the others. Mistakes that were already there don't count, or
// nothing could be saved until they are corrected.
func NewClash(before, after []Logged) error {
	isNew := func(l Logged) bool { return !slices.ContainsFunc(before, l.same) }
	for _, c := range Clashes(after) {
		given, other := c.After, c.Before
		if !isNew(given) {
			given, other = other, given
		}
		if isNew(given) {
			return fmt.Errorf("%s cannot be at %.1f km on %s, because the log has %s; check the number, or correct that one first",
				given.Bike, given.Km, given.On.Format(DateLayout), other)
		}
	}
	return nil
}

func (l Logged) same(o Logged) bool {
	return o.Km == l.Km && odometerKey(o.Bike) == odometerKey(l.Bike) && o.On != nil && l.On != nil && o.On.Equal(*l.On)
}

// ClashesWith finds the clashes that one of these odometers is part of.
func ClashesWith(some, known []Logged) []Clash {
	return slices.DeleteFunc(Clashes(known), func(c Clash) bool {
		return !slices.ContainsFunc(some, c.Before.same) && !slices.ContainsFunc(some, c.After.same)
	})
}

// Doubt says why the latest odometer of a bike may be wrong: an earlier one is
// higher. It returns nil if there is no such reason.
func Doubt(bike string, known []Logged) *Clash {
	all := ofBike(bike, known)
	for i := len(all) - 2; i >= 0; i-- {
		if last := all[len(all)-1]; all[i].On != nil && DaysBetween(*all[i].On, *last.On) > 0 && !fits(all[i], last) && all[i].Km > last.Km {
			return &Clash{all[i], last}
		}
	}
	return nil
}

// WithDoubts corrects a result that rests on an odometer that may be wrong. It
// can no longer say that all is well.
func (r Result) WithDoubts(doubts []string) Result {
	if r.Status != OK {
		return r
	}
	return r.Without(doubts)
}

// Without adds what is missing to be sure. What is due or soon still is.
func (r Result) Without(missing []string) Result {
	if len(missing) > 0 {
		r.Missing = append(slices.Clone(r.Missing), missing...)
		if r.Status == OK {
			r.Status = NeedsReading
		}
	}
	return r
}

// Age is how many days old a reading is. ok is false if nobody knows.
func (l Logged) Age(today time.Time) (days int, ok bool) {
	if l.On == nil {
		return 0, false
	}
	return DaysBetween(*l.On, today), true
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
