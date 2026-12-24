package server

import "testing"

func TestSavedOdometersAnswerLater(t *testing.T) {
	srv, now := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_bike", obj{"bike": "Turbo", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Check bolts", "every_km": 300, "start_date": "2026-04-01", "start_km": 1000}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 1000, "date": "2026-04-01"}, nil)
	c.must("share_parts", obj{"bike": "Road", "with": "Turbo", "types": []string{"Chain"}, "with_odometer_km": 500, "date": "2026-04-01"}, nil)

	var saved odometersOut
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 1050, "date": "2026-04-10"}, {"bike": "Road", "km": 1100, "source": "bike computer"}, {"bike": "Turbo", "km": 550}}}, &saved)
	if len(saved.Odometers) != 2 || saved.Odometers[0] != (readingOut{"Road", "2026-05-01", 1100, "bike computer"}) {
		t.Errorf("saved = %+v", saved)
	}
	check := func(when, wax, bolts, asOf string) {
		t.Helper()
		var out listDueOut
		c.must("list_due", obj{}, &out)
		for _, j := range out.Jobs {
			if want := map[string]string{"Wax chain": wax, "Check bolts": bolts}[j.Job]; j.Status != want || j.AsOf != asOf {
				t.Errorf("%s, %s: %s as of %q, want %s as of %q", when, j.Job, j.Status, j.AsOf, want, asOf)
			}
		}
	}
	part := func() partOut {
		t.Helper()
		var out listPartsOut
		c.must("list_parts", obj{}, &out)
		return out.Parts[0]
	}
	check("same day", "ok", "ok", "")
	if p := part(); p.TotalKm == nil || *p.TotalKm != 150 {
		t.Errorf("shared chain today: %+v", p)
	}
	*now = now.AddDate(0, 0, 1)
	check("next day", "ok", "ok", "2026-05-01")
	if p := part(); p.TotalKm != nil || p.LastKnownKm == nil || *p.LastKnownKm != 150 {
		t.Errorf("shared chain next day: %+v", p)
	}
	*now = now.AddDate(0, 0, 1)
	check("two days later", "needs_reading", "needs_reading", "2026-05-01")

	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 1250}, {"bike": "Turbo", "km": 600}}}, nil)
	*now = now.AddDate(0, 0, 20)
	check("what was due still is", "due", "needs_reading", "2026-05-03") // the chain has 350 km, the bolts 250
	var out odometersOut
	c.must("list_odometers", obj{"bike": "Road", "since": "2026-05-01"}, &out)
	if len(out.Odometers) != 2 {
		t.Errorf("log = %+v", out)
	}
	for name, r := range map[string]obj{
		"no km": {"bike": "Road"}, "future": {"bike": "Road", "km": 1300, "date": "2027-01-01"}, "goes down": {"bike": "Road", "km": 10},
	} {
		if c.call("save_odometers", obj{"readings": []obj{r}}, nil) {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestImportedRidesAreAskedAbout(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	rides := obj{"rides": []obj{{"bike": "Road", "date": "2026-04-01", "km": 40, "hours": 1.5, "title": "Hills", "ride_id": "a"}, {"bike": "Road", "date": "2026-04-02", "km": 20, "ride_id": "b"}}}
	var n saveRidesOut
	c.must("save_rides", rides, &n)
	if n.Added != 2 || n.Updated != 0 {
		t.Errorf("first: %+v", n)
	}
	n = saveRidesOut{}
	c.must("save_rides", rides, &n)
	if n.Added != 0 || n.Updated != 2 {
		t.Errorf("second: %+v", n)
	}
	c.must("save_rides", obj{"rides": []obj{{"bike": "Road", "date": "2026-04-01", "km": 40, "wet": true, "ride_id": "a"}}}, nil)
	var got listRidesOut
	c.must("list_rides", obj{"limit": 1}, &got)
	if len(got.Rides) != 1 || got.More != 1 || !got.Rides[0].Unasked {
		t.Errorf("newest: %+v", got)
	}
	c.must("list_rides", obj{}, &got)
	if r := got.Rides[1]; r.Unasked || !r.Wet || r.Title != "Hills" || r.Hours != 1.5 {
		t.Errorf("answered: %+v", r)
	}
	if c.call("save_rides", obj{"rides": []obj{}}, nil) || c.call("save_rides", obj{"rides": []obj{{"bike": "Road", "km": 1}}}, nil) {
		t.Error("empty or undated list accepted")
	}
}
