package server

import (
	"slices"
	"strings"
	"testing"
)

func TestChainRotationWithWaxing(t *testing.T) {
	srv, _ := start(t) // today is 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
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
	if got := wax(1310); got.Status != "due" || got.Part != "Chain 1 #1" {
		t.Errorf("after 310 km: %+v", got)
	}

	// Swapping to a fresh chain stops the reminder; chain 1 waits on the shelf.
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "name": "Chain 2", "odometer_km": 1310, "date": "2026-04-01", "keep_previous": true}, &two)
	if two.Replaced == nil || two.Replaced.Where != "shelf" || *two.Replaced.TotalKm != 310 {
		t.Errorf("replaced = %+v", two.Replaced)
	}
	if got := wax(1320); got.Status != "ok" || got.Part != "Chain 2 #2" ||
		len(got.Spares) != 1 || !strings.Contains(got.Spares[0], "not ready: 310 km") {
		t.Errorf("fresh chain: %+v", got)
	}

	// Wax chain 1 off the bike, then put it back.
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "part_id": one.Fitted.ID, "date": "2026-04-10"}, nil)
	if got := wax(1320); len(got.Spares) != 1 || !strings.Contains(got.Spares[0], "Chain 1 #1 is on the shelf, ready") {
		t.Errorf("spare: %+v", got.Spares)
	}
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
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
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
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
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
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_bike", obj{"bike": "Turbo", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 1000, "date": "2026-03-01"}, nil)
	var jobs listJobsOut
	c.must("share_parts", obj{"bike": "Road", "with": "Turbo", "types": []string{"Chain", "Pedals"}, "with_odometer_km": 500, "date": "2026-03-01"}, &jobs)
	if len(jobs.Shared) != 1 || jobs.Shared[0].With != "Turbo" || len(jobs.Shared[0].Types) != 2 {
		t.Errorf("shared = %+v", jobs.Shared)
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
	wax["other_odometers"] = []obj{turbo}
	var logged logServiceOut
	c.must("log_service", wax, &logged)
	if *logged.Logged.Work[0].PartKm != 310 {
		t.Errorf("logged = %+v", logged.Logged)
	}
	if got := due(road, turbo); got.Status != "ok" {
		t.Errorf("after waxing: %+v", got)
	}
}

func TestOnTheGoWax(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain", "top_up_km": 100}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 1000, "date": "2026-04-01"}, nil)
	due := func(km float64) dueOut {
		var out listDueOut
		c.must("list_due", obj{"odometers": []obj{{"bike": "Road", "km": km}}}, &out)
		return out.Jobs[0]
	}
	if got := due(1300); got.Status != "due" {
		t.Errorf("before: %+v", got)
	}
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "top_up": true, "odometer_km": 1300}, nil)
	if got := due(1310); got.Status != "ok" || got.LastDone != "" {
		t.Errorf("after a top-up: %+v", got)
	}
	if got := due(1400); got.Status != "due" {
		t.Errorf("100 km later: %+v", got)
	}
}

func TestImportSetsAndUndo(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	list := []obj{
		{"type": "Rear Wheel", "distance_km": 5000, "current": true, "set": "Summer"},
		{"type": "Rear Tyre", "distance_km": 900, "current": true, "fitted_on": "2026-01-01", "set": "Summer"},
		{"type": "Rear Tyre", "distance_km": 4100, "removed_on": "2026-01-01", "reason": "worn", "price": 45, "seller": "Bike shop"},
		{"type": "Rear Wheel", "distance_km": 200, "keep": true, "set": "Winter"},
	}
	var got listPartsOut
	c.must("import_parts", obj{"bike": "Road", "odometer_km": 5000, "parts": list}, &got)
	if len(got.Parts) != 4 || *got.Parts[1].TotalKm != 900 || got.Parts[2].Where != "retired" || got.Parts[2].Uses[0].Reason != "worn" || *got.Parts[2].Price != 45 || got.Parts[2].Seller != "Bike shop" || got.Parts[3].Where != "shelf" {
		t.Fatalf("imported = %+v", got.Parts)
	}
	var swap fitSetOut
	c.must("fit_set", obj{"set": "Winter", "bike": "Road", "odometer_km": 5100}, &swap)
	if len(swap.Fitted) != 1 || len(swap.Removed) != 2 {
		t.Errorf("swap = %+v", swap)
	}
	var undone undoOut
	c.must("undo_last", obj{}, &undone)
	if undone.Undone != `fit set "Winter" on Road` || undone.Next != "import 4 parts to Road" {
		t.Errorf("undone = %+v", undone)
	}
	c.must("list_parts", obj{"bike": "Road", "odometers": []obj{{"bike": "Road", "km": 5100}}}, &got)
	for _, p := range got.Parts {
		if p.Set == "Summer" && p.Where != "Road" {
			t.Errorf("not back on: %+v", p)
		}
		if p.Type == "Rear Tire" {
			c.must("correct_use", obj{"part_id": p.ID, "use_id": p.Uses[0].ID, "fitted_at_km": 4000}, &p)
			if *p.Uses[0].FittedAtKm != 4000 {
				t.Errorf("corrected = %+v", p)
			}
		}
	}
	bad := append(list[:0:0], obj{"type": "Chain", "distance_km": 1, "current": true, "keep": true})
	if c.call("import_parts", obj{"bike": "Road", "odometer_km": 5100, "parts": bad}, nil) {
		t.Error("on the bike and on the shelf: accepted")
	}
}

// The list as Strava has it: one entry for each wax, with a wrong date.
func TestImportThenMergeWaxes(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}, nil)
	var got listPartsOut
	c.must("import_parts", obj{"bike": "Road", "odometer_km": 1000, "parts": []obj{
		{"type": "Chain", "name": "2-w1", "distance_km": 320, "fitted_on": "2026-01-01", "removed_on": "2026-02-06"},
		{"type": "Chain", "name": "2-w2", "distance_km": 280, "fitted_on": "2026-02-01", "removed_on": "2026-03-01", "price": 30, "seller": "Bike shop"},
		{"type": "Chain", "name": "2-w3", "distance_km": 50, "fitted_on": "2026-03-01", "current": true},
	}}, &got)
	if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "from 2026-02-01 to 2026-02-06") {
		t.Fatalf("warnings = %v", got.Warnings)
	}
	merge := obj{"into": 1, "parts": []int64{2, 3}, "job": "Wax chain"}
	if c.call("merge_parts", merge, nil) {
		t.Error("overlapping parts merged")
	}
	var fixed checkedPartOut
	c.must("correct_use", obj{"part_id": 1, "use_id": got.Parts[0].Uses[0].ID, "removed_on": "2026-02-01", "distance_km": 300}, &fixed)
	if len(fixed.Warnings) != 0 || fixed.ID != 1 {
		t.Errorf("corrected = %+v", fixed)
	}
	c.must("merge_parts", merge, nil)
	got = listPartsOut{}
	c.must("list_parts", obj{"odometers": []obj{{"bike": "Road", "km": 1000}}}, &got)
	if len(got.Parts) != 1 || len(got.Warnings) != 0 || *got.Parts[0].TotalKm != 630 || *got.Parts[0].Price != 30 || got.Parts[0].Seller != "Bike shop" {
		t.Fatalf("parts = %+v", got)
	}
	if w := got.Parts[0].Services[0]; w.Times != 3 || *w.KmSince != 50 || len(w.Lasted) != 2 || w.Lasted[0] != 300 || *w.AverageKm != 290 {
		t.Errorf("waxes = %+v", w)
	}
}

// Without this, an assistant asks the user for km that it could look up.
func TestMissingPartKmSayWhereToGetThem(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_bike", obj{"bike": "Turbo", "new": true}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Rear Derailleur", "odometer_km": 1000, "date": "2026-03-01"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Saddle", "odometer_km": 1000, "date": "2026-03-01"}, nil)
	c.must("share_parts", obj{"bike": "Road", "with": "Turbo", "types": []string{"Rear Derailleur"}, "with_odometer_km": 500, "date": "2026-03-01"}, nil)

	list := func(odometers ...obj) (out listPartsOut) {
		t.Helper()
		c.must("list_parts", obj{"odometers": odometers}, &out)
		return out
	}
	if got := list(); !strings.Contains(got.NextStep, "odometer of Road, Turbo from the user's ride source") {
		t.Errorf("no readings: %q", got.NextStep)
	}
	c.must("log_service", obj{"bike": "Road", "date": "2026-03-10", "odometer_km": 1080, "work": []obj{{"title": "Clean"}}}, nil)
	for _, p := range list().Parts {
		want := []string{"Road at 1080.0 km on 2026-03-10"}
		if p.Type == "Rear Derailleur" {
			want = append(want, "Turbo at 500.0 km on 2026-03-01")
		}
		if p.TotalKm != nil || p.LastKnownKm == nil || *p.LastKnownKm != 80 || !slices.Equal(p.LastKnownFrom, want) {
			t.Errorf("%s from the log: %v, %v, %v", p.Type, p.TotalKm, p.LastKnownKm, p.LastKnownFrom)
		}
	}
	got := list(obj{"bike": "Road", "km": 1100})
	for _, p := range got.Parts {
		if p.Type == "Rear Derailleur" && (p.LastKnownKm == nil || *p.LastKnownKm != 100 || p.LastKnownFrom[0] != "Road at 1100.0 km today") {
			t.Errorf("part given, part logged: %v, %v", p.LastKnownKm, p.LastKnownFrom)
		}
		if p.Type == "Saddle" && p.LastKnownKm != nil {
			t.Errorf("last known km beside the real ones: %v", *p.LastKnownKm)
		}
	}
	if !strings.Contains(got.NextStep, "odometer of Turbo from") {
		t.Errorf("one reading: %q", got.NextStep)
	}
	for _, p := range got.Parts {
		if shared := p.Type == "Rear Derailleur"; (len(p.Missing) == 1) != shared || (p.TotalKm == nil) != shared {
			t.Errorf("%s: %v, missing %v", p.Type, p.TotalKm, p.Missing)
		}
	}
	got = list(obj{"bike": "Road", "km": 1100}, obj{"bike": "Turbo", "km": 550})
	if got.NextStep != "" || len(got.Parts[0].Missing) != 0 {
		t.Errorf("both readings: %+v", got)
	}
}

func TestSpares(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 0, "date_unknown": true, "replace_after_km": 1000}, nil)
	var added listPartsOut
	c.must("import_parts", obj{"bike": "Road", "parts": []obj{{"type": "Chain", "spare": true, "brand": "Acme", "price": 30}}}, &added)
	if len(added.Parts) != 1 || added.Parts[0].Where != "shelf" || added.Parts[0].ForBike != "Road" {
		t.Fatalf("added = %+v", added.Parts)
	}
	var due listDueOut
	c.must("list_due", obj{"odometers": []obj{{"bike": "Road", "km": 1200}}}, &due)
	if j := jobNamed(t, due.Jobs, "Wax chain"); len(j.Spares) != 1 || !strings.Contains(j.Spares[0], "new") {
		t.Errorf("waxing = %+v", j)
	}
	if j := jobNamed(t, due.Jobs, "Replace chain"); len(j.Spares) != 1 || j.Spares[0] != "Chain #2 (Acme) is on the shelf, new" {
		t.Errorf("replacement = %+v", j)
	}
	c.refused("import_parts", obj{"bike": "Road", "parts": []obj{{"type": "Chain", "distance_km": 5, "current": true}}}, "odometer_km")
	c.refused("import_parts", obj{"bike": "Road", "parts": []obj{{"type": "Chain"}}}, "distance_km")
	c.must("import_parts", obj{"bike": "Road", "parts": []obj{{"type": "Chain", "distance_km": 5}}}, nil) // a past one needs no odometer

	c.must("fit_part", obj{"bike": "Road", "type": "Other", "name": "Bell", "odometer_km": 10}, nil)
	var h historyOut
	c.must("get_history", obj{"job": "bell"}, &h)
	if len(h.PartChanges) != 1 || h.PartChanges[0].Part != "Bell #4" {
		t.Errorf("history of the bell = %+v", h)
	}
	var list listPartsOut
	c.must("list_parts", obj{"type": "bell"}, &list)
	if len(list.Parts) != 1 {
		t.Errorf("the bell = %+v", list.Parts)
	}
}
