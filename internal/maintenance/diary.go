package maintenance

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// DiaryLine is one thing that happened to a bike, from any record.
type DiaryLine struct {
	On        time.Time
	Kind      string // service, parts, ride, measured or the kind of an Entry
	Text      string
	Km        *float64 // the bike's odometer, or the length of a ride
	Cost      *float64
	ServiceID int64 // only for a service
	EntryID   int64 // only for what the rider wrote
	Link      string
}

// Diary puts together what happened to a bike, newest first: services, parts
// that went on or came off, the rides that were wet or have a note, what was
// measured or set apart from a service, and what the rider wrote. Parts lent by another bike are in that bike's diary.
func Diary(bike string, visits []Visit, parts []Part, rides []Ride, entries []Entry, measured []Measured) []DiaryLine {
	var out []DiaryLine
	values := map[time.Time][]string{}
	for _, m := range measured {
		if m.Bike == bike && m.ServiceID == 0 {
			values[m.On] = append(values[m.On], m.String())
		}
	}
	for on, list := range values {
		out = append(out, DiaryLine{On: on, Kind: "measured", Text: strings.Join(list, "; ")})
	}
	for _, e := range entries {
		if e.Bike == bike {
			text := e.What
			if e.Part != "" {
				text += ", " + e.Part
			}
			out = append(out, DiaryLine{On: e.On, Kind: e.Kind, Text: text, Km: e.OdometerKm, Cost: e.Cost, EntryID: e.ID, Link: e.Link})
		}
	}
	for _, v := range visits {
		if v.Bike == bike {
			out = append(out, DiaryLine{On: v.DoneOn, Kind: "service", Text: v.Summary(), Km: v.OdometerKm, Cost: v.Cost, ServiceID: v.ID})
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
			return off.Bike == bike && on.Bike == bike && p.As(off).Type == p.As(on).Type && !off.Borrowed && !on.Borrowed &&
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
				c.on = append(c.on, p.As(u).Label())
			}
			if u.RemovedOn != nil && u.DistanceKm != nil && !back {
				c := at(*u.RemovedOn)
				text := fmt.Sprintf("%s after %.0f km", p.As(u).Label(), *u.DistanceKm)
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
		out = append(out, DiaryLine{On: day, Kind: "parts", Text: strings.Join(text, ". ")})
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
		out = append(out, DiaryLine{On: r.On, Kind: "ride", Text: strings.Join(text, ": "), Km: &km})
	}
	slices.SortFunc(out, func(a, b DiaryLine) int {
		return cmp.Or(b.On.Compare(a.On), cmp.Compare(a.Kind, b.Kind), cmp.Compare(b.ServiceID, a.ServiceID), cmp.Compare(b.EntryID, a.EntryID), cmp.Compare(a.Text, b.Text))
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
func Years(bike string, known []Logged, visits []Visit) []Year {
	years := map[int]*Year{}
	at := func(on time.Time) *Year {
		if years[on.Year()] == nil {
			years[on.Year()] = &Year{Year: on.Year()}
		}
		return years[on.Year()]
	}
	points := dated(bike, known)
	for _, l := range points {
		at(*l.On)
	}
	for _, v := range visits {
		if v.Bike != bike {
			continue
		}
		y := at(v.DoneOn)
		y.Services++
		if v.Cost != nil {
			y.Cost = cents(y.Cost + *v.Cost)
		}
	}
	var out []Year
	for _, y := range years {
		start := time.Date(y.Year, 1, 1, 0, 0, 0, 0, time.UTC)
		if s := ridden(points, start, start.AddDate(1, 0, 0)); s != nil {
			y.Km, y.From, y.To = &s.Km, &s.From, &s.To
		}
		out = append(out, *y)
	}
	slices.SortFunc(out, func(a, b Year) int { return cmp.Compare(b.Year, a.Year) })
	return out
}

// Span is what a bike rode between two odometers.
type Span struct {
	From, To time.Time
	Km       float64
}

// dated picks the odometers of a bike that have a date, oldest first.
func dated(bike string, known []Logged) []Logged {
	return slices.DeleteFunc(ofBike(bike, known), func(l Logged) bool { return l.On == nil })
}

// ridden is what a bike rode in a period: from the odometer known nearest to its
// start, to the last one in it. It returns nil if they don't tell.
func ridden(points []Logged, start, end time.Time) *Span {
	var first, last *Logged
	for i, p := range points {
		if !p.On.Before(end) {
			break
		}
		if first == nil || p.On.Sub(start).Abs() < first.On.Sub(start).Abs() {
			first = &points[i]
		}
		if !p.On.Before(start) {
			last = &points[i]
		}
	}
	if first == nil || last == nil || !last.On.After(*first.On) || last.Km < first.Km {
		return nil
	}
	return &Span{*first.On, *last.On, last.Km - first.Km}
}

// Months sums up what a bike rode in each month, newest first. As readings
// seldom fall on the first of a month, each comes with its days.
func Months(bike string, known []Logged) []Span {
	points := dated(bike, known)
	var out []Span
	var done time.Time
	for _, p := range points {
		start := time.Date(p.On.Year(), p.On.Month(), 1, 0, 0, 0, 0, time.UTC)
		if start.Equal(done) {
			continue
		}
		done = start
		if s := ridden(points, start, start.AddDate(0, 1, 0)); s != nil {
			out = append(out, *s)
		}
	}
	slices.Reverse(out)
	return out
}

const (
	paceDays    = 90 // how far back rides say how much someone rides now
	paceMinDays = 14
)

// Pace is how many km a day a bike has done lately, or 0 if that is unknown.
func Pace(bike string, known []Logged, today time.Time) float64 {
	points := slices.DeleteFunc(dated(bike, known), func(l Logged) bool {
		ago := DaysBetween(*l.On, today)
		return ago > paceDays || ago < 0
	})
	if len(points) < 2 {
		return 0
	}
	first, last := points[0], points[len(points)-1]
	days := DaysBetween(*first.On, *last.On)
	if days < paceMinDays || last.Km < first.Km {
		return 0
	}
	return (last.Km - first.Km) / float64(days)
}
