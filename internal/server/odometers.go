package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

type readingIn struct {
	Bike   string   `json:"bike" jsonschema:"bike name from list_jobs"`
	Km     *float64 `json:"km,omitempty" jsonschema:"total distance on the bike, in km"`
	Date   string   `json:"date,omitempty" jsonschema:"day it showed that, YYYY-MM-DD; today if omitted"`
	Source string   `json:"source,omitempty" jsonschema:"where it comes from, such as a ride app, a bike computer or the user"`
	Remove bool     `json:"remove,omitempty" jsonschema:"true removes the reading of that day"`
}

type saveOdometersIn struct {
	Readings []readingIn `json:"readings"`
}

type readingOut struct {
	Bike   string  `json:"bike"`
	Date   string  `json:"date"`
	Km     float64 `json:"km"`
	Source string  `json:"source,omitempty"`
}

type odometersOut struct {
	Odometers []readingOut `json:"odometers"`
	Warnings  []string     `json:"warnings,omitempty" jsonschema:"odometers in the log that contradict each other; tell the user and offer to correct the wrong one"`
}

func toReadingsOut(in []maintenance.Logged) odometersOut {
	out := odometersOut{Odometers: []readingOut{}}
	for _, l := range in {
		out.Odometers = append(out.Odometers, readingOut{l.Bike, dateString(l.On), *round(l.Km), l.Source})
	}
	return out
}

func (t *tools) saveOdometers(ctx context.Context, _ *mcp.CallToolRequest, in saveOdometersIn) (*mcp.CallToolResult, odometersOut, error) {
	if len(in.Readings) == 0 {
		return nil, odometersOut{}, errors.New("give at least one reading")
	}
	var changes []store.OdometerChange
	for _, r := range in.Readings {
		on, err := t.dateOrToday(r.Date)
		if err != nil {
			return nil, odometersOut{}, err
		}
		c := store.OdometerChange{Bike: r.Bike, On: on, Source: r.Source, Remove: r.Remove}
		if r.Km != nil {
			c.Km = *r.Km
		} else if !r.Remove {
			return nil, odometersOut{}, fmt.Errorf("the reading of %s needs km", r.Bike)
		}
		changes = append(changes, c)
	}
	if err := t.store.SaveOdometers(ctx, changes); err != nil {
		return nil, odometersOut{}, err
	}
	all, err := t.store.Odometers(ctx, "", nil)
	if err != nil {
		return nil, odometersOut{}, err
	}
	// The latest of each bike, which is what the other tools now use.
	var latest []maintenance.Logged
	for i, l := range all {
		if i+1 == len(all) || all[i+1].Bike != l.Bike {
			latest = append(latest, l)
		}
	}
	out := toReadingsOut(latest)
	out.Warnings, err = t.savedWarnings(ctx, changes)
	return nil, out, err
}

// savedWarnings tells what a saved reading contradicts, such as a service with a
// wrong odometer. Older mistakes that no longer matter are left out.
func (t *tools) savedWarnings(ctx context.Context, changes []store.OdometerChange) ([]string, error) {
	log, err := t.store.KnownOdometers(ctx)
	if err != nil {
		return nil, err
	}
	var saved []maintenance.Logged
	for _, c := range changes {
		saved = append(saved, maintenance.Logged{Bike: c.Bike, Km: c.Km, On: &c.On})
	}
	found := maintenance.ClashesWith(saved, log)
	for _, l := range saved {
		if d := maintenance.Doubt(l.Bike, log); d != nil {
			found = append(found, *d)
		}
	}
	return clashTexts(found), nil
}

func clashTexts(found []maintenance.Clash) []string {
	var out []string
	for _, c := range found {
		if text := c.String(); !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}

type listOdometersIn struct {
	Bike  string `json:"bike,omitempty" jsonschema:"bike name from list_jobs; all if omitted"`
	Since string `json:"since,omitempty" jsonschema:"first day, YYYY-MM-DD"`
}

func (t *tools) listOdometers(ctx context.Context, _ *mcp.CallToolRequest, in listOdometersIn) (*mcp.CallToolResult, odometersOut, error) {
	since, err := t.optionalDate(in.Since)
	if err != nil {
		return nil, odometersOut{}, err
	}
	bikes, err := t.store.Bikes(ctx)
	if err != nil {
		return nil, odometersOut{}, err
	}
	if in.Bike != "" {
		if _, err := readOdometers([]odometerIn{{Bike: in.Bike}}, bikes); err != nil {
			return nil, odometersOut{}, err
		}
	}
	found, err := t.store.Odometers(ctx, in.Bike, since)
	return nil, toReadingsOut(found), err
}

// knownOdometers is what to count with: the readings given or saved today, and
// for the other bikes the last one known.
type knownOdometers struct {
	current maintenance.Odometers
	all     maintenance.Odometers
	old     []maintenance.Logged // those in all that are not in current
	log     []maintenance.Logged // every odometer in the log
	doubts  []maintenance.Clash  // why the last one of a bike may be wrong
}

func (t *tools) known(ctx context.Context, given maintenance.Odometers, bikes []store.Bike) (knownOdometers, error) {
	k := knownOdometers{current: maintenance.Odometers{}, all: maintenance.Odometers{}}
	var err error
	if k.log, err = t.store.KnownOdometers(ctx); err != nil {
		return k, err
	}
	today, err := t.dateOrToday("")
	if err != nil {
		return k, err
	}
	for _, b := range bikes {
		log := k.log
		km := given.Get(b.Name)
		if km != nil {
			log = append(slices.Clone(log), maintenance.Logged{Bike: b.Name, Km: *km, On: &today, Record: "given now"})
		}
		if d := maintenance.Doubt(b.Name, log); d != nil && !b.Retired {
			k.doubts = append(k.doubts, *d)
		}
		if km != nil {
			k.current.Set(b.Name, *km)
			k.all.Set(b.Name, *km)
			continue
		}
		last := maintenance.LastLogged(b.Name, k.log)
		if last == nil {
			continue
		}
		last.Bike = b.Name
		k.all.Set(b.Name, last.Km)
		if days, ok := last.Age(today); ok && days <= 0 {
			k.current.Set(b.Name, last.Km)
		} else {
			k.old = append(k.old, *last)
		}
	}
	return k, nil
}

// oldOf picks the old readings of some bikes.
func (k knownOdometers) oldOf(bikes ...string) []maintenance.Logged {
	var out []maintenance.Logged
	for _, l := range k.old {
		if slices.Contains(bikes, l.Bike) {
			out = append(out, l)
		}
	}
	return out
}

// doubtsOf says why the km of some bikes may be wrong.
func (k knownOdometers) doubtsOf(bikes ...string) []string {
	var found []maintenance.Clash
	for _, d := range k.doubts {
		if slices.ContainsFunc(bikes, func(b string) bool { return key(b) == key(d.After.Bike) }) {
			found = append(found, d)
		}
	}
	return clashTexts(found)
}

// bikesNow are the bikes whose odometer a part's km depend on.
func bikesNow(p maintenance.Part) []string {
	var out []string
	for _, u := range p.Uses {
		if u.DistanceKm == nil {
			out = append(out, u.Bike)
		}
	}
	return out
}

// asOf says how old the km in an answer are: the date of its oldest reading, or
// nothing if they are of today.
func asOf(old []maintenance.Logged) string {
	var oldest *time.Time
	for _, l := range old {
		if l.On == nil {
			return "unknown date"
		}
		if oldest == nil || l.On.Before(*oldest) {
			oldest = l.On
		}
	}
	return dateString(oldest)
}
