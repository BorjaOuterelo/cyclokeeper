package maintenance

import (
	"errors"
	"slices"
	"time"
)

// RideHours is the riding time on a bike after one day, up to and including
// another. Stretches that follow each other add up, so each hour is asked for
// only once.
type RideHours struct {
	Bike         string
	Since, Until time.Time
	Hours        float64
}

// Validate reports whether the hours fit in those days.
func (h RideHours) Validate() error {
	days := DaysBetween(h.Since, h.Until)
	if days <= 0 {
		return errors.New("hours_since must be a day before the date of the reading")
	}
	if !(h.Hours >= 0 && h.Hours <= 24*float64(days)) {
		return errors.New("the riding hours cannot be negative, or more than those days have")
	}
	return nil
}

// HoursSince adds up the riding hours known after a day, and says up to which day
// they go: that same day if nothing is known.
func HoursSince(all []RideHours, bike string, since time.Time) (hours float64, until time.Time) {
	since = time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, time.UTC)
	all = slices.Clone(all)
	slices.SortStableFunc(all, func(a, b RideHours) int { return a.Since.Compare(b.Since) })
	known := map[time.Time]float64{since: 0} // hours from since up to a day
	until = since
	for _, h := range all { // by start, so what leads to one comes before it
		before, ok := known[h.Since]
		if !ok || odometerKey(h.Bike) != odometerKey(bike) {
			continue
		}
		if have, ok := known[h.Until]; !ok || before+h.Hours > have {
			known[h.Until] = before + h.Hours
		}
		if h.Until.After(until) {
			until = h.Until
		}
	}
	return known[until], until
}

// HoursKnown is what can be said of the riding hours after a day: those that were
// saved, and those of saved rides since. The day up to which none is missing
// comes with it. Both are nil if nothing is known.
func HoursKnown(all []RideHours, rides []Ride, bike string, since time.Time) (*float64, *time.Time) {
	hours, until := HoursSince(all, bike, since)
	hours = max(hours+RiddenHours(rides, bike, &until), RiddenHours(rides, bike, &since))
	if hours == 0 && !until.After(since) {
		return nil, nil
	}
	return &hours, &until
}

// RiddenHours adds up the hours of the saved rides on a bike after a day. As not
// every ride needs to be saved, it was at least that much.
func RiddenHours(rides []Ride, bike string, after *time.Time) float64 {
	var hours float64
	for _, r := range rides {
		if r.Bike == bike && r.within(after, nil) {
			hours += r.Hours
		}
	}
	return hours
}
