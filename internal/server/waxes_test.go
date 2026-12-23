package server

import "testing"

func TestWaxInThePot(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("add_bike", obj{"name": "Road"}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "top_up_km": 100, "part_type": "Chain"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 1000, "date": "2026-01-01"}, nil)
	wax := func(date string, km float64, more obj) bool {
		in := obj{"bike": "Road", "job": "Wax chain", "date": date, "odometer_km": km}
		for k, v := range more {
			in[k] = v
		}
		return c.call("log_service", in, nil)
	}
	due := func() dueOut {
		t.Helper()
		var out listDueOut
		c.must("list_due", obj{}, &out)
		for _, j := range out.Jobs {
			if j.Job == "Change the wax" {
				return j
			}
		}
		return dueOut{}
	}
	if !wax("2026-01-01", 1000, nil) || !wax("2026-02-01", 1300, nil) {
		t.Fatal("wax_id asked for while no wax is tracked")
	}

	var pot waxOut
	c.must("save_wax", obj{"name": "Pot 1", "product": "Acme Hot Wax", "filled_on": "2026-01-15", "max_waxings": 3, "past_job": "wax chain", "lasts_factor": 1,
		"add": []obj{{"product": "Strip Chip", "pieces": 1, "max_pieces": 6, "added_on": "2026-01-15"}}}, &pot)
	if pot.Times != 1 || *pot.Km != 300 || pot.Status != "ok" || len(pot.Usage) != 2 {
		t.Errorf("with past waxings: %+v", pot)
	}

	if wax("2026-03-01", 1650, nil) {
		t.Error("waxing accepted without saying which wax")
	}
	if wax("2026-01-10", 1100, obj{"wax_id": 1, "part_km": 100}) {
		t.Error("waxing accepted before the pot was filled")
	}
	if wax("2026-03-01", 1650, obj{"wax_id": 9}) || wax("2026-03-01", 1650, obj{"wax_id": 1, "top_up": true}) {
		t.Error("unknown wax, or a top-up from the pot, accepted")
	}
	if !wax("2026-02-20", 1500, obj{"top_up": true}) || !wax("2026-03-01", 1650, obj{"wax_id": 1}) || !wax("2026-04-01", 1900, obj{"wax_id": 1}) {
		t.Fatal("valid work refused")
	}
	if j := due(); j.Status != "due" || j.Part != "Pot 1 #1 (Acme Hot Wax)" || j.Usage[0] != "3 of 3 waxings" {
		t.Errorf("full pot = %+v", j)
	}

	if c.call("save_wax", obj{"name": "pot 1"}, nil) {
		t.Error("two waxes in one pot accepted")
	}
	pot = waxOut{} // decoding keeps what the answer leaves out
	c.must("save_wax", obj{"replaces": 1, "filled_on": "2026-04-10"}, &pot)
	if pot.ID != 2 || pot.Product != "Acme Hot Wax" || pot.MaxWaxings != 3 || pot.Times != 0 || len(pot.Additives) != 0 {
		t.Errorf("fresh wax = %+v", pot)
	}
	if j := due(); j.Status != "ok" || j.Usage[0] != "0 of 3 waxings" {
		t.Errorf("fresh pot = %+v", j)
	}
	if wax("2026-04-20", 2000, obj{"wax_id": 1}) {
		t.Error("emptied wax accepted")
	}
	if !wax("2026-04-20", 2000, obj{"wax_id": 0}) {
		t.Error("waxing elsewhere refused")
	}
	c.must("save_wax", obj{"id": 2, "lasts_factor": 1, "add": []obj{{"product": "Strip Chip", "pieces": 6, "max_pieces": 6}}}, nil)
	c.must("save_wax", obj{"id": 2, "lasts_factor": 1, "add": []obj{{"product": "strip chip", "pieces": 1}}}, &pot)
	if pot.Status != "due" || pot.Additives[1].AddedOn != "2026-05-01" {
		t.Errorf("seven chips = %+v", pot)
	}

	var all listWaxesOut
	c.must("list_waxes", obj{}, &all)
	if len(all.Waxes) != 2 || all.Waxes[1].Status != "" || all.Waxes[1].EmptiedOn != "2026-04-10" || *all.Waxes[1].AverageKm != 233.3 {
		t.Errorf("waxes = %+v", all)
	}
	var h historyOut
	c.must("get_history", obj{"limit": 2}, &h)
	if h.Services[0].Work[0].WaxID != nil || h.Services[1].Work[0].Wax != "Pot 1 #1 (Acme Hot Wax)" {
		t.Errorf("history = %+v", h)
	}
}

func TestTheWaxUsedSetsWhenTheNextWaxingIsDue(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("add_bike", obj{"name": "Road"}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 200, "part_type": "Chain"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 1000, "date": "2026-01-01"}, nil)
	c.must("save_wax", obj{"name": "Pot", "filled_on": "2026-01-01"}, nil)
	wax := func(date string, km float64, id int) {
		t.Helper()
		c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "date": date, "odometer_km": km, "wax_id": id}, nil)
	}
	check := func(when string, km float64, status, usage string) {
		t.Helper()
		var out listDueOut
		c.must("list_due", obj{"odometers": []obj{{"bike": "Road", "km": km}}}, &out)
		if j := out.Jobs[0]; j.Status != status || j.Usage[0] != usage {
			t.Errorf("%s: %s %v, want %s %q", when, j.Status, j.Usage, status, usage)
		}
	}
	chip := []obj{{"product": "Endurance Chip", "pieces": 1}}
	const longer = " km, 1.5 times the usual 200 because of the wax used"

	wax("2026-01-01", 1000, 1)
	check("plain wax", 1200, "due", "200 of 200 km")
	if c.call("save_wax", obj{"id": 1, "add": chip}, nil) {
		t.Error("additive accepted without saying how long a waxing lasts")
	}
	c.must("save_wax", obj{"id": 1, "add": chip, "lasts_factor": 1.5}, nil)
	check("waxed before the chip went in", 1200, "due", "200 of 200 km")
	wax("2026-02-01", 1200, 1)
	check("waxed with the chip", 1400, "ok", "200 of 300"+longer)
	check("waxed with the chip", 1500, "due", "300 of 300"+longer)

	c.must("save_wax", obj{"replaces": 1, "filled_on": "2026-02-10"}, nil)
	check("fresh plain wax, chain not waxed yet", 1400, "ok", "200 of 300"+longer)
	c.must("update_service", obj{"id": 2, "note": "n", "work": []obj{{"job": "Wax chain", "wax_id": 1, "part_km": 200}}}, nil)
	check("after a correction", 1400, "ok", "200 of 300"+longer)
	wax("2026-03-01", 1500, 2)
	check("waxed with fresh plain wax", 1700, "due", "200 of 200 km")
	c.must("save_wax", obj{"id": 2, "lasts_factor": 1.5}, nil)
	check("the chip had been forgotten", 1700, "ok", "200 of 300"+longer)
	if c.call("save_wax", obj{"id": 2, "lasts_factor": 15}, nil) {
		t.Error("absurd factor accepted")
	}
}
