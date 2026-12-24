// Package maintenance holds the rules that decide when a recurring job is due.
// It knows nothing about storage, HTTP or MCP.
package maintenance

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// DateLayout is the format of every calendar date in cyclokeeper.
const DateLayout = "2006-01-02"

const (
	soonFraction = 0.9 // a km or hours interval is "soon" from 90% used
	soonDays     = 7   // a calendar interval is "soon" in its last week
)

// Job is a recurring task on one bike. A zero interval is not used. When a job
// has several intervals, whichever runs out first makes it due.
type Job struct {
	ID         int64
	Bike       string
	Name       string
	EveryKm    float64
	EveryHours float64
	EveryDays  int
	Notes      string
	Paused     bool
	// PartType makes the job follow the part of this type fitted to the bike:
	// it counts that part's km, and each part keeps its own service record.
	PartType string
	// TopUpKm is how far a quick top-up, such as wax from a bottle, carries the
	// job. 0 means the job has no top-ups.
	TopUpKm float64
	// WetFactor is how many km each wet km counts for, such as 3 for waxing. 0
	// means that wet rides count like any other.
	WetFactor float64
	// StartOn and StartKm say where to count from while the job was never logged.
	StartOn *time.Time
	StartKm *float64
	// Measure names a measurement that makes the job due when it is past AtMost
	// or AtLeast, in LimitUnit, such as chain wear at most 0.5 %.
	Measure         string
	AtMost, AtLeast *float64
	LimitUnit       string
	// FiguresFrom says whose the intervals and limits are, such as the maker's.
	FiguresFrom string
}

// Validate reports whether the job can be scheduled.
func (j Job) Validate() error {
	if strings.TrimSpace(j.Name) == "" {
		return errors.New("job name is required")
	}
	for _, v := range []float64{j.EveryKm, j.EveryHours, float64(j.EveryDays), j.TopUpKm} {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("intervals must be positive numbers")
		}
	}
	limited := j.AtMost != nil || j.AtLeast != nil
	switch {
	case limited != (strings.TrimSpace(j.Measure) != ""):
		return errors.New("a limit needs both measure, the name of what is measured, and at_most or at_least")
	case j.AtMost != nil && j.AtLeast != nil && *j.AtLeast >= *j.AtMost:
		return errors.New("at_least must be below at_most")
	case limited && j.EveryKm == 0 && j.EveryHours == 0 && j.EveryDays == 0:
		return errors.New("a job with a limit needs an interval too, which says when to measure again: km, hours or days")
	case j.EveryKm == 0 && j.EveryHours == 0 && j.EveryDays == 0:
		return errors.New("a job needs at least one interval: km, hours or days")
	}
	if j.PartType != "" && j.EveryHours > 0 {
		return errors.New("a job that follows a part can count km and days, not hours")
	}
	if j.TopUpKm > j.EveryKm {
		return errors.New("top_up_km needs every_km, and cannot be longer than it")
	}
	if j.WetFactor != 0 && !(j.WetFactor >= 1 && j.WetFactor <= 10) {
		return errors.New("wet_factor must be between 1 and 10, or 0 to remove it")
	}
	if j.WetFactor != 0 && j.EveryKm == 0 {
		return errors.New("wet_factor needs every_km")
	}
	if j.StartKm != nil && !(*j.StartKm >= 0) {
		return errors.New("the starting km cannot be negative")
	}
	switch started := j.StartOn != nil || j.StartKm != nil; {
	case started && j.PartType != "":
		return errors.New("a job that follows a part already counts from when the part was new, so it needs no starting point")
	case started && j.StartOn == nil:
		return errors.New("a starting km needs a starting date")
	case started && j.EveryKm > 0 && j.StartKm == nil:
		return errors.New("this job counts km, so its starting point needs the odometer too")
	}
	return nil
}

// Service is the last time a job was done, as far as the next one depends on it.
type Service struct {
	DoneOn     time.Time
	OdometerKm *float64
	Lasts      float64 // how many times every_km it is good for, because of the wax used; 0 is once
}

// Reading is the usage known right now. Nil means unknown.
type Reading struct {
	OdometerKm *float64   // total km on the bike
	Hours      *float64   // riding hours since the job was last done
	HoursUpTo  *time.Time // the day up to which Hours goes; nil is today
	TopUpKm    *float64   // odometer at the latest top-up
	WetKm      float64    // km ridden wet since the job was last done
	TopUpWetKm float64    // the part of WetKm before the latest top-up
}

// Status says how urgent a job is.
type Status string

// Statuses, most urgent first.
const (
	Due          Status = "due"
	Soon         Status = "soon"
	NeedsReading Status = "needs_reading"
	NeverLogged  Status = "never_logged"
	OK           Status = "ok"
)

// Rank orders statuses, most urgent first.
func (s Status) Rank() int {
	for i, v := range []Status{Due, Soon, NeedsReading, NeverLogged, OK} {
		if s == v {
			return i
		}
	}
	return math.MaxInt
}

// Result is the state of one job.
type Result struct {
	Status  Status
	Usage   []string // one line per interval, e.g. "310 of 300 km"
	Missing []string // what is needed to finish the check
	// What is left of each interval until the job is due. Nil if it has no such
	// interval, or if that is unknown.
	LeftKm, LeftHours *float64
	LeftDays          *int
}

// Next says when a job that is not due yet will be: at which odometer of the
// bike, on which day, or after how many riding hours. Without the odometer, such
// as for a part used on two bikes, it gives the km left.
func (r Result) Next(odometerKm *float64, today time.Time) string {
	if r.Status == Due || len(r.Missing) > 0 {
		return ""
	}
	var when []string
	if r.LeftKm != nil {
		if odometerKm != nil {
			when = append(when, fmt.Sprintf("at %.0f km", *odometerKm+*r.LeftKm))
		} else {
			when = append(when, fmt.Sprintf("after %.0f more km", *r.LeftKm))
		}
	}
	if r.LeftHours != nil {
		when = append(when, fmt.Sprintf("after %.0f more riding hours", *r.LeftHours))
	}
	if r.LeftDays != nil {
		when = append(when, "on "+today.AddDate(0, 0, *r.LeftDays).Format(DateLayout))
	}
	out := strings.Join(when, " or ")
	if len(when) > 1 {
		out += ", whichever comes first"
	}
	return out
}

// Evaluate works out the state of a job. last is nil if it was never done.
func Evaluate(j Job, last *Service, r Reading, today time.Time) Result {
	if last == nil && j.StartOn != nil {
		last = &Service{DoneOn: *j.StartOn, OdometerKm: j.StartKm}
	}
	if last == nil {
		return Result{Status: NeverLogged, Missing: []string{"log when this job was last done"}}
	}
	res := Result{Status: OK}
	raise := func(s Status) {
		if s.Rank() < res.Status.Rank() {
			res.Status = s
		}
	}
	need := func(format string, args ...any) {
		res.Missing = append(res.Missing, fmt.Sprintf(format, args...))
		raise(NeedsReading)
	}
	measure := func(used, limit float64, unit string) {
		res.Usage = append(res.Usage, fmt.Sprintf("%.0f of %.0f %s", used, limit, unit))
		switch {
		case used >= limit:
			raise(Due)
		case used >= limit*soonFraction:
			raise(Soon)
		}
	}

	if j.EveryKm > 0 {
		var used float64
		ok := false
		if last.OdometerKm != nil && r.OdometerKm != nil {
			used, ok = Distance(*last.OdometerKm, *r.OdometerKm)
		}
		switch {
		case last.OdometerKm == nil:
			need("the last service has no odometer reading")
		case r.OdometerKm == nil:
			need("current odometer of %s in km", j.Bike)
		case !ok:
			need("odometer reading %.0f km is below the %.0f km logged at the last service; check it", *r.OdometerKm, *last.OdometerKm)
		default:
			every, unit := j.EveryKm*cmp.Or(last.Lasts, 1), "km"
			limit := every
			// Wet km count extra towards the job. The distance itself never changes.
			extra, wet := max(0, j.WetFactor-1), min(r.WetKm, used)
			if r.TopUpKm != nil && j.TopUpKm > 0 {
				// Top-ups buy time, but never more than one extra interval.
				atTopUp := *r.TopUpKm - *last.OdometerKm
				atTopUp += extra * min(r.TopUpWetKm, wet, max(0, atTopUp))
				limit = min(max(limit, atTopUp+j.TopUpKm), 2*limit)
			}
			if extra*wet > 0 {
				unit += fmt.Sprintf(" (%.0f ridden, %.0f of them wet)", used, wet)
			}
			if every != j.EveryKm {
				unit += fmt.Sprintf(", %g times the usual %g because of the wax used", last.Lasts, j.EveryKm)
			}
			if limit > every {
				unit += ", stretched by a top-up"
			}
			measure(used+extra*wet, limit, unit)
			left := limit - used - extra*wet
			res.LeftKm = &left
		}
	}
	if j.EveryHours > 0 {
		if r.Hours == nil {
			need("riding hours on %s since %s", j.Bike, last.DoneOn.Format(DateLayout))
		} else {
			measure(*r.Hours, j.EveryHours, "h")
			left := j.EveryHours - *r.Hours
			// Like an old odometer, old hours can say that it is due but not that it is fine.
			if r.HoursUpTo != nil && left > 0 && DaysBetween(*r.HoursUpTo, today) > 1 {
				need("riding hours on %s since %s", j.Bike, r.HoursUpTo.Format(DateLayout))
			}
			res.LeftHours = &left
		}
	}
	if j.EveryDays > 0 {
		days := DaysBetween(last.DoneOn, today)
		res.Usage = append(res.Usage, fmt.Sprintf("%d of %d days", days, j.EveryDays))
		left := j.EveryDays - days
		res.LeftDays = &left
		switch {
		case left <= 0:
			raise(Due)
		// Short intervals would otherwise be "soon" from the first day.
		case left <= min(soonDays, j.EveryDays/4):
			raise(Soon)
		}
	}
	return res
}

// DaysBetween counts calendar days, ignoring clock changes.
func DaysBetween(from, to time.Time) int {
	utc := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
	return int(utc(to).Sub(utc(from)).Hours() / 24)
}
