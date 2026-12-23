package server

import "testing"

func TestChainRotationWithWaxing(t *testing.T) {
	srv, _ := start(t) // today is 2026-05-01
	c := connect(t, srv.URL)
	c.must("add_bike", obj{"name": "Road"}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "chain"}, nil)

	wax := func(km float64) dueOut {
		t.Helper()
		var out listDueOut
		c.must("list_due", obj{"odometers": []obj{{"bike": "Road", "km": km}}}, &out)
		for _, j := range out.Jobs {
			if j.Job == "Wax chain" {
				return j
			}
		}
		t.Fatalf("no wax job in %+v", out.Jobs)
		return dueOut{}
	}
	if got := wax(1000); got.Status != "needs_reading" || len(got.Missing) != 1 {
		t.Errorf("no chain yet: %+v", got)
	}

	var one, two fitPartOut
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "name": "Chain 1", "odometer_km": 1000, "date": "2026-03-01"}, &one)
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "odometer_km": 1000, "date": "2026-03-01"}, nil)
	if got := wax(1310); got.Status != "due" || got.Part != "Chain 1" {
		t.Errorf("after 310 km: %+v", got)
	}

	// Swapping to a fresh chain stops the reminder; chain 1 waits on the shelf.
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "name": "Chain 2", "odometer_km": 1310, "date": "2026-04-01", "keep_previous": true}, &two)
	if two.Replaced == nil || two.Replaced.Where != "shelf" || *two.Replaced.TotalKm != 310 {
		t.Errorf("replaced = %+v", two.Replaced)
	}
	if got := wax(1320); got.Status != "ok" || got.Part != "Chain 2" {
		t.Errorf("fresh chain: %+v", got)
	}

	// Wax chain 1 off the bike, then put it back.
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "part_id": one.Fitted.ID, "date": "2026-04-10"}, nil)
	c.must("fit_part", obj{"bike": "Road", "part_id": one.Fitted.ID, "odometer_km": 1600, "date": "2026-04-20"}, nil)
	if got := wax(1650); got.Status != "ok" || got.LastDone != "2026-04-10" {
		t.Errorf("chain 1 back on: %+v", got)
	}

	var list listPartsOut
	c.must("list_parts", obj{"bike": "Road", "odometers": []obj{{"bike": "Road", "km": 1650}}, "include_retired": true}, &list)
	if len(list.Parts) != 2 {
		t.Fatalf("parts = %+v", list.Parts)
	}
	p := list.Parts[0]
	if *p.TotalKm != 360 || p.Services[0].Times != 2 || *p.Services[0].KmSince != 50 || list.Parts[1].Where != "retired" {
		t.Errorf("parts = %+v", list.Parts)
	}
}

func TestReplacementReminder(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("add_bike", obj{"name": "Road"}, nil)
	var pads fitPartOut
	c.must("fit_part", obj{"bike": "Road", "type": "Front Brake Pads", "odometer_km": 0, "date_unknown": true, "replace_after_km": 2000}, &pads)
	status := func(args obj) dueOut {
		var out listDueOut
		c.must("list_due", args, &out)
		return out.Jobs[0]
	}
	if got := status(obj{"odometers": []obj{{"bike": "Road", "km": 2000}}}); got.Status != "due" || got.Job != "Replace front brake pads" {
		t.Errorf("got %+v", got)
	}
	if got := status(obj{}); got.Status != "needs_reading" {
		t.Errorf("without odometer: %+v", got)
	}
}

func TestPartHistoryAndMistakes(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("add_bike", obj{"name": "Road"}, nil)
	var p partOut
	c.must("add_past_part", obj{"bike": "Road", "type": "Rear tyre", "brand": "Acme", "distance_km": 1234.5, "fitted_on": "2025-05-01", "removed_on": "2026-04-15"}, &p)
	if p.Where != "retired" || *p.TotalKm != 1234.5 || p.Type != "Rear Tire" {
		t.Errorf("past part = %+v", p)
	}
	for name, call := range map[string]struct {
		tool string
		args obj
	}{
		"unknown type":        {"fit_part", obj{"bike": "Road", "type": "Wings", "odometer_km": 1}},
		"future date":         {"fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 1, "date": "2027-01-01"}},
		"date and unknown":    {"fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 1, "date": "2026-01-01", "date_unknown": true}},
		"remove retired part": {"remove_part", obj{"part_id": p.ID, "odometer_km": 1}},
		"unknown bike":        {"list_parts", obj{"bike": "Raod"}},
		"hours on a part":     {"save_job", obj{"bike": "Road", "job": "x", "every_hours": 5, "part_type": "Fork"}},
	} {
		if c.call(call.tool, call.args, nil) {
			t.Errorf("%s: accepted", name)
		}
	}
	c.must("update_part", obj{"part_id": p.ID, "model": "Grippy"}, &p)
	if p.Model != "Grippy" || p.Brand != "Acme" {
		t.Errorf("updated = %+v", p)
	}
	c.must("delete_part", obj{"part_id": p.ID}, nil)
	var list listPartsOut
	c.must("list_parts", obj{"include_retired": true}, &list)
	if len(list.Parts) != 0 {
		t.Errorf("parts = %+v", list.Parts)
	}
}

func TestChainOnTrainer(t *testing.T) {
	srv, _ := start(t) // today is 2026-05-01
	c := connect(t, srv.URL)
	c.must("add_bike", obj{"name": "Road"}, nil)
	c.must("add_bike", obj{"name": "Turbo"}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 1000, "date": "2026-03-01"}, nil)
	var jobs listJobsOut
	c.must("set_trainer", obj{"trainer": "Turbo", "bike": "Road", "trainer_odometer_km": 500, "date": "2026-03-01"}, &jobs)
	if len(jobs.Trainers) != 1 || jobs.Trainers[0] != (trainerOut{"Turbo", "Road"}) {
		t.Errorf("trainers = %+v", jobs.Trainers)
	}
	due := func(odometers ...obj) dueOut {
		t.Helper()
		var out listDueOut
		c.must("list_due", obj{"odometers": odometers}, &out)
		return out.Jobs[0]
	}
	road, turbo := obj{"bike": "Road", "km": 1100}, obj{"bike": "turbo", "km": 710}
	if got := due(road); got.Status != "needs_reading" || len(got.Missing) != 1 {
		t.Errorf("without the trainer: %+v", got)
	}
	if got := due(road, turbo); got.Status != "due" {
		t.Errorf("100 km outdoors and 210 indoors: %+v", got)
	}
	wax := obj{"bike": "Road", "job": "Wax chain", "odometer_km": 1100}
	if c.call("log_service", wax, nil) {
		t.Error("the trainer's odometer is required")
	}
	wax["trainer_odometer_km"] = 710
	var logged logServiceOut
	c.must("log_service", wax, &logged)
	if *logged.Logged.PartKm != 310 {
		t.Errorf("logged = %+v", logged.Logged)
	}
	if got := due(road, turbo); got.Status != "ok" {
		t.Errorf("after waxing: %+v", got)
	}
}
