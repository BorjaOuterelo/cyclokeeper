package maintenance

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// EntryKinds say what a diary entry is about.
var EntryKinds = []string{"crash", "race", "trip", "purchase", "bike fit", "note"}

// Entry is something that the rider writes in the diary and that is no service,
// part or ride.
type Entry struct {
	ID         int64
	Bike       string // empty if it is about no bike in particular
	PartID     *int64
	Part       string // the part's label, filled in when reading
	On         time.Time
	Kind       string
	What       string
	OdometerKm *float64
	Cost       *float64
	Link       string // where a receipt, photo or document is
}

// Validate reports whether the entry makes sense.
func (e Entry) Validate() error {
	switch {
	case strings.TrimSpace(e.What) == "":
		return errors.New("say what happened")
	case !slices.Contains(EntryKinds, e.Kind):
		return fmt.Errorf("unknown kind of entry %q; use one of: %s", e.Kind, strings.Join(EntryKinds, ", "))
	case e.OdometerKm != nil && e.Bike == "":
		return errors.New("an odometer needs a bike")
	case (e.OdometerKm != nil && !(*e.OdometerKm >= 0)) || (e.Cost != nil && !(*e.Cost >= 0)):
		return errors.New("odometer and cost cannot be negative")
	}
	return nil
}

// Doubt says why the cost of an entry may be counted twice.
func (e Entry) Doubt(parts []Part) string {
	if e.Cost == nil || e.PartID == nil {
		return ""
	}
	i := slices.IndexFunc(parts, func(p Part) bool { return p.ID == *e.PartID })
	if i < 0 || parts[i].Price == nil {
		return ""
	}
	return fmt.Sprintf("%s has a price of its own; if the cost of this entry is that price, clear the cost, or it counts twice", parts[i].Label())
}

// CrashChecks are the to-dos that a crash calls for.
func CrashChecks(crash Entry) []Todo {
	return []Todo{
		{Bike: crash.Bike, What: "Check after the crash: cracks in frame, fork, handlebar, stem and seatpost; wheels, brakes and derailleur hanger", DueOn: &crash.On, AddedOn: crash.On},
		{What: "Replace the helmet if it took a hit in the crash", Buy: true, DueOn: &crash.On, AddedOn: crash.On},
	}
}

// About says if the entry is of that kind, or has all the words of a subject.
func (e Entry) About(subject string) bool {
	return sameName(subject, e.Kind) || hasWords(e.What+" "+e.Part, subject)
}

func hasWords(text, subject string) bool {
	want, have := keywords(subject), keywords(text)
	return len(want) > 0 && !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(have, w) })
}
