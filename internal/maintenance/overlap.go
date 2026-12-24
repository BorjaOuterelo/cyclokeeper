package maintenance

import (
	"fmt"
	"time"
)

// Overlap is a time when a bike had two parts of the same type, which cannot
// be: the km of those days are counted twice.
type Overlap struct {
	A, B  Part // the same part if two of its own uses overlap
	Bike  string
	From  time.Time
	Until *time.Time // nil if it still goes on
}

func (o Overlap) String() string {
	until := "now"
	if o.Until != nil {
		until = o.Until.Format(DateLayout)
	}
	from := o.From.Format(DateLayout)
	if o.A.ID == o.B.ID {
		return fmt.Sprintf("%s is on %s twice from %s to %s, so those km are counted twice", o.A.Label(), o.Bike, from, until)
	}
	return fmt.Sprintf("%s and %s were both on %s from %s to %s, so those km are counted twice", o.A.Label(), o.B.Label(), o.Bike, from, until)
}

// Overlaps finds them. A part may come off on the day the next one goes on.
// Stretches with an unknown date are left out, as nothing can be said of them.
func Overlaps(parts []Part) []Overlap {
	type stretch struct {
		part Part
		Use
	}
	var all []stretch
	for _, p := range parts {
		for _, u := range p.Uses {
			if u.FittedOn != nil && (u.RemovedOn != nil || u.DistanceKm == nil) {
				all = append(all, stretch{p.As(u), u})
			}
		}
	}
	var out []Overlap
	for i, a := range all {
		for _, b := range all[i+1:] {
			// A part cannot be in two places of a bike either.
			samePlace := a.part.Slot() == b.part.Slot() || a.part.ID == b.part.ID
			if !samePlace || a.Bike != b.Bike {
				continue
			}
			from, until := *a.FittedOn, a.RemovedOn
			if b.FittedOn.After(from) {
				from = *b.FittedOn
			}
			if until == nil || (b.RemovedOn != nil && b.RemovedOn.Before(*until)) {
				until = b.RemovedOn
			}
			if until == nil || from.Before(*until) {
				out = append(out, Overlap{A: a.part, B: b.part, Bike: a.Bike, From: from, Until: until})
			}
		}
	}
	return out
}
