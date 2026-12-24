package maintenance

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Measurement is a value that was read or set, such as chain wear 0.3 %.
type Measurement struct {
	What  string  `json:"what" jsonschema:"what was measured, always worded the same way, such as chain wear, rear pad or front pressure"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit,omitempty" jsonschema:"such as %, mm, bar or ml"`
}

// Validate reports whether the measurement says something.
func (m Measurement) Validate() error {
	if strings.TrimSpace(m.What) == "" || math.IsNaN(m.Value) || math.IsInf(m.Value, 0) {
		return errors.New("a measurement needs a name and a number")
	}
	return nil
}

func (m Measurement) String() string {
	return strings.TrimSpace(m.What + " " + number(m.Value) + " " + m.Unit)
}

func number(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// Measured is a measurement with its day, and the bike or part it was taken on.
type Measured struct {
	Measurement
	ID        int64
	Bike      string // empty for a part that was on no bike
	PartID    *int64
	Part      string // the part's label
	On        time.Time
	ServiceID int64 // 0 if it was no part of a service
}

// About says if the name of the measurement has all the words of a subject.
func (m Measured) About(subject string) bool { return hasWords(m.What, subject) }

// WornType is the type of part whose wear a measurement gives, going by its name,
// such as "chain wear" or "rear pad thickness". It is empty if the name doesn't
// say, and for what is set on a bike and outlasts a part, such as a pressure.
func WornType(what string) string {
	words := strings.Fields(strings.ToLower(what))
	if len(words) < 2 || !slices.Contains([]string{"wear", "stretch", "elongation", "thickness"}, words[len(words)-1]) {
		return ""
	}
	types, err := PartTypesLike(strings.Join(words[:len(words)-1], " "))
	if err != nil || len(types) != 1 {
		return ""
	}
	return types[0]
}

// Latest finds the measurement that the limit of a job goes by: the last one on
// the part that the job follows or, without a part, on the bike. If there are
// several of that day, such as in several places of a chain, the worst counts.
func Latest(all []Measured, j Job, p *Part) *Measured {
	var latest *Measured
	for i, m := range all {
		if j.Measure == "" || !sameName(m.What, j.Measure) || !j.concerns(m, p) {
			continue
		}
		if latest == nil || m.On.After(latest.On) || (m.On.Equal(latest.On) && j.past(m.Value) > j.past(latest.Value)) {
			latest = &all[i]
		}
	}
	return latest
}

func (j Job) concerns(m Measured, p *Part) bool {
	switch {
	case p == nil:
		return m.Bike == j.Bike
	case m.PartID != nil:
		return *m.PartID == p.ID
	}
	// Noted for the bike only: it was this part if it was on by then.
	return m.Bike == j.Bike && slices.ContainsFunc(p.Uses, func(u Use) bool {
		return u.Bike == m.Bike && u.DistanceKm == nil && (u.FittedOn == nil || !m.On.Before(*u.FittedOn))
	})
}

func sameName(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

// past is how far a value is beyond the limit. Below zero it is within.
func (j Job) past(v float64) float64 {
	out := math.Inf(-1)
	if j.AtMost != nil {
		out = v - *j.AtMost
	}
	if j.AtLeast != nil {
		out = max(out, *j.AtLeast-v)
	}
	return out
}

// near says if a value is close to its limit. In a range it always would be.
func (j Job) near(v float64) bool {
	switch {
	case j.AtMost != nil && j.AtLeast != nil:
		return false
	case j.AtMost != nil:
		return v >= *j.AtMost*soonFraction
	case j.AtLeast != nil:
		return v*soonFraction <= *j.AtLeast
	}
	return false
}

// limit puts the limit in words, with whose figure it is.
func (j Job) limit() string {
	var out string
	switch {
	case j.AtMost != nil && j.AtLeast != nil:
		out = fmt.Sprintf("between %s and %s", number(*j.AtLeast), number(*j.AtMost))
	case j.AtMost != nil:
		out = "at most " + number(*j.AtMost)
	case j.AtLeast != nil:
		out = "at least " + number(*j.AtLeast)
	}
	out = strings.TrimSpace(out + " " + j.LimitUnit)
	if j.FiguresFrom != "" {
		out += " (" + j.FiguresFrom + ")"
	}
	return out
}

func (j Job) against(m Measured) string {
	return fmt.Sprintf("%s on %s, limit %s", m, m.On.Format(DateLayout), j.limit())
}

// Worn says why a part is past the limit of a job, or nothing if it is not.
func (j Job) Worn(m *Measured) string {
	if m == nil || !sameName(m.Unit, j.LimitUnit) || j.past(m.Value) < 0 {
		return ""
	}
	return j.against(*m)
}

// WithLimit makes a job due if the latest measurement is past its limit,
// whatever its interval says. lastDone is when the job was last done. How long a
// good measurement stands is up to the interval, which says when to measure again.
func (r Result) WithLimit(j Job, m *Measured, lastDone *time.Time) Result {
	if m == nil {
		return r
	}
	if !sameName(m.Unit, j.LimitUnit) {
		return r.Without([]string{fmt.Sprintf("a measurement of %s in %q; the last one, on %s, is in %q", j.Measure, j.LimitUnit, m.On.Format(DateLayout), m.Unit)})
	}
	r.Usage = append(slices.Clone(r.Usage), j.against(*m))
	switch {
	case j.past(m.Value) >= 0 && lastDone != nil && m.On.Before(*lastDone):
		// It may have been put right, but nobody has said so.
		return r.Without([]string{fmt.Sprintf("a new measurement of %s; the last one was past the limit, and the job was done since", j.Measure)})
	case j.past(m.Value) >= 0:
		r.Status = Due
	case j.near(m.Value) && Soon.Rank() < r.Status.Rank():
		r.Status = Soon
	}
	return r
}
