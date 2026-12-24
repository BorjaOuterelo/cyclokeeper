package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

// readOdometers indexes readings by bike, refusing bikes that do not exist.
func readOdometers(in []odometerIn, bikes []store.Bike) (maintenance.Odometers, error) {
	out := maintenance.Odometers{}
	for _, o := range in {
		if !slices.ContainsFunc(bikes, func(b store.Bike) bool { return key(b.Name) == key(o.Bike) }) {
			var known []string
			for _, b := range bikes {
				known = append(known, b.Name)
			}
			return nil, fmt.Errorf("bike %q: %w; known bikes: %s", o.Bike, store.ErrNotFound, strings.Join(known, ", "))
		}
		out.Set(o.Bike, o.Km)
	}
	return out, nil
}

func (t *tools) otherOdometers(ctx context.Context, in []odometerIn) (maintenance.Odometers, error) {
	bikes, err := t.store.Bikes(ctx)
	if err != nil {
		return nil, err
	}
	return readOdometers(in, bikes)
}

type useOut struct {
	ID         int64    `json:"use_id" jsonschema:"for correct_use"`
	Bike       string   `json:"bike"`
	As         string   `json:"as,omitempty" jsonschema:"what it was then, if it was at the other end of the bike"`
	Shared     bool     `json:"shared,omitempty" jsonschema:"km added by another bike that shares the part"`
	FittedOn   string   `json:"fitted_on,omitempty"`
	FittedAtKm *float64 `json:"fitted_at_km,omitempty"`
	RemovedOn  string   `json:"removed_on,omitempty"`
	DistanceKm *float64 `json:"distance_km,omitempty"`
	Reason     string   `json:"reason,omitempty" jsonschema:"why it came off"`
}

type partServiceOut struct {
	Job     string   `json:"job"`
	Times   int      `json:"times"`
	Last    string   `json:"last"`
	KmSince *float64 `json:"km_since,omitempty"`
	// Days tell more than km for a part that ages, such as sealant.
	DaysSince   int `json:"days_since"`
	AverageDays int `json:"average_days,omitempty" jsonschema:"days from one time to the next"`
	// Lasted answers "how far do I get on one waxing?"
	Lasted    []float64 `json:"lasted_km,omitempty" jsonschema:"km from each time to the next, oldest first"`
	AverageKm *float64  `json:"average_km,omitempty" jsonschema:"average of lasted_km"`
}

type partOut struct {
	ID             int64            `json:"id" jsonschema:"its permanent number"`
	Type           string           `json:"type"`
	Name           string           `json:"name,omitempty"`
	Brand          string           `json:"brand,omitempty"`
	Model          string           `json:"model,omitempty"`
	Where          string           `json:"where" jsonschema:"the bike it is on, shelf or retired"`
	ForBike        string           `json:"for_bike,omitempty" jsonschema:"for a new spare: the bike it was bought for"`
	TotalKm        *float64         `json:"total_km,omitempty" jsonschema:"missing if a bike it is used on has no odometer of today"`
	Days           *int             `json:"days,omitempty" jsonschema:"days in use, all stretches together; missing if a date is unknown"`
	Missing        []string         `json:"missing,omitempty" jsonschema:"what total_km still needs"`
	LastKnownKm    *float64         `json:"last_known_km,omitempty" jsonschema:"only when total_km is missing: its km by the last odometers known, without the rides since"`
	LastKnownFrom  []string         `json:"last_known_from,omitempty" jsonschema:"the odometers and dates behind last_known_km"`
	ReplaceAfterKm float64          `json:"replace_after_km,omitempty"`
	WeightKg       float64          `json:"weight_kg,omitempty"`
	Price          *float64         `json:"price,omitempty"`
	Seller         string           `json:"seller,omitempty"`
	Set            string           `json:"set,omitempty"`
	Notes          string           `json:"notes,omitempty"`
	BoughtOn       string           `json:"bought_on,omitempty"`
	WarrantyUntil  string           `json:"warranty_until,omitempty"`
	BilledIn       *int64           `json:"billed_in,omitempty" jsonschema:"the service whose bill has its price"`
	Serial         string           `json:"serial,omitempty"`
	NumbersSaved   bool             `json:"numbers_saved,omitempty" jsonschema:"its serial number is saved; list_parts with numbers shows it"`
	Services       []partServiceOut `json:"services,omitempty"`
	Uses           []useOut         `json:"uses,omitempty"`
}

func (t *tools) toPartOut(p maintenance.Part, odometers maintenance.Odometers) partOut {
	out := partOut{ID: p.ID, Type: p.Type, Name: p.Name, Brand: p.Brand, Model: p.Model, Where: "shelf",
		ReplaceAfterKm: p.ReplaceKm, WeightKg: p.WeightKg, Price: p.Price, Seller: p.Seller, Set: p.Set, Notes: p.Notes, Days: daysOf(p, t.now()),
		BoughtOn: dateString(p.BoughtOn), WarrantyUntil: dateString(p.WarrantyUntil), BilledIn: p.BilledIn, NumbersSaved: p.Serial != ""}
	if u, fitted := p.Fitted(); fitted {
		out.Where = u.Bike
	} else if p.Retired {
		out.Where = "retired"
	}
	if len(p.Uses) == 0 {
		out.ForBike = p.ForBike
	}
	if km, err := p.Km(odometers); err == nil {
		out.TotalKm = round(km)
	}
	for _, u := range p.Uses {
		o := useOut{ID: u.ID, Bike: u.Bike, Shared: u.Borrowed, Reason: u.Reason, FittedOn: dateString(u.FittedOn), RemovedOn: dateString(u.RemovedOn), FittedAtKm: u.FittedKm}
		if u.DistanceKm != nil {
			o.DistanceKm = round(*u.DistanceKm)
		}
		if was := p.As(u).Type; was != p.Type {
			o.As = was
		}
		out.Uses = append(out.Uses, o)
	}
	return out
}

// round hides floating point dust such as 99.99999999999.
func round(km float64) *float64 {
	km = math.Round(km*10) / 10
	return &km
}

func dateString(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(maintenance.DateLayout)
}

type listPartsIn struct {
	Bike           string       `json:"bike,omitempty" jsonschema:"only parts that are or were on this bike"`
	Type           string       `json:"type,omitempty" jsonschema:"only this type, such as Chain or Rear Tire, or tyres for both, or the name of an Other part; the answer then also says how long past ones lasted"`
	Odometers      []odometerIn `json:"odometers,omitempty" jsonschema:"current total km of a bike, if it is not saved with save_odometers"`
	IncludeRetired bool         `json:"include_retired,omitempty" jsonschema:"also list retired parts"`
	Numbers        bool         `json:"numbers,omitempty" jsonschema:"true to see serial numbers; only when the user asks for them"`
}

type lifeOut struct {
	Type        string  `json:"type"`
	Model       string  `json:"model,omitempty" jsonschema:"missing for all of the type together"`
	Parts       int     `json:"parts" jsonschema:"how many this is based on"`
	AverageKm   float64 `json:"average_km"`
	ShortestKm  float64 `json:"shortest_km"`
	LongestKm   float64 `json:"longest_km"`
	AverageDays int     `json:"average_days,omitempty" jsonschema:"of those with known dates"`
	LeftOut     int     `json:"left_out,omitempty" jsonschema:"retired for another reason than wear or damage, so not counted"`
}

type listPartsOut struct {
	Parts        []partOut   `json:"parts"`
	Bikes        []string    `json:"bikes,omitempty" jsonschema:"every bike in use, also those without parts here"`
	RetiredBikes []string    `json:"retired_bikes,omitempty" jsonschema:"every retired bike, also those without parts here"`
	Shared       []sharedOut `json:"shared,omitempty" jsonschema:"types of part that two bikes share, also those of which no part is in the log yet"`
	Lasted       []lifeOut   `json:"lasted,omitempty" jsonschema:"with type or include_retired: how long retired parts lasted"`
	NextStep     string      `json:"next_step,omitempty" jsonschema:"what to do before answering about km"`
	Warnings     []string    `json:"warnings,omitempty" jsonschema:"mistakes in the dates or odometers; tell the user and offer to correct them"`
}

type checkedPartOut struct {
	partOut
	Warnings []string `json:"warnings,omitempty" jsonschema:"possible mistakes in the dates or prices; tell the user and offer to correct them"`
}

// overlaps warns about parts that were on a bike at the same time as another of
// their type. Only pairs with one of these parts count.
func (t *tools) overlaps(ctx context.Context, ids ...int64) ([]string, error) {
	parts, err := t.store.Parts(ctx)
	var out []string
	for _, o := range maintenance.Overlaps(parts) {
		if slices.Contains(ids, o.A.ID) || slices.Contains(ids, o.B.ID) {
			out = append(out, o.String())
		}
	}
	return out, err
}

func (t *tools) checked(ctx context.Context, p maintenance.Part) (*mcp.CallToolResult, checkedPartOut, error) {
	warnings, err := t.overlaps(ctx, p.ID)
	return nil, checkedPartOut{t.toPartOut(p, nil), warnings}, err
}

func (t *tools) listParts(ctx context.Context, _ *mcp.CallToolRequest, in listPartsIn) (*mcp.CallToolResult, listPartsOut, error) {
	out := listPartsOut{Parts: []partOut{}}
	bikes, err := t.store.Bikes(ctx)
	if err != nil {
		return nil, out, err
	}
	given, err := readOdometers(in.Odometers, bikes)
	if err != nil {
		return nil, out, err
	}
	if in.Bike == "" {
		out.Bikes, out.RetiredBikes = bikeNames(bikes)
	} else if _, err := readOdometers([]odometerIn{{Bike: in.Bike}}, bikes); err != nil {
		return nil, out, err
	}
	parts, err := t.store.Parts(ctx)
	if err != nil {
		return nil, out, err
	}
	if in.Type != "" {
		if parts, err = maintenance.PartsLike(parts, in.Type); err != nil {
			return nil, out, err
		}
	}
	services, err := t.store.PartWork(ctx)
	if err != nil {
		return nil, out, err
	}
	known, err := t.known(ctx, given, bikes)
	if err != nil {
		return nil, out, err
	}
	odometers := known.current
	parts = slices.DeleteFunc(parts, func(p maintenance.Part) bool {
		return in.Bike != "" && key(p.ForBike) != key(in.Bike) && !slices.ContainsFunc(p.Uses, func(u maintenance.Use) bool { return key(u.Bike) == key(in.Bike) })
	})
	shares, err := t.store.Shares(ctx)
	if err != nil {
		return nil, out, err
	}
	out.Shared = toSharedOut(slices.DeleteFunc(shares, func(sh store.Share) bool {
		return in.Bike != "" && key(sh.Bike) != key(in.Bike) && key(sh.With) != key(in.Bike)
	}))
	if in.Type != "" || in.IncludeRetired {
		for _, l := range maintenance.Lives(parts) {
			out.Lasted = append(out.Lasted, lifeOut{l.Type, l.Model, l.Parts, *round(l.AverageKm), *round(l.ShortestKm), *round(l.LongestKm), l.AverageDays, l.LeftOut})
		}
	}
	var listed []maintenance.Part
	var unread []string
	for _, p := range parts {
		if p.Retired && !in.IncludeRetired {
			continue
		}
		o := t.toPartOut(p, odometers)
		if in.Numbers {
			o.Serial, o.NumbersSaved = p.Serial, false
		}
		o.Services = summarise(services, p.ID, o.TotalKm, t.now())
		if _, err := p.Km(odometers); err != nil {
			o.Missing = strings.Split(err.Error(), "\n")
			for _, u := range p.Uses {
				if u.DistanceKm == nil && odometers.Get(u.Bike) == nil && !slices.Contains(unread, u.Bike) {
					unread = append(unread, u.Bike)
				}
			}
			o.LastKnownKm, o.LastKnownFrom = lastKnown(p, known)
		}
		out.Parts = append(out.Parts, o)
		listed = append(listed, p)
	}
	if len(unread) > 0 {
		slices.Sort(unread)
		out.NextStep = "For the missing km, get the current odometer of " + strings.Join(unread, ", ") +
			" from the user's ride source, save it with save_odometers and call list_parts again. If you have no such source, give last_known_km with its dates, say that it leaves out the rides since, and offer to work it out from today's odometer."
	}
	for _, o := range maintenance.Overlaps(listed) {
		if in.Bike == "" || key(o.Bike) == key(in.Bike) {
			out.Warnings = append(out.Warnings, o.String())
		}
	}
	return nil, out, nil
}

// lastKnown works out a part's km with the last odometer known of each bike that
// has none of today.
func lastKnown(p maintenance.Part, k knownOdometers) (*float64, []string) {
	km, err := p.Km(k.all)
	if err != nil {
		return nil, nil
	}
	var from []string
	for _, bike := range bikesNow(p) {
		if now := k.current.Get(bike); now != nil {
			from = append(from, fmt.Sprintf("%s at %.1f km today", bike, *now))
		}
		for _, l := range k.oldOf(bike) {
			day := "an unknown date"
			if l.On != nil {
				day = dateString(l.On)
			}
			from = append(from, fmt.Sprintf("%s at %.1f km on %s", bike, l.Km, day))
		}
	}
	return round(km), from
}

// summarise counts each job done on a part, without top-ups. services must be
// oldest first.
func summarise(services []store.PartWork, partID int64, totalKm *float64, today time.Time) []partServiceOut {
	var out []partServiceOut
	done := map[string][]maintenance.PartService{} // by job
	first := map[string]time.Time{}
	for _, v := range services {
		if v.PartID != partID || v.TopUp {
			continue
		}
		i := slices.IndexFunc(out, func(o partServiceOut) bool { return key(o.Job) == key(v.Job) })
		if i < 0 {
			i = len(out)
			out = append(out, partServiceOut{Job: v.Job})
		}
		if out[i].Times == 0 {
			first[key(v.Job)] = v.DoneOn
		} else {
			out[i].AverageDays = maintenance.DaysBetween(first[key(v.Job)], v.DoneOn) / out[i].Times
		}
		out[i].Times++
		out[i].Last = v.DoneOn.Format(maintenance.DateLayout)
		out[i].DaysSince = maintenance.DaysBetween(v.DoneOn, today)
		if totalKm != nil {
			out[i].KmSince = round(max(0, *totalKm-v.PartKm))
		}
		done[key(v.Job)] = append(done[key(v.Job)], v.PartService)
	}
	for i := range out {
		var sum float64
		lasted := maintenance.Lasted(done[key(out[i].Job)])
		for _, km := range lasted {
			sum += km
			out[i].Lasted = append(out[i].Lasted, *round(km))
		}
		if len(lasted) > 0 {
			out[i].AverageKm = round(sum / float64(len(lasted)))
		}
	}
	return out
}

type partDetails struct {
	Name           *string  `json:"name,omitempty" jsonschema:"the user's own label, such as Chain 2; optional, as every part has a number"`
	Brand          *string  `json:"brand,omitempty"`
	Model          *string  `json:"model,omitempty"`
	Notes          *string  `json:"notes,omitempty"`
	WeightKg       *float64 `json:"weight_kg,omitempty"`
	Price          *float64 `json:"price,omitempty" jsonschema:"what the part cost"`
	Seller         *string  `json:"seller,omitempty" jsonschema:"where the part was bought, such as a shop or website; always spell it the same way"`
	BoughtOn       string   `json:"bought_on,omitempty" jsonschema:"day the part was bought, YYYY-MM-DD, if not the day it was fitted"`
	BilledIn       *int64   `json:"billed_in,omitempty" jsonschema:"id of the service whose bill has the price of the part already, so that it counts once"`
	WarrantyUntil  string   `json:"warranty_until,omitempty" jsonschema:"last day of the warranty of the part, YYYY-MM-DD"`
	Serial         *string  `json:"serial,omitempty" jsonschema:"serial number"`
	Set            *string  `json:"set,omitempty" jsonschema:"name of the parts that are swapped together, such as Winter wheels; empty string takes it out"`
	ReplaceAfterKm *float64 `json:"replace_after_km,omitempty" jsonschema:"remind to replace it after this many km; 0 for never"`
}

func (d partDetails) change(t *tools) (c store.PartChange, err error) {
	c = store.PartChange{Name: d.Name, Brand: d.Brand, Model: d.Model, Notes: d.Notes, WeightKg: d.WeightKg, ReplaceKm: d.ReplaceAfterKm, Price: d.Price, Seller: d.Seller, Set: d.Set,
		Serial: d.Serial, BilledIn: d.BilledIn}
	if c.BoughtOn, err = t.optionalDate(d.BoughtOn); err != nil {
		return c, fmt.Errorf("bought_on: %w", err)
	}
	if c.WarrantyUntil, err = anyDate(d.WarrantyUntil); err != nil {
		return c, fmt.Errorf("warranty_until: %w", err)
	}
	return c, nil
}

type fitPartIn struct {
	Bike         string       `json:"bike" jsonschema:"the bike's name in the log"`
	OdometerKm   float64      `json:"odometer_km" jsonschema:"total km on the bike when the part was fitted; for one that came with the bike, 0 with date_unknown"`
	Others       []odometerIn `json:"other_odometers,omitempty" jsonschema:"total km at that moment of the bikes that share this type of part, as list_jobs shows, and of the bike the part comes from if it moves"`
	PartID       int64        `json:"part_id,omitempty" jsonschema:"a part from list_parts, on the shelf or on another bike; omit for a new part"`
	SameAs       int64        `json:"same_as,omitempty" jsonschema:"for a new part just like another: that part's id, to copy its type, brand, model, weight and reminder"`
	Type         string       `json:"type,omitempty" jsonschema:"for a new part, such as Chain, Cassette, Front Tire or Rear Brake Pads; if there is no such type, Other with a name that says what it is. With part_id, the place it goes to: Rear Tire moves a front tyre to the rear, and it keeps its km"`
	Date         string       `json:"date,omitempty" jsonschema:"day it was fitted, YYYY-MM-DD; today if omitted"`
	DateUnknown  bool         `json:"date_unknown,omitempty" jsonschema:"true if it was there from the beginning or nobody knows"`
	KeepPrevious bool         `json:"keep_previous,omitempty" jsonschema:"true to shelve the part it replaces for later use; otherwise that part is retired"`
	Reason       reason       `json:"previous_reason,omitempty" jsonschema:"why the part it replaces came off; empty if unknown"`
	partDetails
}

type fitPartOut struct {
	Fitted    partOut   `json:"fitted"`
	Replaced  *partOut  `json:"replaced,omitempty"`
	MaySettle []todoOut `json:"may_settle,omitempty" jsonschema:"open to-dos that this may have settled: ask the user, and close them with save_todo"`
	Warnings  []string  `json:"warnings,omitempty" jsonschema:"ask the user about these"`
}

func (t *tools) fitPart(ctx context.Context, _ *mcp.CallToolRequest, in fitPartIn) (*mcp.CallToolResult, fitPartOut, error) {
	others, err := t.otherOdometers(ctx, in.Others)
	if err != nil {
		return nil, fitPartOut{}, err
	}
	details, err := in.change(t)
	if err != nil {
		return nil, fitPartOut{}, err
	}
	f := store.Fit{Part: store.PartRef{ID: in.PartID, Type: in.Type, SameAs: in.SameAs, PartChange: details},
		Bike: in.Bike, OdometerKm: in.OdometerKm, Others: others, KeepPrevious: in.KeepPrevious, PreviousReason: string(in.Reason)}
	if in.DateUnknown {
		if in.Date != "" {
			return nil, fitPartOut{}, errors.New("give date or date_unknown, not both")
		}
	} else {
		on, err := t.dateOrToday(in.Date)
		if err != nil {
			return nil, fitPartOut{}, err
		}
		f.On = &on
	}
	p, old, err := t.store.FitPart(ctx, f)
	if err != nil {
		return nil, fitPartOut{}, err
	}
	others.Set(in.Bike, in.OdometerKm)
	out := fitPartOut{Fitted: t.toPartOut(p, others)}
	if old != nil {
		o := t.toPartOut(*old, nil)
		out.Replaced = &o
	}
	l, err := t.readLogbook(ctx, nil, nil)
	if err != nil {
		return nil, out, err
	}
	u, _ := p.Fitted()
	out.MaySettle = l.maySettle(u.Bike, p.ID, p.Type)
	out.Warnings, err = t.billDoubts(ctx, p.ID)
	return nil, out, err
}

type fitSetIn struct {
	Set        string       `json:"set" jsonschema:"set name, as in list_parts, or a new one with part_ids"`
	PartIDs    []int64      `json:"part_ids,omitempty" jsonschema:"parts that belong to the set but don't have its name yet: they get it, and go on with the rest"`
	Bike       string       `json:"bike" jsonschema:"the bike's name in the log"`
	OdometerKm float64      `json:"odometer_km" jsonschema:"total km on the bike at the swap"`
	Others     []odometerIn `json:"other_odometers,omitempty" jsonschema:"total km at that moment of the bike the set comes from, if it is on another one"`
	Date       string       `json:"date,omitempty" jsonschema:"YYYY-MM-DD; today if omitted"`
}

type fitSetOut struct {
	Fitted  []partOut `json:"fitted"`
	Removed []partOut `json:"removed,omitempty" jsonschema:"everything that came off, also parts of the old set that the new one has no match for; tell the user"`
}

func (t *tools) fitSet(ctx context.Context, _ *mcp.CallToolRequest, in fitSetIn) (*mcp.CallToolResult, fitSetOut, error) {
	on, err := t.dateOrToday(in.Date)
	if err != nil {
		return nil, fitSetOut{}, err
	}
	others, err := t.otherOdometers(ctx, in.Others)
	if err != nil {
		return nil, fitSetOut{}, err
	}
	fitted, removed, err := t.store.FitSet(ctx, store.SetFit{Set: in.Set, Bike: in.Bike, On: on, OdometerKm: in.OdometerKm, Others: others, PartIDs: in.PartIDs})
	if err != nil {
		return nil, fitSetOut{}, err
	}
	others.Set(in.Bike, in.OdometerKm)
	return nil, fitSetOut{Fitted: t.toPartsOut(fitted, others), Removed: t.toPartsOut(removed, nil)}, nil
}

func (t *tools) toPartsOut(parts []maintenance.Part, odometers maintenance.Odometers) []partOut {
	out := []partOut{}
	for _, p := range parts {
		out = append(out, t.toPartOut(p, odometers))
	}
	return out
}

type removePartIn struct {
	PartID     int64        `json:"part_id" jsonschema:"id from list_parts"`
	OdometerKm float64      `json:"odometer_km" jsonschema:"total km on the bike when it came off"`
	Others     []odometerIn `json:"other_odometers,omitempty" jsonschema:"total km at that moment of the bikes that share it, as list_jobs shows"`
	Date       string       `json:"date,omitempty" jsonschema:"day it came off, YYYY-MM-DD; today if omitted"`
	Keep       bool         `json:"keep,omitempty" jsonschema:"true to shelve it for later use; otherwise it is retired"`
	Reason     reason       `json:"reason,omitempty" jsonschema:"why it came off; empty if unknown"`
}

func (t *tools) removePart(ctx context.Context, _ *mcp.CallToolRequest, in removePartIn) (*mcp.CallToolResult, partOut, error) {
	on, err := t.dateOrToday(in.Date)
	if err != nil {
		return nil, partOut{}, err
	}
	others, err := t.otherOdometers(ctx, in.Others)
	if err != nil {
		return nil, partOut{}, err
	}
	p, err := t.store.RemovePart(ctx, in.PartID, on, in.OdometerKm, others, !in.Keep, string(in.Reason))
	return nil, t.toPartOut(p, nil), err
}

type addPastPartIn struct {
	Bike       string  `json:"bike" jsonschema:"the bike's name in the log"`
	DistanceKm float64 `json:"distance_km" jsonschema:"km it did in this stretch"`
	PartID     int64   `json:"part_id,omitempty" jsonschema:"a part already listed; omit to create one"`
	Type       string  `json:"type,omitempty" jsonschema:"for a new part, such as Chain or Front Tire"`
	FittedOn   string  `json:"fitted_on,omitempty" jsonschema:"YYYY-MM-DD; omit if unknown"`
	RemovedOn  string  `json:"removed_on,omitempty" jsonschema:"YYYY-MM-DD; omit if unknown"`
	Keep       bool    `json:"keep,omitempty" jsonschema:"true if it is on the shelf for later use; otherwise a new part is marked retired"`
	Reason     reason  `json:"reason,omitempty" jsonschema:"why it came off; empty if unknown"`
	partDetails
}

func (t *tools) addPastPart(ctx context.Context, _ *mcp.CallToolRequest, in addPastPartIn) (*mcp.CallToolResult, checkedPartOut, error) {
	details, err := in.change(t)
	if err != nil {
		return nil, checkedPartOut{}, err
	}
	u := store.PastUse{Part: store.PartRef{ID: in.PartID, Type: in.Type, PartChange: details}, Bike: in.Bike, DistanceKm: in.DistanceKm, Reason: string(in.Reason)}
	if in.PartID == 0 {
		retired := !in.Keep
		u.Part.Retired = &retired
	}
	if u.FittedOn, err = t.optionalDate(in.FittedOn); err != nil {
		return nil, checkedPartOut{}, err
	}
	if u.RemovedOn, err = t.optionalDate(in.RemovedOn); err != nil {
		return nil, checkedPartOut{}, err
	}
	p, err := t.store.AddPastUse(ctx, u)
	if err != nil {
		return nil, checkedPartOut{}, err
	}
	return t.checked(ctx, p)
}

type importLineIn struct {
	PartID     int64    `json:"part_id,omitempty" jsonschema:"to add a past stretch to a part already listed; omit for a new part"`
	Type       string   `json:"type,omitempty" jsonschema:"for a new part, such as Chain or Front Tire, or Other with a name"`
	DistanceKm *float64 `json:"distance_km,omitempty" jsonschema:"km the part has done on this bike; required unless spare"`
	Spare      bool     `json:"spare,omitempty" jsonschema:"true for a new part on the shelf that was never on a bike"`
	Current    bool     `json:"current,omitempty" jsonschema:"true if it is on the bike now"`
	Keep       bool     `json:"keep,omitempty" jsonschema:"for a past part: true if it is on the shelf for later use; otherwise it is retired"`
	FittedOn   string   `json:"fitted_on,omitempty" jsonschema:"YYYY-MM-DD; omit if unknown"`
	RemovedOn  string   `json:"removed_on,omitempty" jsonschema:"for a past part, YYYY-MM-DD; omit if unknown"`
	Reason     reason   `json:"reason,omitempty" jsonschema:"for a past part, why it came off; empty if unknown"`
	partDetails
}

type importPartsIn struct {
	Bike       string         `json:"bike" jsonschema:"the bike's name in the log"`
	OdometerKm *float64       `json:"odometer_km,omitempty" jsonschema:"total km on the bike now, when these distances were read; required if a part is on the bike now"`
	Others     []odometerIn   `json:"other_odometers,omitempty" jsonschema:"current total km of the bikes that share parts with this one, as list_jobs shows"`
	Parts      []importLineIn `json:"parts"`
}

func (t *tools) importParts(ctx context.Context, _ *mcp.CallToolRequest, in importPartsIn) (*mcp.CallToolResult, listPartsOut, error) {
	others, err := t.otherOdometers(ctx, in.Others)
	if err != nil {
		return nil, listPartsOut{}, err
	}
	var list []store.ImportedPart
	for i, l := range in.Parts {
		switch {
		case l.PartID != 0 && (l.Current || l.Spare):
			return nil, listPartsOut{}, fmt.Errorf("line %d: part_id is only for a past stretch; to put that part on the bike, use fit_part", i+1)
		case l.PartID == 0 && l.Type == "":
			return nil, listPartsOut{}, fmt.Errorf("line %d needs the type of the part", i+1)
		case l.Current && l.Keep:
			return nil, listPartsOut{}, fmt.Errorf("line %d: a part is on the bike or on the shelf, not both", i+1)
		case l.Current && in.OdometerKm == nil:
			return nil, listPartsOut{}, fmt.Errorf("line %d is on the bike now, so give odometer_km", i+1)
		case l.DistanceKm == nil && !l.Spare:
			return nil, listPartsOut{}, fmt.Errorf("line %d needs distance_km, or spare if it is new and was never on a bike", i+1)
		}
		details, err := l.change(t)
		if err != nil {
			return nil, listPartsOut{}, fmt.Errorf("line %d: %w", i+1, err)
		}
		p := store.ImportedPart{Current: l.Current, Spare: l.Spare, PastUse: store.PastUse{
			Part: store.PartRef{ID: l.PartID, Type: l.Type, PartChange: details}, DistanceKm: deref(l.DistanceKm), Reason: string(l.Reason)}}
		if l.PartID == 0 {
			retired := !l.Current && !l.Keep && !l.Spare
			p.Part.Retired = &retired
		}
		if p.FittedOn, err = t.optionalDate(l.FittedOn); err != nil {
			return nil, listPartsOut{}, fmt.Errorf("line %d: %w", i+1, err)
		}
		if p.RemovedOn, err = t.optionalDate(l.RemovedOn); err != nil {
			return nil, listPartsOut{}, fmt.Errorf("line %d: %w", i+1, err)
		}
		list = append(list, p)
	}
	parts, err := t.store.ImportParts(ctx, in.Bike, deref(in.OdometerKm), others, list)
	if err != nil {
		return nil, listPartsOut{}, err
	}
	if in.OdometerKm != nil {
		others.Set(in.Bike, *in.OdometerKm)
	}
	var ids []int64
	for _, p := range parts {
		ids = append(ids, p.ID)
	}
	out := listPartsOut{Parts: t.toPartsOut(parts, others)}
	if out.Warnings, err = t.overlaps(ctx, ids...); err != nil {
		return nil, out, err
	}
	log, err := t.store.KnownOdometers(ctx)
	out.Warnings = append(out.Warnings, clashTexts(maintenance.ClashesWith(maintenance.Known(nil, nil, parts, nil, nil), log))...)
	return nil, out, err
}

type correctUseIn struct {
	PartID     int64      `json:"part_id" jsonschema:"id from list_parts"`
	UseID      int64      `json:"use_id" jsonschema:"which stretch, from list_parts"`
	Type       *string    `json:"type,omitempty" jsonschema:"what it really was in that stretch, such as Rear Tire if it was entered as Front Tire; if it moved since, use fit_part"`
	FittedOn   string     `json:"fitted_on,omitempty" jsonschema:"YYYY-MM-DD"`
	FittedKm   *float64   `json:"fitted_at_km,omitempty" jsonschema:"the bike's total km when it was fitted; only while it is still on the bike"`
	RemovedOn  string     `json:"removed_on,omitempty" jsonschema:"YYYY-MM-DD; only for a finished stretch"`
	DistanceKm *float64   `json:"distance_km,omitempty" jsonschema:"km done in the stretch; only for a finished one"`
	Reason     *reason    `json:"reason,omitempty" jsonschema:"why it came off; empty if unknown"`
	Clear      []clearUse `json:"clear,omitempty" jsonschema:"dates to empty because nobody knows them"`
}

func (t *tools) correctUse(ctx context.Context, _ *mcp.CallToolRequest, in correctUseIn) (*mcp.CallToolResult, checkedPartOut, error) {
	c := store.UseChange{FittedKm: in.FittedKm, DistanceKm: in.DistanceKm, Reason: (*string)(in.Reason), Type: in.Type, Clear: texts(in.Clear)}
	var err error
	if c.FittedOn, err = t.optionalDate(in.FittedOn); err != nil {
		return nil, checkedPartOut{}, err
	}
	if c.RemovedOn, err = t.optionalDate(in.RemovedOn); err != nil {
		return nil, checkedPartOut{}, err
	}
	p, err := t.store.UpdateUse(ctx, in.PartID, in.UseID, c)
	if err != nil {
		return nil, checkedPartOut{}, err
	}
	return t.checked(ctx, p)
}

type updatePartIn struct {
	PartID  int64 `json:"part_id" jsonschema:"id from list_parts"`
	Retired *bool `json:"retired,omitempty" jsonschema:"true if a shelved part will not be used again"`
	partDetails
	Clear []clearPart `json:"clear,omitempty" jsonschema:"fields to empty"`
}

func (t *tools) updatePart(ctx context.Context, _ *mcp.CallToolRequest, in updatePartIn) (*mcp.CallToolResult, checkedPartOut, error) {
	c, err := in.change(t)
	if err != nil {
		return nil, checkedPartOut{}, err
	}
	c.Retired, c.Clear = in.Retired, texts(in.Clear)
	p, err := t.store.UpdatePart(ctx, in.PartID, c)
	if err != nil {
		return nil, checkedPartOut{}, err
	}
	out := checkedPartOut{partOut: t.toPartOut(p, nil)}
	if in.Price != nil || in.BilledIn != nil { // else it is not about money
		out.Warnings, err = t.billDoubts(ctx, p.ID)
	}
	return nil, out, err
}

type mergePartsIn struct {
	Into  int64   `json:"into" jsonschema:"id of the part that stays, with its number and details"`
	Parts []int64 `json:"parts" jsonschema:"ids of the entries that are really that same part; they are removed once their history has moved"`
	Job   string  `json:"job,omitempty" jsonschema:"if each entry marked one time a job was done, such as Wax chain: that job, logged on the day each entry was fitted"`
}

func (t *tools) mergeParts(ctx context.Context, req *mcp.CallToolRequest, in mergePartsIn) (*mcp.CallToolResult, partOut, error) {
	others, err := t.losing(ctx, in.Parts...)
	if err != nil {
		return nil, partOut{}, err
	}
	into, err := t.losing(ctx, in.Into)
	if err != nil {
		return nil, partOut{}, err
	}
	if form, err := confirm(req, fmt.Sprintf("Join %s into %s? They become one part: their history moves to it, and their own numbers and names go.", others, into)); form != nil || err != nil {
		return form, partOut{}, err
	}
	p, err := t.store.MergeParts(ctx, in.Into, in.Parts, in.Job)
	return nil, t.toPartOut(p, nil), err
}

type deletePartIn struct {
	PartID int64 `json:"part_id" jsonschema:"id from list_parts"`
}

type deletePartOut struct {
	Deleted partOut `json:"deleted"`
}

func (t *tools) deletePart(ctx context.Context, req *mcp.CallToolRequest, in deletePartIn) (*mcp.CallToolResult, deletePartOut, error) {
	what, err := t.losing(ctx, in.PartID)
	if err != nil {
		return nil, deletePartOut{}, err
	}
	if form, err := confirm(req, fmt.Sprintf("Delete %s? Its history goes with it. Services with a cost or a note stay, without the part.", what)); form != nil || err != nil {
		return form, deletePartOut{}, err
	}
	p, err := t.store.DeletePart(ctx, in.PartID)
	return nil, deletePartOut{Deleted: t.toPartOut(p, nil)}, err
}

type sharePartsIn struct {
	Bike       string   `json:"bike" jsonschema:"the bike the parts belong to, by its name in the log"`
	With       string   `json:"with" jsonschema:"the bike or trainer that also uses them"`
	Types      []string `json:"types,omitempty" jsonschema:"types of part, such as Chain or Pedals; with stop, omit for all"`
	OdometerKm float64  `json:"with_odometer_km" jsonschema:"total km on that other bike or trainer on that day"`
	Date       string   `json:"date,omitempty" jsonschema:"day this starts or ends, YYYY-MM-DD; today if omitted"`
	Stop       bool     `json:"stop,omitempty" jsonschema:"true to end it"`
}

func (t *tools) shareParts(ctx context.Context, _ *mcp.CallToolRequest, in sharePartsIn) (*mcp.CallToolResult, listJobsOut, error) {
	on, err := t.dateOrToday(in.Date)
	if err != nil {
		return nil, listJobsOut{}, err
	}
	do := t.store.ShareParts
	if in.Stop {
		do = t.store.StopSharing
	}
	if err := do(ctx, in.Bike, in.With, in.Types, on, in.OdometerKm); err != nil {
		return nil, listJobsOut{}, err
	}
	return t.listJobs(ctx, nil, empty{})
}
