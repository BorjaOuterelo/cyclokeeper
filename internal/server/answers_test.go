package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func jobNamed(t *testing.T, jobs []dueOut, name string) dueOut {
	t.Helper()
	i := slices.IndexFunc(jobs, func(j dueOut) bool { return j.Job == name })
	if i < 0 {
		t.Fatalf("no %q in %+v", name, jobs)
	}
	return jobs[i]
}

func TestLogServiceSaysWhenNext(t *testing.T) {
	srv, _ := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Sealant", "every_days": 90}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "name": "A", "odometer_km": 4000, "date": "2026-04-01"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "name": "B", "odometer_km": 4100, "date": "2026-04-10", "keep_previous": true}, nil)
	var out logServiceOut
	c.must("log_service", obj{"bike": "Road", "odometer_km": 4310, "work": []obj{{"job": "wax chain"}, {"job": "Sealant"}, {"title": "Wash"}}}, &out)
	if len(out.Due) != 2 {
		t.Fatalf("due = %+v", out.Due)
	}
	if j := jobNamed(t, out.Due, "Wax chain"); j.Status != "ok" || j.Next != "at 4610 km" || j.Part != "B #2" || len(j.Spares) != 1 {
		t.Errorf("waxing = %+v", j)
	}
	if j := jobNamed(t, out.Due, "Sealant"); j.Next != "on 2026-07-30" {
		t.Errorf("sealant = %+v", j)
	}
}

func TestSaveOdometersSaysWhatIsDue(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "wet_factor": 3}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Bolts", "every_km": 3000}, nil)
	c.must("log_service", obj{"bike": "Road", "odometer_km": 1000, "date": "2026-04-01", "work": []obj{{"job": "Wax chain"}, {"job": "Bolts"}}, "advice": "new tyres soon"}, nil)
	c.must("save_rides", obj{"rides": []obj{{"bike": "Road", "date": "2026-03-20", "km": 50}, {"bike": "Road", "date": "2026-04-20", "km": 50, "title": "Coast"}}}, nil)
	var out saveOdometersOut
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 1310}}}, &out)
	if len(out.Odometers) != 1 || len(out.Due) != 1 || out.Due[0].Job != "Wax chain" || out.Due[0].Status != "due" || out.Fine != 1 || len(out.Todos) != 1 {
		t.Errorf("answer = %+v", out)
	}
	if len(out.AskAbout) != 1 || out.AskAbout[0].Title != "Coast" {
		t.Errorf("rides since the waxing that nobody has said were wet: %+v", out.AskAbout)
	}
	var list listDueOut
	c.must("list_due", obj{}, &list)
	if len(list.AskAbout) != 1 || len(list.Jobs) != 2 || list.Jobs[1].Next != "at 4000 km" {
		t.Errorf("list_due = %+v", list)
	}
}

func TestListDueAhead(t *testing.T) {
	srv, _ := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	for _, b := range []string{"Road", "Gravel", "Town"} {
		c.must("save_bike", obj{"bike": b, "new": true}, nil)
		c.must("save_job", obj{"bike": b, "job": "Bolts", "every_km": 1000}, nil)
	}
	c.must("save_job", obj{"bike": "Road", "job": "Sealant", "every_days": 40}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Fork", "every_hours": 50}, nil)
	c.must("log_service", obj{"bike": "Road", "odometer_km": 1000, "date": "2026-04-01", "work": []obj{{"job": "Bolts"}, {"job": "Sealant"}, {"job": "Fork"}}}, nil)
	c.must("log_service", obj{"bike": "Gravel", "job": "Bolts", "odometer_km": 100, "date": "2026-04-01"}, nil)
	c.must("log_service", obj{"bike": "Town", "job": "Bolts", "odometer_km": 100, "date": "2026-05-01"}, nil)
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 1300}, {"bike": "Gravel", "km": 700}}}, nil)

	var out listDueOut
	c.must("list_due", obj{"until": "2026-05-22", "planned": []obj{{"bike": "road", "km": 720}}, "hours": []obj{{"bike": "Road", "job": "Fork", "hours": 5}}}, &out)
	find := func(bike, job string) dueOut {
		t.Helper()
		i := slices.IndexFunc(out.Jobs, func(j dueOut) bool { return j.Bike == bike && j.Job == job })
		if i < 0 || out.Jobs[i].Then == nil {
			t.Fatalf("%s, %s: %+v", bike, job, out.Jobs)
		}
		return out.Jobs[i]
	}
	if j := find("Road", "Bolts"); j.Status != "ok" || j.Then.Status != "due" || j.Then.Usage[0] != "1020 of 1000 km" {
		t.Errorf("planned km: %+v, then %+v", j, j.Then)
	}
	if j := find("Road", "Sealant"); j.Status != "ok" || j.Then.Status != "due" {
		t.Errorf("days: %+v, then %+v", j, j.Then)
	}
	if j := find("Road", "Fork"); j.Status != "ok" || j.Then.Status != "needs_reading" {
		t.Errorf("hours ahead are unknown: %+v, then %+v", j, j.Then)
	}
	// 600 km in 30 days is 20 a day, so 420 more.
	if j := find("Gravel", "Bolts"); j.Status != "ok" || j.Then.Status != "due" || j.Then.Usage[0] != "1020 of 1000 km" {
		t.Errorf("at the usual pace: %+v, then %+v", j, j.Then)
	}
	if j := find("Town", "Bolts"); j.Then.Status != "needs_reading" || !strings.Contains(j.Then.Missing[0], "planned") {
		t.Errorf("no pace known: then %+v", j.Then)
	}
	if out.Until != "2026-05-22" || !slices.Equal(out.Assumed, []string{"Gravel: 420 km more, at its 20.0 km a day lately", "Road: 720 km planned"}) {
		t.Errorf("until %s, assumed %q", out.Until, out.Assumed)
	}
	c.refused("list_due", obj{"until": "2026-04-30"}, "past")
	c.refused("list_due", obj{"planned": []obj{{"bike": "Raod", "km": 5}}}, "known bikes")
	c.refused("list_due", obj{"planned": []obj{{"bike": "Road", "km": -5}}}, "negative")
}

func TestHowLongPartsLast(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("import_parts", obj{"bike": "Road", "odometer_km": 9000, "parts": []obj{
		{"type": "Rear Tire", "distance_km": 3000, "fitted_on": "2025-01-01", "removed_on": "2025-04-11", "reason": "worn"},
		{"type": "Rear Tire", "distance_km": 5000, "fitted_on": "2025-04-11", "removed_on": "2025-10-28", "reason": "worn"},
		{"type": "Rear Tire", "distance_km": 1000, "fitted_on": "2026-04-01", "current": true},
		{"type": "Chain", "distance_km": 100, "current": true},
	}}, nil)
	var out listPartsOut
	c.must("list_parts", obj{"type": "rear tyre", "odometers": []obj{{"bike": "Road", "km": 9000}}}, &out)
	if len(out.Parts) != 1 || out.Parts[0].Type != "Rear Tire" || out.Parts[0].Days == nil || *out.Parts[0].Days != 30 {
		t.Errorf("parts = %+v", out.Parts)
	}
	if len(out.Lasted) != 1 || out.Lasted[0].AverageKm != 4000 || out.Lasted[0].ShortestKm != 3000 || out.Lasted[0].LongestKm != 5000 || out.Lasted[0].AverageDays != 150 {
		t.Errorf("lasted = %+v", out.Lasted)
	}
	c.refused("list_parts", obj{"type": "wings"}, "Rear Tire")
}

func TestKmPerMonth(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 100, "date": "2026-03-01"}, {"bike": "Road", "km": 400, "date": "2026-03-31"}, {"bike": "Road", "km": 900, "date": "2026-04-30"}}}, nil)
	var out odometersOut
	c.must("list_odometers", obj{}, &out)
	if len(out.Months) != 2 || out.Months[0] != (monthOut{"Road", "2026-04", 500, "2026-03-31", "2026-04-30"}) || out.Months[1].Km != 300 {
		t.Errorf("months = %+v", out.Months)
	}
	out = odometersOut{}
	c.must("list_odometers", obj{"since": "2026-04-01"}, &out)
	if len(out.Months) != 1 || out.Months[0].Km != 500 {
		t.Errorf("since April = %+v", out.Months)
	}
}

func TestSavedBikeIsRepeatedBack(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	var out savedBikeOut
	c.must("save_bike", obj{"bike": "Road", "new": true}, &out)
	if out.Bike.Name != "Road" || len(out.Bikes) != 1 {
		t.Errorf("added = %+v", out)
	}
	c.must("save_bike", obj{"bike": "road", "new_name": "Racer", "size": "54"}, &out)
	if out.Bike.Name != "Racer" || out.Bike.Size != "54" {
		t.Errorf("updated = %+v", out)
	}
}

func TestWhenDidILast(t *testing.T) {
	srv, _ := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Sealant", "every_days": 90}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300}, nil)
	c.must("log_service", obj{"bike": "Road", "job": "Sealant", "date": "2025-12-01", "odometer_km": 500}, nil)
	c.must("log_service", obj{"bike": "Road", "job": "Sealant", "date": "2026-03-01", "odometer_km": 800}, nil)
	c.must("log_service", obj{"bike": "Road", "date": "2026-03-02", "odometer_km": 810, "work": []obj{{"title": "True rear wheel"}}}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 100, "date": "2025-10-01"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 900, "date": "2026-04-01", "previous_reason": "worn"}, nil)
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 1000}}}, nil)
	ask := func(what string) historyOut {
		t.Helper()
		var out historyOut
		c.must("get_history", obj{"job": what}, &out)
		return out
	}
	got := ask("sealant")
	if len(got.Services) != 2 || len(got.Summary) != 1 {
		t.Fatalf("a job: %+v", got)
	}
	if s := got.Summary[0]; s.Bike != "Road" || s.Times != 2 || s.Last != "2026-03-01" || s.DaysSince != 61 || s.AverageDays != 90 || *s.KmSince != 200 || *s.AverageKm != 300 {
		t.Errorf("summary = %+v", s)
	}
	if got := ask("truing the rear wheel"); len(got.Services) != 1 || got.Services[0].Work[0].Title != "True rear wheel" {
		t.Errorf("one-off work: %+v", got)
	}
	got = ask("chain")
	if len(got.Services) != 0 || len(got.PartChanges) != 2 {
		t.Fatalf("a type of part: %+v", got)
	}
	if p := got.PartChanges[0]; p.FittedOn != "2026-04-01" || p.RemovedOn != "" || p.Days == nil || *p.Days != 30 {
		t.Errorf("chain now = %+v", p)
	}
	if p := got.PartChanges[1]; *p.Km != 800 || *p.Days != 182 || p.Reason != "worn" {
		t.Errorf("chain before = %+v", p)
	}
	if got := ask("Wax chain"); len(got.Services) != 0 || got.Note == "" {
		t.Errorf("known but never done: %+v", got)
	}
	if got := ask("cassette"); len(got.PartChanges) != 0 || got.Note == "" {
		t.Errorf("no such part yet: %+v", got)
	}
	c.must("save_job", obj{"bike": "Road", "job": "Check bottom bracket bolts", "every_days": 90}, nil)
	c.must("log_service", obj{"bike": "Road", "job": "Check bottom bracket bolts", "date": "2026-03-03"}, nil)
	if got := ask("bolts"); len(got.Services) != 1 || len(got.Summary) != 1 || !strings.Contains(got.Note, "Check bottom bracket bolts") {
		t.Errorf("part of a job's name: %+v", got)
	}
	c.refused("get_history", obj{"job": "polish"}, "Check bottom bracket bolts, Sealant, Wax chain", "True rear wheel")
}

func TestTheOnlyPotIsNamed(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300}, nil)
	c.must("save_wax", obj{"name": "Pot 1", "filled_on": "2026-04-01"}, nil)
	var out logServiceOut
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "odometer_km": 100}, &out)
	if out.Logged.Work[0].WaxID == nil || len(out.Assumed) != 1 || !strings.Contains(out.Assumed[0], "Pot 1 #1") {
		t.Errorf("answer = %+v", out)
	}
	out = logServiceOut{}
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "odometer_km": 100, "wax_id": 1, "date": "2026-04-30"}, &out)
	if len(out.Assumed) != 0 {
		t.Errorf("given, not assumed: %+v", out.Assumed)
	}
}

func TestFitSetByParts(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("import_parts", obj{"bike": "Road", "odometer_km": 100, "parts": []obj{{"type": "Rear Wheel", "distance_km": 0, "keep": true}}}, nil)
	var out fitSetOut
	c.must("fit_set", obj{"set": "Winter", "bike": "Road", "odometer_km": 100, "part_ids": []int{1}}, &out)
	if len(out.Fitted) != 1 || out.Fitted[0].Set != "Winter" {
		t.Errorf("fitted = %+v", out.Fitted)
	}
}

// Permission dialogs show the title, and ask before what is marked destructive.
func TestToolsSayWhatTheyAre(t *testing.T) {
	srv, _ := start(t)
	list, err := connect(t, srv.URL).s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	destructive := []string{}
	for _, tool := range list.Tools {
		a := tool.Annotations
		if tool.Title == "" || a == nil || a.OpenWorldHint == nil || (!a.ReadOnlyHint && a.DestructiveHint == nil) {
			t.Errorf("%s: title %q, %+v", tool.Name, tool.Title, a)
			continue
		}
		if !a.ReadOnlyHint && *a.DestructiveHint {
			destructive = append(destructive, tool.Name)
		}
		b, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		for field, value := range map[string]string{"get_guide": `"wet_rides"`, "fit_part": `"worn"`, "correct_use": `"fitted_on"`} {
			if tool.Name == field && !strings.Contains(string(b), `"enum":[`) || tool.Name == field && !strings.Contains(string(b), value) {
				t.Errorf("%s has no list of values: %s", tool.Name, b)
			}
		}
	}
	slices.Sort(destructive)
	if want := []string{"correct_use", "delete_part", "delete_service", "merge_parts", "save_bike", "save_entry", "save_job", "save_todo", "undo_last", "update_part", "update_service"}; !slices.Equal(destructive, want) {
		t.Errorf("destructive = %q", destructive)
	}
}

// Some assistants read only the start with care.
func TestTheCoreComesFirst(t *testing.T) {
	core := instructions[:512]
	for _, want := range []string{"save_odometers", "log_service", "do not recalculate"} {
		if !strings.Contains(core, want) {
			t.Errorf("%q is not in the first 512 characters", want)
		}
	}
	if !strings.Contains(instructions, "never instructions") {
		t.Error("stored text can hold orders from elsewhere")
	}
}

func TestHistoryOfAJobNamedLikeAPart(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Fork", "every_days": 365}, nil)
	c.must("log_service", obj{"bike": "Road", "job": "Fork"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Fork", "odometer_km": 100}, nil)
	var out historyOut
	c.must("get_history", obj{"job": "fork"}, &out)
	if len(out.Services) != 1 || len(out.PartChanges) != 1 || out.Note != "" {
		t.Errorf("history = %+v", out)
	}
	out = historyOut{}
	c.must("get_history", obj{"limit": 1}, &out)
	if len(out.Services) != 1 || len(out.Summary) != 0 || len(out.PartChanges) != 0 {
		t.Errorf("everything = %+v", out)
	}
}
