package store

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

func wantError(t *testing.T, name string, err error, texts ...string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: accepted", name)
		return
	}
	for _, text := range texts {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("%s: %q does not say %q", name, err, text)
		}
	}
}

func TestOdometersOfAllRecordsMustAgree(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	addBikes(t, s, "Turbo")
	logged(t, s, visit("2026-03-01", p(1200.0), wax))
	chain, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-03-05")), OdometerKm: 1250})

	_, err := s.LogVisit(ctx, visit("2026-03-09", p(1100.0), wax), nil)
	wantError(t, "service", err, "Road cannot be at 1100.0 km on 2026-03-09", "1250.0 km on 2026-03-05 (when 1 #1 went on)")
	_, err = s.UpdateVisit(ctx, 1, VisitChange{OdometerKm: p(1300.0)})
	wantError(t, "corrected service", err, "1300.0 km on 2026-03-01")
	_, _, err = s.FitPart(ctx, Fit{Part: PartRef{Type: "Saddle"}, Bike: "Road", On: p(on("2026-03-09")), OdometerKm: 12500})
	wantError(t, "a digit too many", err, "12500.0")
	_, err = s.UpdateUse(ctx, chain.ID, chain.Uses[0].ID, UseChange{FittedKm: p(1100.0)})
	wantError(t, "corrected fitting", err, "service 1")
	_, err = s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Bolts", EveryKm: p(1000.0), StartOn: p(on("2026-03-09")), StartKm: p(10.0)})
	wantError(t, "start of a job", err, "10.0 km")
	if h, _ := s.History(ctx, VisitFilter{}); len(h) != 1 || *h[0].OdometerKm != 1200 {
		t.Errorf("a refused change left something behind: %+v", h)
	}

	// Nobody watches the daily readings, so a wrong service must not stop them.
	if err := s.SaveOdometers(ctx, []OdometerChange{{Bike: "Road", On: on("2026-03-10"), Km: p(1150.0)}}); err != nil {
		t.Errorf("a reading below a service: %v", err)
	}
	// Nor may the contradiction, now stored, stop changes that have no part in it.
	if err := s.UpdateBike(ctx, "Road", BikeChange{NewName: p("Racer")}); err != nil {
		t.Errorf("rename: %v", err)
	}
	if _, err := s.RemovePart(ctx, chain.ID, on("2026-03-20"), 1400, nil, true, ""); err != nil {
		t.Errorf("a right number after a wrong one: %v", err)
	}
	if _, err := s.ImportParts(ctx, "Racer", 1400, nil, []ImportedPart{{Current: true, PastUse: PastUse{Part: PartRef{Type: "Saddle"}, DistanceKm: 900, FittedOn: p(on("2026-03-09"))}}}); err != nil {
		t.Errorf("imported lists are rarely exact: %v", err)
	}
	for range 3 {
		if _, _, err := s.UndoLast(ctx); err != nil {
			t.Errorf("undo: %v", err)
		}
	}
}

func TestUnknownNamesListTheKnownOnes(t *testing.T) {
	s := open(t, t.TempDir()+"/t.db")
	ctx := t.Context()
	_, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "x"})
	wantError(t, "no bikes", err, "there are no bikes yet")
	addBikes(t, s, "Road", "Gravel")
	_, err = s.LogVisit(ctx, visit("2026-01-01", p(1.0), wax), nil)
	wantError(t, "no jobs", err, "Road has no jobs yet")
	for _, name := range []string{"Wax", "Sealant"} {
		if _, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: name, EveryDays: p(30)}); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.LogVisit(ctx, visit("2026-01-01", p(1.0), maintenance.Work{Job: "wxa"}), nil)
	wantError(t, "job", err, `job "wxa"`, "jobs of Road: Sealant, Wax")
	_, err = s.SaveJob(ctx, JobChange{Bike: "Raod", Name: "x", EveryDays: p(1)})
	wantError(t, "bike", err, `bike "Raod"`, "known bikes: Gravel, Road")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("%v is not ErrNotFound", err)
	}
}

// An empty answer to a misspelt name looks like "never done".
func TestHistoryOfUnknownNames(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	addBikes(t, s, "Gravel")
	for name, tt := range map[string]struct {
		f    VisitFilter
		says string
	}{
		"bike":                     {VisitFilter{Bike: "Raod"}, "known bikes: Gravel, Road"},
		"job":                      {VisitFilter{Job: "wxa"}, "known jobs: Wax"},
		"job of another bike only": {VisitFilter{Bike: "Gravel", Job: "wax"}, "Gravel has no jobs yet"},
		"part":                     {VisitFilter{PartID: 9}, "part 9"},
	} {
		_, err := s.History(ctx, tt.f)
		wantError(t, name, err, tt.says)
	}
	if h, err := s.History(ctx, VisitFilter{Bike: " road", Job: "WAX"}); err != nil || len(h) != 0 {
		t.Errorf("a job that was never done: %+v, %v", h, err)
	}
}

func TestPartIsWhatItIs(t *testing.T) {
	s := withWax(t)
	a, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 1000, KeepPrevious: true})
	fit(t, s, Fit{Part: newChain("2"), Bike: "Road", On: p(on("2026-01-02")), OdometerKm: 1010, KeepPrevious: true})
	for name, ref := range map[string]PartRef{"by id": {ID: a.ID, Type: "Cassette"}, "same as": {SameAs: a.ID, Type: "Cassette"}} {
		_, _, err := s.FitPart(t.Context(), Fit{Part: ref, Bike: "Road", On: p(on("2026-02-01")), OdometerKm: 1100})
		wantError(t, name, err, "1 #1 is a chain, not a cassette")
	}
	fit(t, s, Fit{Part: PartRef{ID: a.ID, Type: "chain"}, Bike: "Road", On: p(on("2026-02-01")), OdometerKm: 1100})
}

func TestJobNames(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	addBikes(t, s, "Gravel", "Town")
	job := func(c JobChange) SavedJob {
		t.Helper()
		j, err := s.SaveJob(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	if j := job(JobChange{Bike: "Road", Name: "wax", PartType: p("Chain")}); j.Created {
		t.Error("changed, not created")
	}
	if j := job(JobChange{Bike: "Gravel", Name: "Wax", EveryKm: p(300.0), PartType: p("Chain")}); !j.Created {
		t.Error("created, not changed")
	}
	job(JobChange{Bike: "Town", Name: "Wax", EveryDays: p(30)}) // follows no part

	// Parts take their record along by the job's name, so it is one name for all.
	if j := job(JobChange{Bike: "Road", Name: "Wax", NewName: p("Hot wax")}); !slices.Equal(j.AlsoOn, []string{"Gravel"}) {
		t.Errorf("also renamed on %v", j.AlsoOn)
	}
	var names []string
	jobs, _ := s.Jobs(ctx)
	for _, j := range jobs {
		names = append(names, j.Bike+" "+j.Name)
	}
	if !slices.Equal(names, []string{"Gravel Hot wax", "Road Hot wax", "Town Wax"}) {
		t.Errorf("jobs = %q", names)
	}
	job(JobChange{Bike: "Gravel", Name: "Drip wax", EveryKm: p(300.0), PartType: p("Chain")})
	_, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Hot wax", NewName: p("Drip wax")})
	wantError(t, "taken on the other bike", err, "Gravel already has a job called")

	// A job entered by mistake can go, unless it has a history.
	if err := s.RemoveJob(ctx, "Gravel", "drip wax"); err != nil {
		t.Fatal(err)
	}
	fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 1000})
	logged(t, s, visit("2026-02-01", p(1200.0), maintenance.Work{Job: "Hot wax"}))
	wantError(t, "with history", s.RemoveJob(ctx, "Road", "Hot wax"), "logged 1 time", "pause")
	if jobs, _ := s.Jobs(ctx); len(jobs) != 3 {
		t.Errorf("jobs = %+v", jobs)
	}
}

func TestStartOfAJobThatFollowsAPart(t *testing.T) {
	s := withWax(t)
	start := JobChange{Bike: "Road", Name: "Wax", StartOn: p(on("2026-01-01")), StartKm: p(100.0)}
	if _, err := s.SaveJob(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	if j, err := s.SaveJob(t.Context(), JobChange{Bike: "Road", Name: "Wax", PartType: p("Chain")}); err != nil || j.StartOn != nil || j.StartKm != nil {
		t.Errorf("the part has its own start: %+v, %v", j, err)
	}
	if _, err := s.SaveJob(t.Context(), start); err == nil {
		t.Error("a start given for such a job: want an error")
	}
}

func TestDeletingAPartKeepsBills(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	if _, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Wax", PartType: p("Chain"), TopUpKm: p(50.0)}); err != nil {
		t.Fatal(err)
	}
	chain, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 1000})
	at := func(date string, km float64, change func(*maintenance.Visit)) {
		v := visit(date, &km, maintenance.Work{Job: "Wax", TopUp: true})
		change(&v)
		logged(t, s, v)
	}
	at("2026-01-02", 1010, func(*maintenance.Visit) {})
	at("2026-01-03", 1020, func(v *maintenance.Visit) { v.Cost = p(40.0) })
	at("2026-01-04", 1030, func(v *maintenance.Visit) { v.Note = "freehub noisy" })
	at("2026-01-05", 1040, func(v *maintenance.Visit) { v.Advice = "new cassette soon" })
	if _, err := s.DeletePart(ctx, chain.ID); err != nil {
		t.Fatal(err)
	}
	h, _ := s.History(ctx, VisitFilter{})
	if len(h) != 3 || h[0].Advice == "" || h[1].Note == "" || h[2].Cost == nil {
		t.Fatalf("history = %+v", h)
	}
	if w := h[2].Work; len(w) != 1 || w[0].Title != "Wax (top-up) on 1 #1" || w[0].Job != "" || w[0].PartID != nil || w[0].TopUp {
		t.Errorf("work = %+v", w)
	}
}

func TestClearingFields(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	if err := s.UpdateBike(ctx, "Road", BikeChange{BoughtOn: p(on("2024-01-01")), Price: p(900.0)}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateBike(ctx, "Road", BikeChange{Clear: []string{"price", "bought_on"}}); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.Bikes(ctx); b[0] != (Bike{Name: "Road"}) {
		t.Errorf("bike = %+v", b[0])
	}
	wantError(t, "not a field", s.UpdateBike(ctx, "Road", BikeChange{Clear: []string{"name"}}), `"name"`, "bought_on, price")

	saddle, _ := fit(t, s, Fit{Part: PartRef{Type: "Saddle", PartChange: PartChange{Price: p(50.0)}}, Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 1000})
	if got, err := s.UpdatePart(ctx, saddle.ID, PartChange{Clear: []string{"price"}}); err != nil || got.Price != nil {
		t.Errorf("part = %+v, %v", got, err)
	}
	if got, err := s.UpdateUse(ctx, saddle.ID, saddle.Uses[0].ID, UseChange{Clear: []string{"fitted_on"}}); err != nil || got.Uses[0].FittedOn != nil {
		t.Errorf("use = %+v, %v", got, err)
	}
	_, err := s.UpdateUse(ctx, saddle.ID, saddle.Uses[0].ID, UseChange{Clear: []string{"removed_on"}})
	wantError(t, "still fitted", err, "remove_part")

	if _, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Wax", StartOn: p(on("2026-01-01")), StartKm: p(1000.0)}); err != nil {
		t.Fatal(err)
	}
	if j, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Wax", Clear: []string{"start_date", "start_km"}}); err != nil || j.StartOn != nil || j.StartKm != nil {
		t.Errorf("job = %+v, %v", j, err)
	}

	v := logged(t, s, maintenance.Visit{Bike: "Road", DoneOn: on("2026-02-01"), OdometerKm: p(1100.0), LabourCost: p(20.0), PartsCost: p(5.0),
		Work: []maintenance.Work{{Title: "True wheel"}}})
	if v, err = s.UpdateVisit(ctx, v.ID, VisitChange{Clear: []string{"labour_cost"}}); err != nil || v.LabourCost != nil || *v.Cost != 5 {
		t.Errorf("the total is added up again: %+v, %v", v, err)
	}
	if v, err = s.UpdateVisit(ctx, v.ID, VisitChange{Clear: []string{"parts_cost", "odometer_km"}}); err != nil || v.Cost != nil || v.OdometerKm != nil {
		t.Errorf("visit = %+v, %v", v, err)
	}
	byKm := logged(t, s, visit("2026-02-02", p(1150.0), wax))
	_, err = s.UpdateVisit(ctx, byKm.ID, VisitChange{Clear: []string{"odometer_km"}})
	wantError(t, "a job by km needs it", err, `"Wax" counts km`)
	onPart := logged(t, s, visit("2026-02-03", p(1200.0), maintenance.Work{Title: "Clean", PartID: &saddle.ID}))
	_, err = s.UpdateVisit(ctx, onPart.ID, VisitChange{Clear: []string{"odometer_km"}})
	wantError(t, "the part's km rest on it", err, "Saddle #1")
}
