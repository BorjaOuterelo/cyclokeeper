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
	c.must("save_wax", obj{"name": "Pot 1", "product": "Acme Hot Wax", "filled_on": "2026-01-15", "max_waxings": 3, "past_job": "wax chain",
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
	c.must("save_wax", obj{"id": 2, "add": []obj{{"product": "Strip Chip", "pieces": 6, "max_pieces": 6}}}, nil)
	c.must("save_wax", obj{"id": 2, "add": []obj{{"product": "strip chip", "pieces": 1}}}, &pot)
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
