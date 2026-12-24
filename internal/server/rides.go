package server

import (
	"context"
	"fmt"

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

type rideIn struct {
	Bike    string   `json:"bike,omitempty" jsonschema:"the bike's name in the log; required for a new ride, like date and km"`
	Date    string   `json:"date,omitempty" jsonschema:"day of the ride, YYYY-MM-DD"`
	Km      *float64 `json:"km,omitempty" jsonschema:"distance of this ride, in km"`
	Hours   float64  `json:"hours,omitempty" jsonschema:"moving time, in hours"`
	Title   string   `json:"title,omitempty"`
	Wet     *bool    `json:"wet,omitempty" jsonschema:"only if the user said it: whether the chain got wet or muddy; false for a light spray"`
	Note    string   `json:"note,omitempty" jsonschema:"what the user said about the conditions, in their own words"`
	RideID  string   `json:"ride_id,omitempty" jsonschema:"the ride's id in the ride source, so that it is saved once"`
	Weather weather  `json:"weather,omitzero" jsonschema:"what the ride source says"`
	ID      int64    `json:"id,omitempty" jsonschema:"to add to or correct a saved ride: its id from ask_about or list_rides, with only the fields that are new"`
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

type saveRidesIn struct {
	Rides []rideIn `json:"rides" jsonschema:"up to 500 at a time"`
}

type saveRidesOut struct {
	Added   int       `json:"added"`
	Updated int       `json:"updated" jsonschema:"rides that were already there"`
	Rides   []rideOut `json:"rides,omitempty" jsonschema:"as they are saved now, if there are only a few"`
}

func (t *tools) saveRides(ctx context.Context, _ *mcp.CallToolRequest, in saveRidesIn) (*mcp.CallToolResult, saveRidesOut, error) {
	var out saveRidesOut
	if n := len(in.Rides); n == 0 || n > 500 {
		return nil, out, fmt.Errorf("give 1 to 500 rides, not %d", n)
	}
	var changes []store.RideChange
	for i, r := range in.Rides {
		on, err := t.optionalDate(r.Date)
		if err != nil {
			return nil, out, fmt.Errorf("ride %d of the list: %w", i+1, err)
		}
		changes = append(changes, store.RideChange{ID: r.ID, Bike: r.Bike, On: on, Km: r.Km, Hours: r.Hours, Title: r.Title, Wet: r.Wet, Note: r.Note,
			SourceID: r.RideID, Weather: maintenance.Weather(r.Weather)})
	}
	rides, added, err := t.store.SaveRides(ctx, changes)
	if err != nil {
		return nil, out, err
	}
	out.Added, out.Updated = added, len(rides)-added
	if len(rides) <= maxAsk {
		for _, r := range rides {
			out.Rides = append(out.Rides, toRideOut(r))
		}
	}
	return nil, out, nil
}

type listRidesIn struct {
	Limit int    `json:"limit,omitempty" jsonschema:"how many to return, newest first; 100 if omitted"`
	Bike  string `json:"bike,omitempty" jsonschema:"the bike's name in the log; all if omitted"`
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
	if in.Bike != "" {
		if _, err := readOdometers([]odometerIn{{Bike: in.Bike}}, bikes); err != nil {
			return nil, out, err
		}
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
