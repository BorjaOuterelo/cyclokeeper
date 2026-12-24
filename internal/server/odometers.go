package server

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

type readingIn struct {
	Bike       string   `json:"bike" jsonschema:"the bike's name in the log"`
	Km         *float64 `json:"km,omitempty" jsonschema:"total distance on the bike, in km"`
	Hours      *float64 `json:"hours,omitempty" jsonschema:"only if a job asks for riding hours: the moving time of all rides on the bike after hours_since, up to and including date. The saved hours add up, so give only the new ones"`
	HoursSince string   `json:"hours_since,omitempty" jsonschema:"with hours: the day that the job asks from, YYYY-MM-DD"`
	Date       string   `json:"date,omitempty" jsonschema:"day it showed that, YYYY-MM-DD; today if omitted"`
	Source     string   `json:"source,omitempty" jsonschema:"where it comes from, such as a ride app, a bike computer or the user"`
	Remove     bool     `json:"remove,omitempty" jsonschema:"true removes the km of that day or, with hours_since, the hours"`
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

func toReadingsOut(in []maintenance.Logged) []readingOut {
	out := []readingOut{}
	for _, l := range in {
		out = append(out, readingOut{l.Bike, dateString(l.On), *round(l.Km), l.Source})
	}
	return out
}

type saveOdometersOut struct {
	Odometers  []readingOut `json:"odometers" jsonschema:"the latest saved reading of each bike"`
	Due        []dueOut     `json:"due" jsonschema:"every job that is not fine with these readings, most urgent first, so there is no need for list_due"`
	Fine       int          `json:"fine" jsonschema:"how many other jobs are fine"`
	Todos      []todoOut    `json:"todos,omitempty" jsonschema:"what is still to be done or bought, most urgent first"`
	Warranties []string     `json:"warranties_ending,omitempty" jsonschema:"warranties that end within a month; tell the user, in case there is something to claim"`
	Warnings   []string     `json:"warnings,omitempty" jsonschema:"odometers in the log that contradict each other; tell the user and offer to correct the wrong one"`
	askOut
}

func (t *tools) saveOdometers(ctx context.Context, _ *mcp.CallToolRequest, in saveOdometersIn) (*mcp.CallToolResult, saveOdometersOut, error) {
	if len(in.Readings) == 0 {
		return nil, saveOdometersOut{}, errors.New("give at least one reading")
	}
	var changes []store.OdometerChange
	for _, r := range in.Readings {
		on, err := t.dateOrToday(r.Date)
		if err != nil {
			return nil, saveOdometersOut{}, err
		}
		since, err := t.optionalDate(r.HoursSince)
		if err != nil {
			return nil, saveOdometersOut{}, err
		}
		changes = append(changes, store.OdometerChange{Bike: r.Bike, On: on, Km: r.Km, Hours: r.Hours, HoursSince: since, Source: r.Source, Remove: r.Remove})
	}
	if err := t.store.SaveOdometers(ctx, changes); err != nil {
		return nil, saveOdometersOut{}, err
	}
	all, err := t.store.Odometers(ctx, "", nil)
	if err != nil {
		return nil, saveOdometersOut{}, err
	}
	// The latest of each bike, which is what the other tools now use.
	var latest []maintenance.Logged
	for i, l := range all {
		if i+1 == len(all) || all[i+1].Bike != l.Bike {
			latest = append(latest, l)
		}
	}
	l, err := t.readLogbook(ctx, nil, nil)
	if err != nil {
		return nil, saveOdometersOut{}, err
	}
	due := l.answer(nil)
	out := saveOdometersOut{Odometers: toReadingsOut(latest), Due: []dueOut{}, Todos: due.Todos, Warranties: due.Warranties, askOut: due.askOut}
	for _, d := range due.Jobs {
		if d.Status == string(maintenance.OK) {
			out.Fine++
		} else {
			out.Due = append(out.Due, d)
		}
	}
	out.Warnings = savedWarnings(changes, l.known.log)
	return nil, out, nil
}

// savedWarnings tells what a saved reading contradicts, such as a service with a
// wrong odometer. Older mistakes that no longer matter are left out.
func savedWarnings(changes []store.OdometerChange, log []maintenance.Logged) []string {
	var saved []maintenance.Logged
	for _, c := range changes {
		if c.Km == nil || c.Remove {
			continue
		}
		saved = append(saved, maintenance.Logged{Bike: c.Bike, Km: *c.Km, On: &c.On})
	}
	found := maintenance.ClashesWith(saved, log)
	for _, l := range saved {
		if d := maintenance.Doubt(l.Bike, log); d != nil {
			found = append(found, *d)
		}
	}
	return clashTexts(found)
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
	Bike  string `json:"bike,omitempty" jsonschema:"the bike's name in the log; all if omitted"`
	Since string `json:"since,omitempty" jsonschema:"first day, YYYY-MM-DD"`
}

type monthOut struct {
	Bike  string  `json:"bike"`
	Month string  `json:"month" jsonschema:"YYYY-MM"`
	Km    float64 `json:"km" jsonschema:"km between the odometers of from and to, which may not be the first and last day of the month"`
	From  string  `json:"from"`
	To    string  `json:"to"`
}

type hoursOut struct {
	Bike  string  `json:"bike"`
	Since string  `json:"hours_since"`
	Until string  `json:"date"`
	Hours float64 `json:"hours"`
}

type odometersOut struct {
	Odometers []readingOut `json:"odometers"`
	Hours     []hoursOut   `json:"hours,omitempty" jsonschema:"riding hours after one day, up to and including another"`
	Months    []monthOut   `json:"months,omitempty" jsonschema:"km of each month, newest first, also from the odometers of services and parts"`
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
	if err != nil {
		return nil, odometersOut{}, err
	}
	out := odometersOut{Odometers: toReadingsOut(found)}
	hours, err := t.store.RideHours(ctx)
	if err != nil {
		return nil, out, err
	}
	for _, h := range hours {
		if (in.Bike == "" || key(h.Bike) == key(in.Bike)) && (since == nil || !h.Until.Before(*since)) {
			out.Hours = append(out.Hours, hoursOut{h.Bike, dateString(&h.Since), dateString(&h.Until), *round(h.Hours)})
		}
	}
	log, err := t.store.KnownOdometers(ctx)
	for _, b := range bikes {
		if in.Bike != "" && key(b.Name) != key(in.Bike) {
			continue
		}
		for _, m := range maintenance.Months(b.Name, log) {
			if since == nil || !m.To.Before(*since) {
				out.Months = append(out.Months, monthOut{b.Name, m.To.Format("2006-01"), *round(m.Km), dateString(&m.From), dateString(&m.To)})
			}
		}
	}
	return nil, out, err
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
