package server

import (
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// refused runs a tool that must fail and checks what the answer says.
func (c client) refused(tool string, args obj, says ...string) {
	c.t.Helper()
	res, err := c.s.CallTool(c.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		c.t.Fatalf("%s: %v", tool, err)
	}
	if !res.IsError {
		c.t.Errorf("%s(%v): accepted", tool, args)
		return
	}
	text := res.Content[0].(*mcp.TextContent).Text
	for _, s := range says {
		if !strings.Contains(text, s) {
			c.t.Errorf("%s(%v) says %q, want %q in it", tool, args, text, s)
		}
	}
}

// A job must never look fine because of a wrong odometer.
func TestContradictingOdometers(t *testing.T) {
	srv, _ := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Check bolts", "every_km": 1000}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 1000, "part_type": "Chain"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 100, "date": "2026-01-01", "replace_after_km": 3000}, nil)
	c.must("log_service", obj{"bike": "Road", "date": "2026-01-01", "odometer_km": 100, "work": []obj{{"job": "Check bolts"}, {"job": "Wax chain"}}}, nil)
	c.must("log_service", obj{"bike": "Road", "date": "2026-04-01", "odometer_km": 4000, "work": []obj{{"title": "Wash"}}}, nil) // meant 400
	c.refused("log_service", obj{"bike": "Road", "date": "2026-04-10", "odometer_km": 405, "work": []obj{{"title": "Wash"}}}, "4000.0 km on 2026-04-01 (service 2)")

	const clash = "4000.0 km on 2026-04-01 (service 2)"
	var saved saveOdometersOut
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 410}}}, &saved)
	if len(saved.Warnings) != 1 || !strings.Contains(saved.Warnings[0], clash) {
		t.Errorf("warnings on saving = %q", saved.Warnings)
	}
	due := func(args obj) listDueOut {
		t.Helper()
		var out listDueOut
		c.must("list_due", args, &out)
		return out
	}
	for name, args := range map[string]obj{"saved": {}, "given": {"odometers": []obj{{"bike": "Road", "km": 411}}}} {
		out := due(args)
		if len(out.Jobs) != 3 || len(out.Warnings) != 1 {
			t.Fatalf("%s: %+v", name, out)
		}
		for _, j := range out.Jobs {
			if j.Status != "needs_reading" || len(j.Missing) != 1 || !strings.Contains(j.Missing[0], clash) {
				t.Errorf("%s, %s: %s, missing %q", name, j.Job, j.Status, j.Missing)
			}
		}
	}
	var bike showBikeOut
	c.must("show_bike", obj{"bike": "Road"}, &bike)
	if len(bike.Warnings) != 1 || *bike.OdometerKm != 410 {
		t.Errorf("bike page: %q, %v", bike.Warnings, *bike.OdometerKm)
	}

	c.must("update_service", obj{"id": 2, "odometer_km": 400}, nil)
	out := due(obj{})
	if len(out.Warnings) != 0 || slices.ContainsFunc(out.Jobs, func(j dueOut) bool { return j.Status != "ok" }) {
		t.Errorf("corrected: %+v", out)
	}

	var imported listPartsOut
	c.must("import_parts", obj{"bike": "Road", "odometer_km": 410, "parts": []obj{{"type": "Saddle", "distance_km": 400, "current": true, "fitted_on": "2026-02-01"}}}, &imported)
	if len(imported.Warnings) != 1 || !strings.Contains(imported.Warnings[0], "when Saddle #2 went on") {
		t.Errorf("import = %q", imported.Warnings)
	}
}

func TestUnknownNamesAreNamed(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Fork", "every_hours": 50}, nil)
	c.refused("list_rides", obj{"bike": "Raod"}, "known bikes: Road")
	c.refused("list_due", obj{"hours": []obj{{"bike": "Road", "job": "Frok", "hours": 5}}}, "jobs of Road: Fork")
	c.refused("list_due", obj{"hours": []obj{{"bike": "Raod", "job": "Fork", "hours": 5}}}, "known bikes: Road")
	c.refused("get_history", obj{"job": "Frok"}, "jobs: Fork")
	c.refused("log_service", obj{"bike": "Road", "job": "Frok"}, "jobs of Road: Fork")
}

func TestAServiceLoggedTwice(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Sealant", "every_days": 90}, nil)
	var out logServiceOut
	c.must("log_service", obj{"bike": "Road", "job": "Sealant", "date": "2026-04-01"}, &out)
	if len(out.Warnings) != 0 {
		t.Errorf("first: %q", out.Warnings)
	}
	c.must("log_service", obj{"bike": "Road", "job": "sealant", "date": "2026-04-01"}, &out)
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "service 1") || !strings.Contains(out.Warnings[0], "delete_service") {
		t.Errorf("second: %q", out.Warnings)
	}
}

func TestSaveJobTellsWhatItDid(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_bike", obj{"bike": "Gravel", "new": true}, nil)
	save := func(args obj) savedJobOut {
		t.Helper()
		var out savedJobOut
		c.must("save_job", args, &out)
		return out
	}
	if got := save(obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}); !got.Created || got.EveryKm != 300 || got.Similar != nil {
		t.Errorf("first: %+v", got)
	}
	if got := save(obj{"bike": "Gravel", "job": "Wax the chain", "every_km": 300, "part_type": "Chain"}); !got.Created || !slices.Equal(got.Similar, []string{"Wax chain"}) {
		t.Errorf("second spelling: %+v", got)
	}
	if got := save(obj{"bike": "Gravel", "job": "Wax the chain", "remove": true}); !got.Removed || got.Job != "Wax the chain" {
		t.Errorf("removed: %+v", got)
	}
	if got := save(obj{"bike": "Gravel", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}); got.Similar != nil {
		t.Errorf("same name on two bikes: %+v", got)
	}
	if got := save(obj{"bike": "Road", "job": "Wax chain", "new_name": "Hot wax"}); got.Created || got.Job != "Hot wax" || !slices.Equal(got.AlsoRenamed, []string{"Gravel"}) {
		t.Errorf("renamed: %+v", got)
	}
	c.refused("save_job", obj{"bike": "Road", "job": "Hot wax", "remove": true, "every_km": 5}, "only bike and job")
}

func TestClearingThroughTools(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_bike", obj{"bike": "Road", "price": 1500}, nil)
	c.must("save_bike", obj{"bike": "Road", "clear": []string{"price"}}, nil)
	var bike showBikeOut
	c.must("show_bike", obj{"bike": "Road"}, &bike)
	if bike.Bike.Price != nil {
		t.Errorf("bike = %+v", bike.Bike)
	}
	c.refused("save_bike", obj{"bike": "Road", "clear": []string{"name"}}, "bought_on price")

	c.must("save_job", obj{"bike": "Road", "job": "Bolts", "every_days": 30, "start_date": "2026-04-01"}, nil)
	var job savedJobOut
	c.must("save_job", obj{"bike": "Road", "job": "Bolts", "clear": []string{"start_date"}}, &job)
	if job.StartDate != "" {
		t.Errorf("job = %+v", job)
	}

	var fitted fitPartOut
	c.must("fit_part", obj{"bike": "Road", "type": "Saddle", "odometer_km": 0, "price": 40}, &fitted)
	var part partOut
	c.must("update_part", obj{"part_id": 1, "clear": []string{"price"}}, &part)
	if part.Price != nil {
		t.Errorf("part = %+v", part)
	}
	var use checkedPartOut
	c.must("correct_use", obj{"part_id": 1, "use_id": fitted.Fitted.Uses[0].ID, "clear": []string{"fitted_on"}}, &use)
	if use.Uses[0].FittedOn != "" {
		t.Errorf("use = %+v", use)
	}
	c.must("log_service", obj{"bike": "Road", "job": "Bolts", "odometer_km": 10, "cost": 5}, nil)
	var service serviceOut
	c.must("update_service", obj{"id": 1, "clear": []string{"cost", "odometer_km"}}, &service)
	if service.Cost != nil || service.OdometerKm != nil {
		t.Errorf("service = %+v", service)
	}
}
