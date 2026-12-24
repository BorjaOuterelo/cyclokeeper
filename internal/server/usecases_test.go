package server

import (
	"slices"
	"strings"
	"testing"
)

// These came out of real conversations with an assistant.

func TestListPartsSaysWhatIsShared(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	for _, b := range []string{"Road", "Trainer", "MTB"} {
		c.must("save_bike", obj{"bike": b, "new": true}, nil)
	}
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 100}, nil)
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 100}, {"bike": "Trainer", "km": 0}}}, nil)
	c.must("share_parts", obj{"bike": "Road", "with": "Trainer", "types": []string{"Chain", "Pedals"}, "with_odometer_km": 0}, nil)

	for name, args := range map[string]obj{"all": {}, "one side": {"bike": "Road"}, "other side": {"bike": "Trainer"}} {
		var out listPartsOut
		c.must("list_parts", args, &out)
		if len(out.Shared) != 1 || out.Shared[0].With != "Trainer" || !slices.Equal(out.Shared[0].Types, []string{"Chain", "Pedals"}) {
			t.Errorf("%s: shared = %+v, want the pedals too, though none are tracked", name, out.Shared)
		}
	}
	var out listPartsOut
	c.must("list_parts", obj{"bike": "MTB"}, &out)
	if len(out.Shared) != 0 {
		t.Errorf("MTB shares nothing: %+v", out.Shared)
	}
}

// An assistant that looks for a name here must not take another bike for it.
func TestListPartsNamesEveryBike(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_bike", obj{"bike": "ET", "new": true}, nil)
	c.must("save_bike", obj{"bike": "ET", "retired": true}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 100}, nil)
	var out listPartsOut
	c.must("list_parts", obj{"include_retired": true}, &out)
	if !slices.Equal(out.Bikes, []string{"Road"}) || !slices.Equal(out.RetiredBikes, []string{"ET"}) {
		t.Errorf("bikes = %q, retired = %q", out.Bikes, out.RetiredBikes)
	}
	out = listPartsOut{}
	if c.must("list_parts", obj{"bike": "Road"}, &out); out.Bikes != nil || out.RetiredBikes != nil {
		t.Errorf("one bike was asked for: %q, %q", out.Bikes, out.RetiredBikes)
	}
}

// What was done is worth keeping, also when nobody knows how far it carries.
func TestTopUpWithoutItsKm(t *testing.T) {
	srv, _ := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 0, "date": "2026-01-01"}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Check sealant", "every_days": 90, "start_date": "2026-01-01"}, nil)
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "odometer_km": 1000, "date": "2026-04-01"}, nil)

	var out logServiceOut
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "top_up": true, "products": "drip wax", "odometer_km": 1290}, &out)
	if w := out.Logged.Work[0]; !w.TopUp || w.Products != "drip wax" {
		t.Errorf("logged = %+v", w)
	}
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "top_up_km") {
		t.Errorf("warnings = %q", out.Warnings)
	}
	if d := out.Due[0]; d.Status != "soon" || !strings.HasPrefix(d.Usage[0], "290 of 300 km") {
		t.Errorf("a top-up of unknown worth must not buy km: %+v", d)
	}
	out = logServiceOut{}
	c.must("log_service", obj{"bike": "Road", "job": "Check sealant", "top_up": true}, &out)
	if d := out.Due[0]; d.Status != "due" || d.LastDone != "never, counted from 2026-01-01" {
		t.Errorf("sealant = %+v", d)
	}
	if len(out.Warnings) != 1 || strings.Contains(out.Warnings[0], "top_up_km") { // it counts days
		t.Errorf("sealant warnings = %q", out.Warnings)
	}

	out = logServiceOut{}
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "top_up_km": 100}, nil)
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "top_up": true, "odometer_km": 1295}, &out)
	if len(out.Warnings) != 0 && strings.Contains(out.Warnings[0], "top_up_km") {
		t.Errorf("known now: %q", out.Warnings)
	}
}

func TestSameWorkTwiceOnASharedPart(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_bike", obj{"bike": "Trainer", "new": true}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 0, "date": "2026-01-01"}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}, nil)
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 100, "date": "2026-04-01"}, {"bike": "Trainer", "km": 0, "date": "2026-04-01"}}}, nil)
	c.must("share_parts", obj{"bike": "Road", "with": "Trainer", "types": []string{"Chain"}, "with_odometer_km": 0, "date": "2026-04-01"}, nil)
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "odometer_km": 200, "other_odometers": []obj{{"bike": "Trainer", "km": 50}}, "date": "2026-04-10"}, nil)

	again := obj{"bike": "Road", "job": "Wax chain", "odometer_km": 200, "date": "2026-04-10"}
	c.refused("log_service", again, "Wax chain was already logged for 2026-04-10, as service 1", "current odometer of Trainer")
	other := obj{"bike": "Road", "job": "Wax chain", "odometer_km": 210, "date": "2026-04-11"}
	c.refused("log_service", other, "cannot work out the km")
}

func TestCorrectingTheOdometerOfAWaxing(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_wax", obj{"name": "Pot", "filled_on": "2026-01-01"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "name": "A", "odometer_km": 1000, "date": "2026-02-01"}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}, nil)
	c.must("log_service", obj{"bike": "Road", "odometer_km": 1200, "date": "2026-03-01", "work": []obj{
		{"job": "Wax chain", "wax_id": 0, "measurements": []obj{{"what": "chain wear", "value": 0.1}}}, {"title": "Wash"}}}, nil)

	var out serviceOut
	c.must("update_service", obj{"id": 1, "odometer_km": 1250}, &out)
	w := out.Work[0]
	if *out.OdometerKm != 1250 || *w.PartKm != 250 || w.WaxID != nil || len(w.Measurements) != 1 || len(out.Work) != 2 {
		t.Errorf("corrected = %+v", out)
	}
	c.refused("update_service", obj{"id": 1, "odometer_km": 900}, "went on at 1000.0 km")

	// Also when the chain has moved on since, and not if it was off the bike.
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "name": "B", "odometer_km": 1300, "date": "2026-03-10", "keep_previous": true}, nil)
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "part_id": 1, "part_km": 300, "odometer_km": 1310, "date": "2026-03-12"}, nil)
	c.must("update_service", obj{"id": 1, "odometer_km": 1240}, &out)
	if *out.Work[0].PartKm != 240 {
		t.Errorf("an older one = %v km, want 240", *out.Work[0].PartKm)
	}
	c.must("update_service", obj{"id": 2, "odometer_km": 1320}, &out)
	if *out.Work[0].PartKm != 300 {
		t.Errorf("off the bike = %v km, want 300", *out.Work[0].PartKm)
	}
}

// Wear goes with the part when it comes off. A pressure stays with the bike.
func TestWearIsMeasuredOnThePart(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 0, "date": "2026-01-01"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Rear Brake Pads", "odometer_km": 0, "date": "2026-01-01"}, nil)
	var saved saveMeasurementsOut
	c.must("save_measurements", obj{"bike": "Road", "measurements": []obj{
		{"what": "chain wear", "value": 0.3, "unit": "%"}, {"what": "rear pad thickness", "value": 1.5, "unit": "mm"}, {"what": "front pad thickness", "value": 1.6, "unit": "mm"},
		{"what": "rear pressure", "value": 5.4, "unit": "bar"}, {"what": "wear", "value": 1}}}, &saved)
	var parts []string
	for _, m := range saved.Saved {
		parts = append(parts, m.Part)
	}
	if want := []string{"Chain #1", "Rear Brake Pads #2", "", "", ""}; !slices.Equal(parts, want) {
		t.Errorf("measured on %q, want %q", parts, want)
	}
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 5000}, nil)
	var bike showBikeOut
	c.must("show_bike", obj{"bike": "Road"}, &bike)
	if slices.ContainsFunc(bike.Measurements, func(m measuredOut) bool { return m.What == "chain wear" }) {
		t.Errorf("the new chain has no wear yet: %+v", bike.Measurements)
	}
}
