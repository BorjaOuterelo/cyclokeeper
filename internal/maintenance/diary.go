package maintenance

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Entry is one thing that happened to a bike.
type Entry struct {
	On        time.Time
	Kind      string // service, parts or ride
	Text      string
	Km        *float64 // the bike's odometer, or the length of a ride
	Cost      *float64
	ServiceID int64 // only for a service
}

// Diary puts together what happened to a bike, newest first: services, parts
// that went on or came off, and the rides that were wet or have a note. Parts
// lent by another bike are in that bike's diary.
func Diary(bike string, visits []Visit, parts []Part, rides []Ride) []Entry {
	var out []Entry
	for _, v := range visits {
		if v.Bike == bike {
			out = append(out, Entry{On: v.DoneOn, Kind: "service", Text: v.Summary(), Km: v.OdometerKm, Cost: v.Cost, ServiceID: v.ID})
		}
	}
	// Parts changed on one day are one entry, or a new bike would fill the diary.
	type change struct{ on, off []string }
	changes := map[time.Time]*change{}
	at := func(day time.Time) *change {
		if changes[day] == nil {
			changes[day] = &change{}
		}
		return changes[day]
	}
	for _, p := range parts {
		// Off and on again on one day, such as for a waxing, is no change.
		same := func(off, on Use) bool {
			return off.Bike == bike && on.Bike == bike && !off.Borrowed && !on.Borrowed &&
				off.RemovedOn != nil && on.FittedOn != nil && off.RemovedOn.Equal(*on.FittedOn)
		}
		for i, u := range p.Uses {
			if u.Bike != bike || u.Borrowed {
				continue
			}
			back, again := false, false // it went back on, or had just come off
			for j, other := range p.Uses {
				if i != j {
					back, again = back || same(u, other), again || same(other, u)
				}
			}
			if u.FittedOn != nil && !again {
				c := at(*u.FittedOn)
				c.on = append(c.on, p.Label())
			}
			if u.RemovedOn != nil && u.DistanceKm != nil && !back {
				c := at(*u.RemovedOn)
				text := fmt.Sprintf("%s after %.0f km", p.Label(), *u.DistanceKm)
				if u.Reason != "" {
					text += ", " + u.Reason
				}
				c.off = append(c.off, text)
			}
		}
	}
	for day, c := range changes {
		var text []string
		if len(c.off) > 0 {
			text = append(text, "Off: "+strings.Join(c.off, "; "))
		}
		if len(c.on) > 0 {
			text = append(text, "On: "+strings.Join(c.on, "; "))
		}
		out = append(out, Entry{On: day, Kind: "parts", Text: strings.Join(text, ". ")})
	}
	for _, r := range rides {
		if r.Bike != bike || (!r.Wet && r.Note == "") {
			continue
		}
		var text []string
		for _, s := range []string{r.Title, map[bool]string{true: "wet"}[r.Wet], r.Note} {
			if s != "" {
				text = append(text, s)
			}
		}
		km := r.Km
		out = append(out, Entry{On: r.On, Kind: "ride", Text: strings.Join(text, ": "), Km: &km})
	}
	slices.SortFunc(out, func(a, b Entry) int {
		return cmp.Or(b.On.Compare(a.On), cmp.Compare(a.Kind, b.Kind), cmp.Compare(b.ServiceID, a.ServiceID), cmp.Compare(a.Text, b.Text))
	})
	return out
}

// Summary says what was done in a visit, in one line.
func (v Visit) Summary() string {
	var work []string
	for _, w := range v.Work {
		text := w.Job + w.Title
		if w.TopUp {
			text += " (top-up)"
		}
		if w.Part != "" {
			text += " on " + w.Part
		}
		if w.Products != "" {
			text += " with " + w.Products
		}
		work = append(work, text)
	}
	out := strings.Join(work, "; ")
	if v.DoneBy != "" {
		out += ", by " + v.DoneBy
	}
	if v.Note != "" {
		out += ". " + v.Note
	}
	return out
}

// Year sums up one calendar year of a bike.
type Year struct {
	Year     int
	Km       *float64   // nil if fewer than two odometers are known
	From, To *time.Time // the days of the odometers behind Km
	Services int
	Cost     float64
}

// Years sums up a bike's years, newest first. Km run from the odometer known
// nearest to the start of the year to the last one in it.
func Years(bike string, readings []Logged, visits []Visit, parts []Part) []Year {
	type point struct {
		on time.Time
		km float64
	}
	var points []point
	years := map[int]*Year{}
	at := func(on time.Time) *Year {
		if years[on.Year()] == nil {
			years[on.Year()] = &Year{Year: on.Year()}
		}
		return years[on.Year()]
	}
	add := func(on time.Time, km float64) {
		at(on)
		points = append(points, point{on, km})
	}
	for _, l := range readings {
		if l.Bike == bike && l.On != nil {
			add(*l.On, l.Km)
		}
	}
	for _, v := range visits {
		if v.Bike != bike {
			continue
		}
		y := at(v.DoneOn)
		y.Services++
		if v.Cost != nil {
			y.Cost += *v.Cost
		}
		if v.OdometerKm != nil {
			add(v.DoneOn, *v.OdometerKm)
		}
	}
	for _, p := range parts {
		for _, u := range p.Uses {
			if u.Bike == bike && u.FittedOn != nil && u.FittedKm != nil {
				add(*u.FittedOn, *u.FittedKm)
			}
		}
	}
	slices.SortFunc(points, func(a, b point) int { return cmp.Or(a.on.Compare(b.on), cmp.Compare(a.km, b.km)) })
	var out []Year
	for _, y := range years {
		start := time.Date(y.Year, 1, 1, 0, 0, 0, 0, time.UTC)
		var first, last *point
		for i, p := range points {
			if p.on.Year() <= y.Year && (first == nil || p.on.Sub(start).Abs() < first.on.Sub(start).Abs()) {
				first = &points[i]
			}
			if p.on.Year() == y.Year {
				last = &points[i]
			}
		}
		if first != nil && last != nil && last.on.After(first.on) && last.km >= first.km {
			km := last.km - first.km
			y.Km, y.From, y.To = &km, &first.on, &last.on
		}
		out = append(out, *y)
	}
	slices.SortFunc(out, func(a, b Year) int { return cmp.Compare(b.Year, a.Year) })
	return out
}
