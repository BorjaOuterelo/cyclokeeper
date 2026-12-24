package maintenance

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Todo is something to do or buy once, such as advice from a workshop. What
// comes back every so many km or days is a Job.
type Todo struct {
	ID        int64
	Bike      string // empty if it is for no bike in particular, such as a helmet
	PartID    *int64
	Part      string // the part's label, filled in when reading
	ServiceID *int64 // the service that advised it
	EntryID   *int64 // the diary entry that called for it, such as a crash
	What      string
	Buy       bool
	DueOn     *time.Time // whichever comes first; without either it is for some day
	DueKm     *float64   // the bike's odometer
	AddedOn   time.Time
	DoneOn    *time.Time
}

// Validate reports whether the to-do makes sense.
func (t Todo) Validate() error {
	switch {
	case strings.TrimSpace(t.What) == "":
		return errors.New("say what is to be done or bought")
	case t.DueKm != nil && !(*t.DueKm >= 0):
		return errors.New("the odometer cannot be negative")
	case t.DueKm != nil && t.Bike == "":
		return errors.New("a to-do with km needs a bike, as they are its odometer")
	}
	return nil
}

const (
	todoSoonDays = 14
	todoSoonKm   = 100
)

// Evaluate says how urgent it is. OK means that it can wait.
func (t Todo) Evaluate(odometerKm *float64, today time.Time) Result {
	res := Result{Status: OK}
	raise := func(due, soon bool) {
		switch {
		case due:
			res.Status = Due
		case soon && res.Status != Due:
			res.Status = Soon
		}
	}
	if t.DueOn != nil {
		left := DaysBetween(today, *t.DueOn)
		res.LeftDays = &left
		raise(left <= 0, left <= todoSoonDays)
	}
	switch {
	case t.DueKm == nil:
	case odometerKm == nil:
		return res.Without([]string{fmt.Sprintf("current odometer of %s in km", t.Bike)})
	default:
		left := *t.DueKm - *odometerKm
		res.LeftKm = &left
		raise(left <= 0, left <= todoSoonKm)
	}
	return res
}

// Words in a to-do that say nothing about which part or job it is about.
var todoFiller = keywords("buy get order fit new next replace replacement change with for some")

// TodosDoneBy picks the open to-dos that some work on a bike may have settled,
// so that the rider can be asked. names are the jobs, titles or types of part.
func TodosDoneBy(todos []Todo, bike string, partID int64, names ...string) []Todo {
	subject := func(s string) string {
		return strings.Join(slices.DeleteFunc(keywords(s), func(w string) bool { return slices.Contains(todoFiller, w) }), " ")
	}
	var out []Todo
	for _, t := range todos {
		if t.DoneOn != nil || (t.Bike != "" && t.Bike != bike) {
			continue
		}
		about := subject(t.What)
		if (t.PartID != nil && *t.PartID == partID) || slices.ContainsFunc(names, func(n string) bool {
			done := subject(n)
			return done != "" && (done == about || len(SimilarNames(done, []string{about})) > 0)
		}) {
			out = append(out, t)
		}
	}
	return out
}
