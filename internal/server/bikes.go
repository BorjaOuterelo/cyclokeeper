package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

type savedBikeOut struct {
	Bike bikeOut `json:"bike" jsonschema:"as it is saved now"`
	listJobsOut
}

func (t *tools) savedBike(ctx context.Context, name string) (*mcp.CallToolResult, savedBikeOut, error) {
	bikes, err := t.store.Bikes(ctx)
	if err != nil {
		return nil, savedBikeOut{}, err
	}
	var out savedBikeOut
	for _, b := range bikes {
		if key(b.Name) == key(name) {
			out.Bike = toBikeOut(b, false)
		}
	}
	_, out.listJobsOut, err = t.listJobs(ctx, nil, empty{})
	return nil, out, err
}

// toBikeOut leaves the frame and register numbers out unless they are asked for,
// so that they don't end up in every chat about the bike.
func toBikeOut(b store.Bike, numbers bool) bikeOut {
	out := bikeOut{Name: b.Name, Retired: b.Retired, Kind: b.Kind, Brand: b.Brand, Model: b.Model, Year: b.Year, Size: b.Size, WeightKg: b.WeightKg,
		BoughtOn: dateString(b.BoughtOn), Price: b.Price, Seller: b.Seller, Notes: b.Notes, WarrantyUntil: dateString(b.WarrantyUntil),
		SoldOn: dateString(b.SoldOn), SoldPrice: b.SoldPrice}
	if numbers {
		out.Serial, out.Registry = b.Serial, b.Registry
	} else {
		out.NumbersSaved = b.Serial != "" || b.Registry != ""
	}
	return out
}

type saveBikeIn struct {
	Bike          string      `json:"bike" jsonschema:"the bike's name in the log; for a new bike, the same name as in the user's ride source"`
	New           bool        `json:"new,omitempty" jsonschema:"true to add a bike that is not there yet"`
	NewName       *string     `json:"new_name,omitempty"`
	Retired       *bool       `json:"retired,omitempty" jsonschema:"true stops its reminders and keeps its history; false brings it back"`
	Kind          *string     `json:"kind,omitempty" jsonschema:"such as road, gravel, mountain, city or trainer"`
	Brand         *string     `json:"brand,omitempty"`
	Model         *string     `json:"model,omitempty"`
	Year          *int        `json:"year,omitempty" jsonschema:"model year"`
	Size          *string     `json:"size,omitempty" jsonschema:"frame size, such as 54 or M"`
	WeightKg      *float64    `json:"weight_kg,omitempty"`
	BoughtOn      string      `json:"bought_on,omitempty" jsonschema:"YYYY-MM-DD"`
	Price         *float64    `json:"price,omitempty"`
	Seller        *string     `json:"seller,omitempty" jsonschema:"where it was bought"`
	Notes         *string     `json:"notes,omitempty" jsonschema:"anything worth knowing, such as colour, tyre pressures or bike fit; replaces the old notes"`
	Serial        *string     `json:"serial,omitempty" jsonschema:"frame number"`
	Registry      *string     `json:"registry,omitempty" jsonschema:"its number in a register of bikes, and which one"`
	WarrantyUntil string      `json:"warranty_until,omitempty" jsonschema:"last day of the warranty, YYYY-MM-DD"`
	SoldOn        string      `json:"sold_on,omitempty" jsonschema:"YYYY-MM-DD; also retires the bike"`
	SoldPrice     *float64    `json:"sold_price,omitempty"`
	Clear         []clearBike `json:"clear,omitempty" jsonschema:"fields to empty"`
}

func (t *tools) saveBike(ctx context.Context, _ *mcp.CallToolRequest, in saveBikeIn) (*mcp.CallToolResult, savedBikeOut, error) {
	bought, err := t.optionalDate(in.BoughtOn)
	if err != nil {
		return nil, savedBikeOut{}, err
	}
	warranty, err := anyDate(in.WarrantyUntil)
	if err != nil {
		return nil, savedBikeOut{}, err
	}
	sold, err := t.optionalDate(in.SoldOn)
	if err != nil {
		return nil, savedBikeOut{}, err
	}
	if err := t.store.UpdateBike(ctx, in.Bike, store.BikeChange{
		New: in.New, NewName: in.NewName, Retired: in.Retired, Kind: in.Kind, Brand: in.Brand, Model: in.Model, Year: in.Year, Size: in.Size,
		WeightKg: in.WeightKg, BoughtOn: bought, Price: in.Price, Seller: in.Seller, Notes: in.Notes, Serial: in.Serial, Registry: in.Registry,
		WarrantyUntil: warranty, SoldOn: sold, SoldPrice: in.SoldPrice, Clear: texts(in.Clear),
	}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			err = fmt.Errorf("%w. If it is another bike and the user wants it added, set new", err)
		}
		return nil, savedBikeOut{}, err
	}
	return t.savedBike(ctx, cmp.Or(deref(in.NewName), in.Bike))
}

type showBikeIn struct {
	Bike    string `json:"bike" jsonschema:"the bike's name in the log"`
	Limit   int    `json:"limit,omitempty" jsonschema:"how many diary entries, newest first; 20 if omitted, 500 at most"`
	Numbers bool   `json:"numbers,omitempty" jsonschema:"true to see the frame, register and serial numbers; only when the user asks for them"`
}

type bikeOut struct {
	Name          string   `json:"name"`
	Retired       bool     `json:"retired,omitempty"`
	Kind          string   `json:"kind,omitempty"`
	Brand         string   `json:"brand,omitempty"`
	Model         string   `json:"model,omitempty"`
	Year          int      `json:"year,omitempty" jsonschema:"model year"`
	Size          string   `json:"size,omitempty"`
	WeightKg      float64  `json:"weight_kg,omitempty"`
	BoughtOn      string   `json:"bought_on,omitempty"`
	Price         *float64 `json:"price,omitempty"`
	Seller        string   `json:"seller,omitempty"`
	Notes         string   `json:"notes,omitempty"`
	WarrantyUntil string   `json:"warranty_until,omitempty"`
	SoldOn        string   `json:"sold_on,omitempty"`
	SoldPrice     *float64 `json:"sold_price,omitempty"`
	Serial        string   `json:"serial,omitempty" jsonschema:"frame number"`
	Registry      string   `json:"registry,omitempty" jsonschema:"its number in a register of bikes"`
	NumbersSaved  bool     `json:"numbers_saved,omitempty" jsonschema:"its frame or register number is saved; show_bike with numbers shows it"`
}

type bikePartOut struct {
	ID       int64    `json:"id"`
	Type     string   `json:"type"`
	Name     string   `json:"name,omitempty"`
	Brand    string   `json:"brand,omitempty"`
	Model    string   `json:"model,omitempty"`
	Km       *float64 `json:"km,omitempty" jsonschema:"its total km, on every bike"`
	AsOf     string   `json:"as_of,omitempty" jsonschema:"the km are from this day, not from today"`
	FittedOn string   `json:"fitted_on,omitempty"`
	Shared   []string `json:"shared_with,omitempty" jsonschema:"other bikes that use it too"`
	Serial   string   `json:"serial,omitempty"`
}

type yearOut struct {
	Year      int      `json:"year"`
	Km        *float64 `json:"km,omitempty" jsonschema:"km between the odometers of km_from and km_to; not the whole year if those days are not near its ends"`
	KmFrom    string   `json:"km_from,omitempty"`
	KmTo      string   `json:"km_to,omitempty"`
	Services  int      `json:"services"`
	Cost      float64  `json:"service_cost,omitempty" jsonschema:"what those services cost, as far as noted"`
	PartsCost float64  `json:"parts_cost,omitempty" jsonschema:"parts bought that year that are not on the bill of a service; the total is service_cost, parts_cost and other_cost together"`
	OtherCost float64  `json:"other_cost,omitempty" jsonschema:"from diary entries, such as a bike fit"`
}

type entryOut struct {
	Date      string   `json:"date"`
	Kind      string   `json:"kind" jsonschema:"service, parts, ride, measured or what the user noted, such as crash"`
	What      string   `json:"what"`
	Km        *float64 `json:"km,omitempty" jsonschema:"the bike's odometer, or for a ride its length"`
	Cost      *float64 `json:"cost,omitempty"`
	ServiceID int64    `json:"service_id,omitempty" jsonschema:"for update_service"`
	EntryID   int64    `json:"entry_id,omitempty" jsonschema:"for save_entry"`
	Link      string   `json:"link,omitempty" jsonschema:"where a receipt, photo or document is"`
}

type showBikeOut struct {
	Bike         bikeOut       `json:"bike"`
	OdometerKm   *float64      `json:"odometer_km,omitempty"`
	OdometerDate string        `json:"odometer_date,omitempty"`
	Parts        []bikePartOut `json:"parts" jsonschema:"what is on it now"`
	Jobs         []dueOut      `json:"jobs" jsonschema:"its recurring jobs, most urgent first"`
	Todos        []todoOut     `json:"todos,omitempty" jsonschema:"what is still to be done or bought for it, most urgent first"`
	Measurements []measuredOut `json:"measurements,omitempty" jsonschema:"the last value of each thing measured or set on the bike and the parts on it, newest first"`
	Years        []yearOut     `json:"years,omitempty"`
	Diary        []entryOut    `json:"diary" jsonschema:"what happened to it, newest first"`
	More         int           `json:"more,omitempty" jsonschema:"how many older entries were left out"`
	Warnings     []string      `json:"warnings,omitempty" jsonschema:"odometers in the log that contradict each other; tell the user and offer to correct the wrong one"`
}

func (t *tools) showBike(ctx context.Context, _ *mcp.CallToolRequest, in showBikeIn) (*mcp.CallToolResult, showBikeOut, error) {
	out := showBikeOut{Parts: []bikePartOut{}, Jobs: []dueOut{}, Diary: []entryOut{}}
	bikes, err := t.store.Bikes(ctx)
	if err != nil {
		return nil, out, err
	}
	if _, err := readOdometers([]odometerIn{{Bike: in.Bike}}, bikes); err != nil {
		return nil, out, err
	}
	b := bikes[slices.IndexFunc(bikes, func(b store.Bike) bool { return key(b.Name) == key(in.Bike) })]
	out.Bike = toBikeOut(b, in.Numbers)

	parts, err := t.store.Parts(ctx)
	if err != nil {
		return nil, out, err
	}
	visits, err := t.store.History(ctx, store.VisitFilter{Bike: b.Name})
	if err != nil {
		return nil, out, err
	}
	rides, err := t.store.Rides(ctx, b.Name, nil)
	if err != nil {
		return nil, out, err
	}
	known, err := t.known(ctx, nil, bikes)
	if err != nil {
		return nil, out, err
	}
	for _, c := range maintenance.Clashes(known.log) {
		if c.After.Bike == b.Name {
			out.Warnings = append(out.Warnings, c.String())
		}
	}
	if last := maintenance.LastLogged(b.Name, known.log); last != nil {
		out.OdometerKm, out.OdometerDate = round(last.Km), dateString(last.On)
	}
	for _, p := range parts {
		i := slices.IndexFunc(p.Uses, func(u maintenance.Use) bool { return u.Bike == b.Name && u.DistanceKm == nil })
		if i < 0 {
			continue
		}
		on := bikesNow(p)
		o := bikePartOut{ID: p.ID, Type: p.Type, Name: p.Name, Brand: p.Brand, Model: p.Model, FittedOn: dateString(p.Uses[i].FittedOn),
			Shared: slices.DeleteFunc(slices.Clone(on), func(s string) bool { return s == b.Name })}
		if in.Numbers {
			o.Serial = p.Serial
		}
		if km, err := p.Km(known.all); err == nil {
			o.Km, o.AsOf = round(km), asOf(known.oldOf(on...))
		}
		out.Parts = append(out.Parts, o)
	}
	slices.SortStableFunc(out.Parts, func(a, b bikePartOut) int { return strings.Compare(a.Type, b.Type) })

	_, due, err := t.listDue(ctx, nil, listDueIn{})
	if err != nil {
		return nil, out, fmt.Errorf("what is due: %w", err)
	}
	for _, j := range due.Jobs {
		if j.Bike == b.Name {
			out.Jobs = append(out.Jobs, j)
		}
	}
	for _, a := range due.Todos {
		if a.Bike == b.Name {
			out.Todos = append(out.Todos, a)
		}
	}
	entries, err := t.store.Entries(ctx)
	if err != nil {
		return nil, out, err
	}
	bought := map[int]maintenance.YearSpending{} // what is on no bill of a service
	for _, y := range maintenance.Spending(slices.DeleteFunc(maintenance.Expenses(nil, nil, parts, entries), func(e maintenance.Expense) bool { return e.Bike != b.Name })) {
		bought[y.Year] = y
	}
	for _, y := range maintenance.Years(b.Name, known.log, visits) {
		o := yearOut{Year: y.Year, KmFrom: dateString(y.From), KmTo: dateString(y.To), Services: y.Services, Cost: y.Cost, PartsCost: bought[y.Year].Parts, OtherCost: bought[y.Year].Other}
		if y.Km != nil {
			o.Km = round(*y.Km)
		}
		out.Years = append(out.Years, o)
		delete(bought, y.Year)
	}
	for year, y := range bought {
		if year != 0 && y.Total() > 0 {
			out.Years = append(out.Years, yearOut{Year: year, PartsCost: y.Parts, OtherCost: y.Other})
		}
	}
	slices.SortFunc(out.Years, func(a, b yearOut) int { return cmp.Compare(b.Year, a.Year) })
	measured, err := t.store.Measurements(ctx)
	if err != nil {
		return nil, out, err
	}
	out.Measurements = latestOf(measured, b.Name, out.Parts)
	diary := maintenance.Diary(b.Name, visits, parts, rides, entries, measured)
	limit := 20
	if in.Limit > 0 {
		limit = min(in.Limit, 500)
	}
	if len(diary) > limit {
		out.More, diary = len(diary)-limit, diary[:limit]
	}
	for _, e := range diary {
		o := entryOut{Date: e.On.Format(maintenance.DateLayout), Kind: e.Kind, What: e.Text, Cost: e.Cost, ServiceID: e.ServiceID, EntryID: e.EntryID, Link: e.Link}
		if e.Km != nil {
			o.Km = round(*e.Km)
		}
		out.Diary = append(out.Diary, o)
	}
	return nil, out, nil
}

func deref[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}
