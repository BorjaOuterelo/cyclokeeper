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
	Wet     bool    `json:"wet"`
	Note    string  `json:"note,omitempty"`
	RideID  string  `json:"ride_id,omitempty"`
	Weather weather `json:"weather,omitzero"`
}

func toRideOut(r maintenance.Ride) rideOut {
	return rideOut{r.ID, r.Bike, r.On.Format(maintenance.DateLayout), r.Km, r.Wet, r.Note, r.SourceID, weather(r.Weather)}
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

type listRidesIn struct {
	Bike  string `json:"bike,omitempty" jsonschema:"bike name from list_jobs; all if omitted"`
	Since string `json:"since,omitempty" jsonschema:"first day, YYYY-MM-DD"`
}

type listRidesOut struct {
	Rides []rideOut `json:"rides"`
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
	for _, r := range rides {
		out.Rides = append(out.Rides, toRideOut(r))
	}
	return nil, out, err
}
