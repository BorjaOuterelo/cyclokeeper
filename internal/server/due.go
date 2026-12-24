package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

type plannedIn struct {
	Bike  string   `json:"bike" jsonschema:"bike name from list_jobs"`
	Km    float64  `json:"km" jsonschema:"km of the planned rides together, not the odometer"`
	Hours *float64 `json:"hours,omitempty" jsonschema:"riding hours of the planned rides together"`
}

type listDueIn struct {
	Odometers []odometerIn `json:"odometers,omitempty" jsonschema:"current total km of a bike, if it is not saved with save_odometers"`
	Hours     []hoursIn    `json:"hours,omitempty" jsonschema:"riding hours, for jobs counted in hours"`
	Until     string       `json:"until,omitempty" jsonschema:"to look ahead, such as before a trip: the day, YYYY-MM-DD. Each job then also says how it will be, in then"`
	Planned   []plannedIn  `json:"planned,omitempty" jsonschema:"what the user plans to ride from now on, such as on a trip. A bike left out is taken to go on at its pace of the last weeks until that day"`
}

type thenOut struct {
	Status  string   `json:"status"`
	Usage   []string `json:"usage,omitempty"`
	Missing []string `json:"missing,omitempty"`
}

type dueOut struct {
	Bike     string   `json:"bike" jsonschema:"empty for the wax in a pot, which serves any bike"`
	Job      string   `json:"job"`
	Part     string   `json:"part,omitempty" jsonschema:"the part, or the pot of wax"`
	Status   string   `json:"status" jsonschema:"due, soon, needs_reading, never_logged or ok"`
	Usage    []string `json:"usage,omitempty"`
	Next     string   `json:"next,omitempty" jsonschema:"when it will be due: the bike's odometer, a day or riding hours"`
	Then     *thenOut `json:"then,omitempty" jsonschema:"only when looking ahead: an estimate of how it will be, with dry rides"`
	AsOf     string   `json:"as_of,omitempty" jsonschema:"the km are from this day, not from today"`
	LastDone string   `json:"last_done,omitempty" jsonschema:"for a job never logged, where it counts from"`
	Missing  []string `json:"missing,omitempty"`
	Notes    string   `json:"notes,omitempty"`
	Spares   []string `json:"spares,omitempty" jsonschema:"parts on the shelf that could go on instead, and whether they are ready"`
}

type askOut struct {
	AskAbout []rideOut `json:"ask_about,omitempty" jsonschema:"rides since the last waxing, or another job that rain matters to, of which nobody has said whether they were wet; newest first. Ask the user once and save the answer with save_rides, giving id and wet"`
	AskMore  int       `json:"ask_about_more,omitempty" jsonschema:"how many older ones were left out"`
}

type listDueOut struct {
	Today      string    `json:"today"`
	Until      string    `json:"until,omitempty" jsonschema:"the day that then is about"`
	Assumed    []string  `json:"assumed,omitempty" jsonschema:"the km that then rests on; tell the user"`
	Jobs       []dueOut  `json:"jobs"`
	Todos      []todoOut `json:"todos,omitempty" jsonschema:"what is still to be done or bought, most urgent first"`
	Warnings   []string  `json:"warnings,omitempty" jsonschema:"odometers in the log that contradict each other; tell the user and offer to correct the wrong one"`
	Warranties []string  `json:"warranties_ending,omitempty" jsonschema:"warranties that end within a month; tell the user, in case there is something to claim"`
	askOut
}

// logbook is what the answer to "what is due?" rests on, read once.
type logbook struct {
	today       time.Time
	bikes       []store.Bike
	retired     map[string]bool
	jobs        []maintenance.Job
	records     map[int64]store.JobRecord
	parts       []maintenance.Part
	partRecords map[partJob]partRecord
	rides       []maintenance.Ride
	waxes       []maintenance.Wax
	todos       []maintenance.Todo // open ones
	measured    []maintenance.Measured
	known       knownOdometers
	hours       map[string]float64 // given now, since a job was last done, by bike and job
	rideHours   []maintenance.RideHours
}

func (t *tools) readLogbook(ctx context.Context, odometers []odometerIn, hours []hoursIn) (*logbook, error) {
	l := &logbook{today: t.now(), retired: map[string]bool{}, hours: map[string]float64{}}
	var err error
	if l.bikes, err = t.store.Bikes(ctx); err != nil {
		return nil, err
	}
	for _, b := range l.bikes {
		l.retired[b.Name] = b.Retired
	}
	if l.jobs, err = t.store.Jobs(ctx); err != nil {
		return nil, err
	}
	if l.records, err = t.store.JobRecords(ctx); err != nil {
		return nil, err
	}
	if l.parts, err = t.store.Parts(ctx); err != nil {
		return nil, err
	}
	if l.partRecords, err = t.partRecords(ctx); err != nil {
		return nil, err
	}
	if l.rides, err = t.store.Rides(ctx, "", nil); err != nil {
		return nil, err
	}
	if l.waxes, err = t.store.Waxes(ctx); err != nil {
		return nil, err
	}
	if l.rideHours, err = t.store.RideHours(ctx); err != nil {
		return nil, err
	}
	if l.measured, err = t.store.Measurements(ctx); err != nil {
		return nil, err
	}
	if l.todos, err = t.store.Todos(ctx, true); err != nil {
		return nil, err
	}

	// A misspelt name must fail loudly, or a due job would go unnoticed.
	given, err := readOdometers(odometers, l.bikes)
	if err != nil {
		return nil, err
	}
	if l.known, err = t.known(ctx, given, l.bikes); err != nil {
		return nil, err
	}
	for _, h := range hours {
		if !slices.ContainsFunc(l.jobs, func(j maintenance.Job) bool { return key(j.Bike, j.Name) == key(h.Bike, h.Job) }) {
			return nil, unknownJob(h, l.jobs, l.bikes)
		}
		if h.Hours < 0 {
			return nil, errors.New("hours cannot be negative")
		}
		l.hours[key(h.Bike, h.Job)] = h.Hours
	}
	return l, nil
}

func (t *tools) listDue(ctx context.Context, _ *mcp.CallToolRequest, in listDueIn) (*mcp.CallToolResult, listDueOut, error) {
	l, err := t.readLogbook(ctx, in.Odometers, in.Hours)
	if err != nil {
		return nil, listDueOut{}, err
	}
	var ahead *forecast
	if in.Until != "" || len(in.Planned) > 0 {
		if ahead, err = l.lookAhead(in.Until, in.Planned); err != nil {
			return nil, listDueOut{}, err
		}
	}
	return nil, l.answer(ahead), nil
}

// answer puts together everything that is or may be due, most urgent first.
func (l *logbook) answer(ahead *forecast) listDueOut {
	out := listDueOut{Today: l.today.Format(maintenance.DateLayout), Jobs: []dueOut{}, Warnings: clashTexts(l.known.doubts),
		Warranties: maintenance.WarrantiesEnding(l.bikes, l.parts, l.today), Todos: l.openTodos(ahead), askOut: l.toAskAbout()}
	if ahead != nil {
		out.Until, out.Assumed = ahead.until, ahead.assumed
	}
	for _, j := range l.jobs {
		if !j.Paused && !l.retired[j.Bike] {
			out.Jobs = append(out.Jobs, l.due(j, ahead))
		}
	}
	out.Jobs = append(out.Jobs, l.replacementsDue(ahead)...)
	out.Jobs = append(out.Jobs, waxChangesDue(l.waxes)...)
	slices.SortStableFunc(out.Jobs, func(a, b dueOut) int {
		return cmp.Or(cmp.Compare(maintenance.Status(a.Status).Rank(), maintenance.Status(b.Status).Rank()), cmp.Compare(rankThen(a), rankThen(b)))
	})
	return out
}

func rankThen(d dueOut) int {
	if d.Then == nil {
		return 0
	}
	return maintenance.Status(d.Then.Status).Rank()
}

// due works out one job, today and at the end of a forecast.
func (l *logbook) due(j maintenance.Job, ahead *forecast) dueOut {
	if j.PartType != "" {
		return l.partJobDue(j, ahead)
	}
	d := dueOut{Bike: j.Bike, Job: j.Name, Notes: j.Notes}
	rec := l.records[j.ID]
	since := j.StartOn
	if rec.Last != nil {
		since = &rec.Last.DoneOn
		d.LastDone = rec.Last.DoneOn.Format(maintenance.DateLayout)
	} else if j.StartOn != nil {
		d.LastDone = "never, counted from " + dateString(j.StartOn)
	}
	reading := maintenance.Reading{OdometerKm: l.known.all.Get(j.Bike), WetKm: maintenance.WetKm(l.rides, j.Bike, since, nil)}
	if h, ok := l.hours[key(j.Bike, j.Name)]; ok {
		reading.Hours = &h
	} else if j.EveryHours > 0 && since != nil {
		reading.Hours, reading.HoursUpTo = maintenance.HoursKnown(l.rideHours, l.rides, j.Bike, *since)
	}
	if rec.TopUp != nil {
		reading.TopUpKm, reading.TopUpWetKm = rec.TopUp.OdometerKm, maintenance.WetKm(l.rides, j.Bike, since, &rec.TopUp.DoneOn)
	}
	limit := maintenance.Latest(l.measured, j, nil)
	var done *time.Time
	if rec.Last != nil {
		done = &rec.Last.DoneOn
	}
	l.fill(&d, j, []string{j.Bike}, maintenance.Evaluate(j, rec.Last, reading, l.today).WithLimit(j, limit, done))
	if ahead.covers(j.Bike) {
		then := j
		missing := ahead.missing(j, j.Bike)
		reading.OdometerKm = ahead.odometers.Get(j.Bike)
		if on := reading.HoursUpTo; on != nil && maintenance.DaysBetween(*on, l.today) <= 1 {
			reading.HoursUpTo = nil // as good as today's, so the plan goes on from there
		}
		if h := ahead.hours[key(j.Bike)]; j.EveryHours > 0 && reading.Hours != nil {
			total := *reading.Hours + h
			reading.Hours = &total
			if _, planned := ahead.hours[key(j.Bike)]; !planned && total < j.EveryHours {
				then.EveryHours = 0
				missing = append(missing, "planned riding hours on "+j.Bike)
			}
		}
		d.Then = l.then(j, []string{j.Bike}, maintenance.Evaluate(then, rec.Last, reading, ahead.day).WithLimit(j, limit, done), missing)
	}
	return d
}

// fill copies a result, once corrected for odometers that are old or in doubt.
func (l *logbook) fill(d *dueOut, j maintenance.Job, bikes []string, r maintenance.Result) {
	var old []maintenance.Logged
	var doubts []string
	if j.EveryKm > 0 {
		old, doubts = l.known.oldOf(bikes...), l.known.doubtsOf(bikes...)
	}
	switch {
	case len(doubts) > 0:
	case len(bikes) == 1:
		// This odometer stays right, however old the last reading is.
		d.Next = r.Next(l.known.all.Get(bikes[0]), l.today)
	case len(old) == 0:
		d.Next = r.Next(nil, l.today)
	}
	r = r.WithOld(old, l.today).WithDoubts(doubts)
	d.AsOf = asOf(old)
	d.Status, d.Usage, d.Missing = string(r.Status), r.Usage, r.Missing
}

type partJob struct {
	partID int64
	job    string
}

type partRecord struct {
	last, topUp *maintenance.PartService
}

// partRecords finds the latest service and top-up of each job on each part. Jobs
// match by name, so a chain keeps its record when it moves to another bike.
func (t *tools) partRecords(ctx context.Context) (map[partJob]partRecord, error) {
	work, err := t.store.PartWork(ctx)
	out := map[partJob]partRecord{}
	for _, w := range work { // oldest first, so the latest stays
		k := partJob{w.PartID, key(w.Job)}
		rec := out[k]
		if w.TopUp {
			rec.topUp = &w.PartService
		} else {
			rec.last = &w.PartService
		}
		out[k] = rec
	}
	return out, err
}

// followed finds the part that a job counts now.
func (l *logbook) followed(j maintenance.Job) (maintenance.Part, bool) {
	i := slices.IndexFunc(l.parts, func(p maintenance.Part) bool {
		u, fitted := p.Fitted()
		return fitted && u.Bike == j.Bike && p.Type == j.PartType
	})
	if i < 0 {
		return maintenance.Part{}, false
	}
	return l.parts[i], true
}

func (l *logbook) partJobDue(j maintenance.Job, ahead *forecast) dueOut {
	d := dueOut{Bike: j.Bike, Job: j.Name, Notes: j.Notes}
	part, ok := l.followed(j)
	if !ok {
		d.Status = string(maintenance.NeedsReading)
		d.Missing = []string{fmt.Sprintf("no %s is recorded on %s; use fit_part", strings.ToLower(j.PartType), j.Bike)}
		return d
	}
	d.Part = part.Label()
	rec := l.partRecords[partJob{part.ID, key(j.Name)}]
	if rec.last != nil {
		d.LastDone = rec.last.DoneOn.Format(maintenance.DateLayout)
	}
	l.evaluatePart(&d, j, part, rec, ahead)
	for _, p := range l.spares(j.Bike, part.Slot()) {
		text := maintenance.Spare(j, p, l.partRecords[partJob{p.ID, key(j.Name)}].last, l.today)
		if worn := j.Worn(maintenance.Latest(l.measured, j, &p)); worn != "" {
			text = fmt.Sprintf("%s is on the shelf but not ready: %s", p.Label(), worn)
		}
		d.Spares = append(d.Spares, text)
	}
	return d
}

// spares are the parts on the shelf that could take a place on a bike.
func (l *logbook) spares(bike string, slot maintenance.Slot) []maintenance.Part {
	var out []maintenance.Part
	for _, p := range l.parts {
		if p.Slot() == slot && p.SpareFor(bike) {
			out = append(out, p)
		}
	}
	return out
}

func (l *logbook) evaluatePart(d *dueOut, j maintenance.Job, p maintenance.Part, rec partRecord, ahead *forecast) {
	bikes := bikesNow(p)
	limit := maintenance.Latest(l.measured, j, &p)
	var done *time.Time
	if rec.last != nil {
		done = &rec.last.DoneOn
	}
	l.fill(d, j, bikes, maintenance.EvaluatePart(j, p, rec.last, rec.topUp, l.rides, l.known.all, l.today).WithLimit(j, limit, done))
	if ahead.covers(bikes...) {
		d.Then = l.then(j, bikes, maintenance.EvaluatePart(j, p, rec.last, rec.topUp, l.rides, ahead.odometers, ahead.day).WithLimit(j, limit, done), ahead.missing(j, bikes...))
	}
}

// replacementsDue lists fitted parts that have a replacement distance.
func (l *logbook) replacementsDue(ahead *forecast) []dueOut {
	var out []dueOut
	for _, p := range l.parts {
		u, fitted := p.Fitted()
		if !fitted || p.ReplaceKm == 0 || l.retired[u.Bike] {
			continue
		}
		j := maintenance.Job{Bike: u.Bike, Name: "Replace " + strings.ToLower(p.Type), EveryKm: p.ReplaceKm}
		d := dueOut{Bike: u.Bike, Job: j.Name, Part: p.Label(), Notes: p.Notes}
		l.evaluatePart(&d, j, p, partRecord{}, ahead)
		for _, spare := range l.spares(u.Bike, p.Slot()) {
			d.Spares = append(d.Spares, spare.OnShelf())
		}
		out = append(out, d)
	}
	return out
}

// forecast is what a look ahead rests on.
type forecast struct {
	until     string // empty if only distances are planned
	day       time.Time
	odometers maintenance.Odometers // of every bike, at the end
	hours     map[string]float64    // planned, by bike
	moved     map[string]bool       // the bikes that it is about
	unknown   map[string]bool       // the bikes without a plan or a pace
	assumed   []string
}

// lookAhead works out the odometers of a later day: from what the rider plans
// or, for the other bikes, from how much they were ridden lately.
func (l *logbook) lookAhead(until string, planned []plannedIn) (*forecast, error) {
	f := &forecast{until: until, day: l.today, odometers: maps.Clone(l.known.all), hours: map[string]float64{}, moved: map[string]bool{}, unknown: map[string]bool{}}
	if until != "" {
		var err error
		if f.day, err = time.Parse(maintenance.DateLayout, until); err != nil {
			return nil, fmt.Errorf("until: date %q is not YYYY-MM-DD", until)
		}
	}
	days := maintenance.DaysBetween(l.today, f.day)
	if days < 0 {
		return nil, fmt.Errorf("until: %s is in the past", until)
	}
	plans := map[string]float64{}
	for _, p := range planned {
		if _, err := readOdometers([]odometerIn{{Bike: p.Bike}}, l.bikes); err != nil {
			return nil, err
		}
		if !(p.Km >= 0) || (p.Hours != nil && !(*p.Hours >= 0)) {
			return nil, errors.New("planned km and hours cannot be negative")
		}
		plans[key(p.Bike)] += p.Km
		if p.Hours != nil {
			f.hours[key(p.Bike)] += *p.Hours
		}
	}
	for _, b := range l.bikes {
		if b.Retired {
			continue
		}
		km, isPlanned := plans[key(b.Name)]
		pace := maintenance.Pace(b.Name, l.known.log, l.today)
		switch {
		case isPlanned:
			f.assumed = append(f.assumed, fmt.Sprintf("%s: %.0f km planned", b.Name, km))
		case until == "":
			continue
		case days == 0:
		case pace == 0:
			f.unknown[key(b.Name)] = true
		default:
			km = pace * float64(days)
			f.assumed = append(f.assumed, fmt.Sprintf("%s: %.0f km more, at its %.1f km a day lately", b.Name, km, pace))
		}
		f.moved[key(b.Name)] = true
		if now := l.known.all.Get(b.Name); now != nil {
			f.odometers.Set(b.Name, *now+km)
		}
	}
	slices.Sort(f.assumed)
	return f, nil
}

func (f *forecast) covers(bikes ...string) bool {
	return f != nil && slices.ContainsFunc(bikes, func(b string) bool { return f.moved[key(b)] })
}

// missing says what a forecast lacks for a job.
func (f *forecast) missing(j maintenance.Job, bikes ...string) []string {
	var out []string
	for _, b := range bikes {
		if j.EveryKm > 0 && f.unknown[key(b)] {
			out = append(out, fmt.Sprintf("planned km on %s until %s; its pace is not known", b, f.until))
		}
	}
	return out
}

// then corrects a forecast like an answer of today: it can say that a job will be
// due, but not that it will be fine if something is missing.
func (l *logbook) then(j maintenance.Job, bikes []string, r maintenance.Result, missing []string) *thenOut {
	if j.EveryKm > 0 {
		r = r.WithOld(l.known.oldOf(bikes...), l.today).WithDoubts(l.known.doubtsOf(bikes...))
	}
	return thenResult(r.Without(missing))
}

func thenResult(r maintenance.Result) *thenOut {
	return &thenOut{string(r.Status), r.Usage, r.Missing}
}

// maxAsk keeps a question about rides short enough to ask.
const maxAsk = 10

// toAskAbout finds the rides that may have been wet, as far as a job that rain
// matters to depends on them.
func (l *logbook) toAskAbout() askOut {
	found := map[int64]maintenance.Ride{}
	for _, j := range l.jobs {
		if j.Paused || l.retired[j.Bike] || (j.WetFactor == 0 && !maintenance.IsWaxing(j.Name)) {
			continue
		}
		if j.PartType == "" {
			if last := l.records[j.ID].Last; last != nil {
				for _, r := range maintenance.ToAskAbout(l.rides, j.Bike, &last.DoneOn) {
					found[r.ID] = r
				}
			}
			continue
		}
		part, ok := l.followed(j)
		last := l.partRecords[partJob{part.ID, key(j.Name)}].last
		if !ok || last == nil {
			continue
		}
		for _, bike := range bikesNow(part) {
			for _, r := range maintenance.ToAskAbout(l.rides, bike, &last.DoneOn) {
				if part.Carried(r) {
					found[r.ID] = r
				}
			}
		}
	}
	rides := slices.SortedFunc(maps.Values(found), func(a, b maintenance.Ride) int {
		return cmp.Or(b.On.Compare(a.On), cmp.Compare(b.ID, a.ID))
	})
	var out askOut
	if len(rides) > maxAsk {
		out.AskMore, rides = len(rides)-maxAsk, rides[:maxAsk]
	}
	for _, r := range rides {
		out.AskAbout = append(out.AskAbout, toRideOut(r))
	}
	return out
}

func unknownJob(h hoursIn, jobs []maintenance.Job, bikes []store.Bike) error {
	if _, err := readOdometers([]odometerIn{{Bike: h.Bike}}, bikes); err != nil {
		return err
	}
	var names []string
	for _, j := range jobs {
		if key(j.Bike) == key(h.Bike) {
			names = append(names, j.Name)
		}
	}
	return fmt.Errorf("job %q: %w; jobs of %s: %s", h.Job, store.ErrNotFound, h.Bike, strings.Join(names, ", "))
}
