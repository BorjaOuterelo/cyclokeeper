package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAsksBeforeDeletingHistory(t *testing.T) {
	srv, _ := start(t)
	plain := connect(t, srv.URL) // cannot show a form, so it deletes at once
	plain.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	for _, on := range []string{"2026-01-01", "2026-02-01", "2026-03-01", "2026-04-01"} {
		plain.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 100, "date": on}, nil)
	}
	plain.must("log_service", obj{"bike": "Road", "date": "2026-01-02", "work": []obj{{"title": "Clean", "part_id": 1, "part_km": 0}}, "done_by": "Bike shop"}, nil)
	plain.must("delete_part", obj{"part_id": 4}, nil)

	var asked []string
	answer := &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm": true}}
	form := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked = append(asked, req.Params.Message)
			return answer, nil
		},
	})
	session, err := form.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: withKey{}}, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	c := client{t, session}

	calls := []struct {
		tool string
		args obj
		says string
	}{
		{"delete_service", obj{"id": 1}, "Clean on Chain #1, by Bike shop"},
		{"merge_parts", obj{"into": 1, "parts": []int64{2}}, "Chain #2"},
		{"delete_part", obj{"part_id": 1}, "Chain #1"},
	}
	for _, no := range []*mcp.ElicitResult{{Action: "decline"}, {Action: "cancel"}, {Action: "accept"}, {Action: "accept", Content: map[string]any{"confirm": false}}} {
		yes := answer
		answer = no
		for _, call := range calls {
			c.refused(call.tool, call.args, "nothing was changed")
		}
		answer = yes
	}
	asked = nil
	for i, call := range calls {
		c.must(call.tool, call.args, nil)
		if len(asked) != i+1 || !strings.Contains(asked[i], call.says) {
			t.Errorf("%s asked %q", call.tool, asked)
		}
	}
	asked = nil
	c.refused("delete_part", obj{"part_id": 99}, "not found")
	c.refused("delete_service", obj{"id": 99}, "not found")
	c.refused("merge_parts", obj{"into": 3, "parts": []int64{99}}, "not found")
	if len(asked) != 0 {
		t.Errorf("asked about what is not there: %q", asked)
	}
}
