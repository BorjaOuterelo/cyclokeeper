package server

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNumbersAreShownOnlyOnRequest(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	var saved savedBikeOut
	c.must("save_bike", obj{"bike": "Road", "serial": "WX-SECRET", "registry": "RG-SECRET", "warranty_until": "2028-01-01"}, &saved)
	c.must("fit_part", obj{"bike": "Road", "type": "Battery", "odometer_km": 10, "serial": "BT-SECRET"}, nil)
	var bike showBikeOut
	c.must("show_bike", obj{"bike": "Road"}, &bike)
	var parts listPartsOut
	c.must("list_parts", obj{}, &parts)
	for name, out := range map[string]any{"save_bike": saved, "show_bike": bike, "list_parts": parts} {
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "SECRET") || !strings.Contains(string(b), "numbers_saved") {
			t.Errorf("%s = %s", name, b)
		}
	}
	bike, parts = showBikeOut{}, listPartsOut{}
	c.must("show_bike", obj{"bike": "Road", "numbers": true}, &bike)
	c.must("list_parts", obj{"numbers": true}, &parts)
	if bike.Bike.Serial != "WX-SECRET" || bike.Bike.Registry != "RG-SECRET" || parts.Parts[0].Serial != "BT-SECRET" {
		t.Errorf("asked for: %+v, %+v", bike.Bike, parts.Parts)
	}
	if bike.Bike.WarrantyUntil != "2028-01-01" {
		t.Errorf("warranty = %+v", bike.Bike)
	}
}

func TestSpending(t *testing.T) {
	srv, _ := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_bike", obj{"bike": "Gravel", "new": true}, nil)
	c.must("save_bike", obj{"bike": "Road", "bought_on": "2026-01-02", "price": 2000}, nil)
	var visit logServiceOut
	c.must("log_service", obj{"bike": "Road", "date": "2026-03-01", "labour_cost": 40, "parts_cost": 30, "work": []obj{{"title": "New chain"}}}, &visit)
	var fitted fitPartOut
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 10, "date": "2026-03-01", "price": 30}, &fitted)
	if len(fitted.Warnings) != 1 || !strings.Contains(fitted.Warnings[0], "billed_in") {
		t.Errorf("may be counted twice: %+v", fitted.Warnings)
	}
	var updated checkedPartOut
	c.must("update_part", obj{"part_id": 1, "billed_in": visit.Logged.ID}, &updated)
	if len(updated.Warnings) != 0 || *updated.BilledIn != visit.Logged.ID {
		t.Errorf("updated = %+v", updated)
	}
	c.must("fit_part", obj{"bike": "Gravel", "type": "Rear Tire", "odometer_km": 10, "date": "2026-04-01", "bought_on": "2025-12-01", "price": 45}, nil)
	c.must("fit_part", obj{"bike": "Gravel", "type": "Front Tire", "odometer_km": 10, "date": "2026-04-01"}, nil)

	var out spendingOut
	c.must("show_spending", obj{}, &out)
	if len(out.Years) != 2 || out.Years[0].Year != 2026 || out.Years[0].Total != 70 || out.Years[0].Bikes != 2000 || out.Years[0].NoPrice != 1 || out.Years[1].Parts != 45 {
		t.Errorf("years = %+v", out.Years)
	}
	if len(out.Items) != 0 {
		t.Errorf("a list nobody asked for: %+v", out.Items)
	}
	out = spendingOut{}
	c.must("show_spending", obj{"year": 2026, "bike": "gravel"}, &out)
	if len(out.Years) != 1 || out.Years[0].Total != 0 || len(out.Items) != 1 || out.Items[0].Amount != nil || !strings.Contains(out.Items[0].What, "Front Tire") {
		t.Errorf("one bike and year = %+v", out)
	}
	var bike showBikeOut
	c.must("show_bike", obj{"bike": "Road"}, &bike)
	if y := bike.Years[0]; y.Cost != 70 || y.PartsCost != 0 {
		t.Errorf("year of the bike = %+v", y)
	}
	bike = showBikeOut{}
	c.must("show_bike", obj{"bike": "Gravel"}, &bike)
	if y := bike.Years; len(y) != 2 || y[1].Year != 2025 || y[1].PartsCost != 45 {
		t.Errorf("a year with nothing but a purchase = %+v", y)
	}
	c.refused("show_spending", obj{"bike": "Raod"}, "known bikes")
}

func TestHoursAreRemembered(t *testing.T) {
	srv, now := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "MTB", "new": true}, nil)
	c.must("save_job", obj{"bike": "MTB", "job": "Fork service", "every_hours": 50, "start_date": "2026-03-01"}, nil)
	save := func(reading obj) dueOut {
		t.Helper()
		reading["bike"] = "MTB"
		c.must("save_odometers", obj{"readings": []obj{reading}}, nil)
		var out listDueOut
		c.must("list_due", obj{}, &out)
		return out.Jobs[0]
	}
	if j := save(obj{"km": 100}); j.Status != "needs_reading" || !strings.Contains(j.Missing[0], "since 2026-03-01") {
		t.Errorf("nothing known: %+v", j)
	}
	if j := save(obj{"hours": 32, "hours_since": "2026-03-01"}); j.Status != "ok" || j.Next != "after 18 more riding hours" {
		t.Errorf("saved: %+v", j)
	}
	*now = now.AddDate(0, 0, 9)
	if j := save(obj{"km": 200}); j.Status != "needs_reading" || !strings.Contains(j.Missing[0], "since 2026-05-01") || j.Usage[0] != "32 of 50 h" {
		t.Errorf("only the new ones are asked for: %+v", j)
	}
	if j := save(obj{"hours": 18, "hours_since": "2026-05-01"}); j.Status != "due" {
		t.Errorf("added up: %+v", j)
	}
	// Saved rides can only say that it is at least that much.
	c.must("log_service", obj{"bike": "MTB", "job": "Fork service", "date": "2026-05-05"}, nil)
	c.must("save_rides", obj{"rides": []obj{{"bike": "MTB", "date": "2026-05-06", "km": 500, "hours": 51}}}, nil)
	var out listDueOut
	c.must("list_due", obj{}, &out)
	if out.Jobs[0].Status != "due" {
		t.Errorf("the rides alone are enough: %+v", out.Jobs[0])
	}
	var odo odometersOut
	c.must("list_odometers", obj{}, &odo)
	if len(odo.Hours) != 2 || odo.Hours[1].Hours != 18 {
		t.Errorf("hours = %+v", odo.Hours)
	}
}
