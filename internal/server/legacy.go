package server

import (
	"context"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// oldTools were merged into others. They still work, because an assistant that
// is connected keeps its list of tools for a while, but new ones don't see them.
var oldTools = []string{"add_bike", "update_bike", "log_ride", "import_rides", "add_past_part"}

func hideOldTools(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if list, ok := res.(*mcp.ListToolsResult); ok && err == nil {
			shown := *list
			shown.Tools = slices.DeleteFunc(slices.Clone(list.Tools), func(t *mcp.Tool) bool { return slices.Contains(oldTools, t.Name) })
			return &shown, nil
		}
		return res, err
	}
}

type addBikeIn struct {
	Name string `json:"name" jsonschema:"use the same name as in the user's ride source"`
}

func (t *tools) addBike(ctx context.Context, _ *mcp.CallToolRequest, in addBikeIn) (*mcp.CallToolResult, savedBikeOut, error) {
	if err := t.store.AddBike(ctx, in.Name); err != nil {
		return nil, savedBikeOut{}, err
	}
	return t.savedBike(ctx, in.Name)
}

// logRide saves one ride with its answer. The new tool takes the same fields.
func (t *tools) logRide(ctx context.Context, _ *mcp.CallToolRequest, in rideIn) (*mcp.CallToolResult, rideOut, error) {
	if in.Wet == nil {
		in.Wet = new(bool) // it was asked for, so leaving it out meant dry
	}
	if in.Date == "" {
		on, err := t.dateOrToday("")
		if err != nil {
			return nil, rideOut{}, err
		}
		in.Date = dateString(&on)
	}
	_, out, err := t.saveRides(ctx, nil, saveRidesIn{Rides: []rideIn{in}})
	if err != nil {
		return nil, rideOut{}, err
	}
	return nil, out.Rides[0], nil
}
