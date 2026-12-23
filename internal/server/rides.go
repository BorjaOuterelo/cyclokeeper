package server

import (
	"context"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

type weather struct {
	Condition    string   `json:"condition,omitempty" jsonschema:"such as Rain or Cloudy, as the source spells it"`
	TemperatureC *float64 `json:"temperature_c,omitempty"`
	Humidity     *float64 `json:"humidity,omitempty" jsonschema:"percent"`
	WindMs       *float64 `json:"wind_ms,omitempty" jsonschema:"metres per second"`
}

type logRideIn struct {
	Bike    string  `json:"bike" jsonschema:"bike name from list_jobs"`
	Date    string  `json:"date" jsonschema:"day of the ride, YYYY-MM-DD"`
	Km      float64 `json:"km" jsonschema:"distance of this ride, in km"`
	Wet     bool    `json:"wet" jsonschema:"whether the chain got wet or muddy, as the user says; false for a light spray"`
	Note    string  `json:"note,omitempty" jsonschema:"what the user said about the conditions, in their own words"`
	RideID  string  `json:"ride_id,omitempty" jsonschema:"the ride's id in the ride source, so that it is saved once"`
	Weather weather `json:"weather,omitzero" jsonschema:"what the ride source says"`
	ID      int64   `json:"id,omitempty" jsonschema:"to correct a saved ride that has no ride_id: its id from list_rides"`
}

type rideOut struct {
	ID      int64   `json:"id"`
	Bike    string  `json:"bike"`
	Date    string  `json:"date"`
	Km      float64 `json:"km"`
	Hours   float64 `json:"hours,omitempty"`
	Title   string  `json:"title,omitempty"`
	Wet     bool    `json:"wet"`
	Unasked bool    `json:"wet_unknown,omitempty" jsonschema:"nobody has said whether it was wet"`
	Note    string  `json:"note,omitempty"`
	RideID  string  `json:"ride_id,omitempty"`
	Weather weather `json:"weather,omitzero"`
}

func toRideOut(r maintenance.Ride) rideOut {
	return rideOut{ID: r.ID, Bike: r.Bike, Date: r.On.Format(maintenance.DateLayout), Km: r.Km, Hours: r.Hours, Title: r.Title,
		Wet: r.Wet, Unasked: !r.WetKnown, Note: r.Note, RideID: r.SourceID, Weather: weather(r.Weather)}
}

func (t *tools) logRide(ctx context.Context, _ *mcp.CallToolRequest, in logRideIn) (*mcp.CallToolResult, rideOut, error) {
	on, err := t.dateOrToday(in.Date)
	if err != nil {
		return nil, rideOut{}, err
	}
	r, err := t.store.SaveRide(ctx, in.ID, maintenance.Ride{Bike: in.Bike, On: on, Km: in.Km, Wet: in.Wet,
		Note: in.Note, SourceID: in.RideID, Weather: maintenance.Weather(in.Weather)})
	if err != nil {
		return nil, rideOut{}, err
	}
	return nil, toRideOut(r), nil
}

type importRideIn struct {
	Bike   string  `json:"bike" jsonschema:"bike name from list_jobs"`
	Date   string  `json:"date" jsonschema:"day of the ride, YYYY-MM-DD"`
	Km     float64 `json:"km" jsonschema:"distance of this ride, in km"`
	Hours  float64 `json:"hours,omitempty" jsonschema:"moving time, in hours"`
	Title  string  `json:"title,omitempty"`
	RideID string  `json:"ride_id,omitempty" jsonschema:"the ride's id in its source, so that it is saved once"`
}

type importRidesIn struct {
	Rides []importRideIn `json:"rides" jsonschema:"up to 500 at a time"`
}

type importRidesOut struct {
	Added   int `json:"added"`
	Updated int `json:"updated" jsonschema:"rides that were already there"`
}

func (t *tools) importRides(ctx context.Context, _ *mcp.CallToolRequest, in importRidesIn) (*mcp.CallToolResult, importRidesOut, error) {
	var out importRidesOut
	if n := len(in.Rides); n == 0 || n > 500 {
		return nil, out, fmt.Errorf("give 1 to 500 rides, not %d", n)
	}
	var rides []maintenance.Ride
	for _, r := range in.Rides {
		if r.Date == "" {
			return nil, out, fmt.Errorf("a ride of %s has no date", r.Bike)
		}
		on, err := t.dateOrToday(r.Date)
		if err != nil {
			return nil, out, err
		}
		rides = append(rides, maintenance.Ride{Bike: r.Bike, On: on, Km: r.Km, Hours: r.Hours, Title: r.Title, SourceID: r.RideID})
	}
	var err error
	out.Added, out.Updated, err = t.store.ImportRides(ctx, rides)
	return nil, out, err
}

type listRidesIn struct {
	Limit int    `json:"limit,omitempty" jsonschema:"how many to return, newest first; 100 if omitted"`
	Bike  string `json:"bike,omitempty" jsonschema:"bike name from list_jobs; all if omitted"`
	Since string `json:"since,omitempty" jsonschema:"first day, YYYY-MM-DD"`
}

type listRidesOut struct {
	Rides []rideOut `json:"rides"`
	More  int       `json:"more,omitempty" jsonschema:"how many older ones were left out"`
}

func (t *tools) listRides(ctx context.Context, _ *mcp.CallToolRequest, in listRidesIn) (*mcp.CallToolResult, listRidesOut, error) {
	out := listRidesOut{Rides: []rideOut{}}
	since, err := t.optionalDate(in.Since)
	if err != nil {
		return nil, out, err
	}
	bikes, err := t.store.Bikes(ctx)
	if err != nil {
		return nil, out, err
	}
	if in.Bike != "" && !slices.ContainsFunc(bikes, func(b store.Bike) bool { return key(b.Name) == key(in.Bike) }) {
		return nil, out, fmt.Errorf("bike %q: %w", in.Bike, store.ErrNotFound)
	}
	rides, err := t.store.Rides(ctx, in.Bike, since)
	limit := in.Limit
	if limit <= 0 {
		limit = 100
	}
	if len(rides) > limit {
		out.More, rides = len(rides)-limit, rides[:limit]
	}
	for _, r := range rides {
		out.Rides = append(out.Rides, toRideOut(r))
	}
	return nil, out, err
}
