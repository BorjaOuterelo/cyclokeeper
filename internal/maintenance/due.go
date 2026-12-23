// Package maintenance holds the rules that decide when a recurring job is due.
// It knows nothing about storage, HTTP or MCP.
package maintenance

import (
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
}

// Validate reports whether the job can be scheduled.
func (j Job) Validate() error {
	if strings.TrimSpace(j.Name) == "" {
		return errors.New("job name is required")
	}
	for _, v := range []float64{j.EveryKm, j.EveryHours, float64(j.EveryDays)} {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("intervals must be positive numbers")
		}
	}
	if j.EveryKm == 0 && j.EveryHours == 0 && j.EveryDays == 0 {
		return errors.New("a job needs at least one interval: km, hours or days")
	}
	if j.PartType != "" && j.EveryHours > 0 {
		return errors.New("a job that follows a part can count km and days, not hours")
	}
	return nil
}

// Service is one time a job was done.
type Service struct {
	ID         int64
	Bike       string
	Job        string
	DoneOn     time.Time
	OdometerKm *float64
	Cost       *float64
	Note       string
	PartID     *int64   // set when the job follows a part
	PartKm     *float64 // the part's total km when it was done
	Part       string   // the part's label, filled in when reading
	TrainerKm  *float64 // the trainer's odometer, only used to work out PartKm and not kept
}

// Reading is the usage known right now. Nil means unknown.
type Reading struct {
	OdometerKm *float64 // total km on the bike
	Hours      *float64 // riding hours since the job was last done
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
}

// Evaluate works out the state of a job. last is nil if it was never done.
func Evaluate(j Job, last *Service, r Reading, today time.Time) Result {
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
		switch {
		case last.OdometerKm == nil:
			need("the last service has no odometer reading")
		case r.OdometerKm == nil:
			need("current odometer of %s in km", j.Bike)
		case *r.OdometerKm < *last.OdometerKm:
			need("odometer reading %.0f km is below the %.0f km logged at the last service; check it", *r.OdometerKm, *last.OdometerKm)
		default:
			measure(*r.OdometerKm-*last.OdometerKm, j.EveryKm, "km")
		}
	}
	if j.EveryHours > 0 {
		if r.Hours == nil {
			need("riding hours on %s since %s", j.Bike, last.DoneOn.Format(DateLayout))
		} else {
			measure(*r.Hours, j.EveryHours, "h")
		}
	}
	if j.EveryDays > 0 {
		days := daysBetween(last.DoneOn, today)
		res.Usage = append(res.Usage, fmt.Sprintf("%d of %d days", days, j.EveryDays))
		switch left := j.EveryDays - days; {
		case left <= 0:
			raise(Due)
		// Short intervals would otherwise be "soon" from the first day.
		case left <= min(soonDays, j.EveryDays/4):
			raise(Soon)
		}
	}
	return res
}

// daysBetween counts calendar days, ignoring clock changes.
func daysBetween(from, to time.Time) int {
	utc := func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
	return int(utc(to).Sub(utc(from)).Hours() / 24)
}
