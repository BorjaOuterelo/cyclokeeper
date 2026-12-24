package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

func p[T any](v T) *T { return &v }

func on(s string) time.Time {
	t, err := time.Parse(maintenance.DateLayout, s)
	if err != nil {
		panic(err)
	}
	return t
}

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(context.Background(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func withWax(t *testing.T) *Store {
	t.Helper()
	t.Parallel() // each test has a database of its own
	s := open(t, filepath.Join(t.TempDir(), "t.db"))
	if err := s.AddBike(t.Context(), "Road"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveJob(t.Context(), JobChange{Bike: "road", Name: "Wax", EveryKm: p(300.0), Notes: p("hot wax")}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSaveJobEditKeepsOtherFields(t *testing.T) {
	s := withWax(t)
	j, err := s.SaveJob(t.Context(), JobChange{Bike: "ROAD", Name: "wax", EveryKm: p(250.0)})
	if err != nil {
		t.Fatal(err)
	}
	if j.EveryKm != 250 || j.Notes != "hot wax" || j.Bike != "Road" || j.Name != "Wax" {
		t.Errorf("job = %+v", j)
	}
	if jobs, _ := s.Jobs(t.Context()); len(jobs) != 1 {
		t.Errorf("got %d jobs, want 1", len(jobs))
	}
}

func TestSaveJobRejects(t *testing.T) {
	s := withWax(t)
	if _, err := s.SaveJob(t.Context(), JobChange{Bike: "Raod", Name: "x", EveryKm: p(1.0)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown bike: %v", err)
	}
	if _, err := s.SaveJob(t.Context(), JobChange{Bike: "Road", Name: "Wax", EveryKm: p(0.0)}); err == nil {
		t.Error("removing the only interval should fail")
	}
}

// visit is one job done on Road.
func visit(date string, odo *float64, w maintenance.Work) maintenance.Visit {
	return maintenance.Visit{Bike: "road", DoneOn: on(date), OdometerKm: odo, Work: []maintenance.Work{w}}
}

func logged(t *testing.T, s *Store, v maintenance.Visit) maintenance.Visit {
	t.Helper()
	out, err := s.LogVisit(t.Context(), v, nil)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

var wax = maintenance.Work{Job: "wax"}

func TestJobRecordIsLatestByDateNotByEntry(t *testing.T) {
	s := withWax(t)
	quick := maintenance.Work{Job: "wax", TopUp: true}
	if _, err := s.LogVisit(t.Context(), visit("2026-05-11", p(2100.0), quick), nil); err == nil {
		t.Error("the job has no top_up_km yet: want an error")
	}
	if _, err := s.SaveJob(t.Context(), JobChange{Bike: "Road", Name: "Wax", TopUpKm: p(100.0)}); err != nil {
		t.Fatal(err)
	}
	logged(t, s, visit("2026-05-10", p(2000.0), wax))
	logged(t, s, visit("2026-05-01", p(1700.0), wax)) // entered late
	logged(t, s, visit("2026-05-11", p(2100.0), quick))
	records, err := s.JobRecords(t.Context())
	if err != nil || len(records) != 1 {
		t.Fatalf("records = %v, %v", records, err)
	}
	for _, r := range records {
		if *r.Last.OdometerKm != 2000 || *r.TopUp.OdometerKm != 2100 {
			t.Errorf("last = %v, top-up = %v", *r.Last.OdometerKm, *r.TopUp.OdometerKm)
		}
	}
}

func TestVisitRefusals(t *testing.T) {
	s := withWax(t)
	for name, v := range map[string]maintenance.Visit{
		"km job without odometer": visit("2026-05-10", nil, wax),
		"unknown job":             visit("2026-05-10", p(1.0), maintenance.Work{Job: "wxa"}),
		"unknown part":            visit("2026-05-10", p(1.0), maintenance.Work{Title: "true wheel", PartID: p(int64(9))}),
		"part km without part":    visit("2026-05-10", p(1.0), maintenance.Work{Title: "true wheel", PartKm: p(9.0)}),
		"good work, then bad": {Bike: "Road", DoneOn: on("2026-05-10"), OdometerKm: p(1.0),
			Work: []maintenance.Work{wax, {Job: "nope"}}},
	} {
		if _, err := s.LogVisit(t.Context(), v, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if h, _ := s.History(t.Context(), VisitFilter{}); len(h) != 0 {
		t.Error("nothing should be stored")
	}
}

func TestWorkshopVisit(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	v := logged(t, s, maintenance.Visit{
		Bike: "Road", DoneOn: on("2026-05-10"), OdometerKm: p(500.0), DoneBy: "Corner Shop",
		LabourCost: p(20.0), PartsCost: p(5.0), Advice: "new cassette soon",
		Work: []maintenance.Work{
			{Job: "wax", Products: "Acme wax", Measurements: []maintenance.Measurement{{What: "chain wear", Value: 0.3, Unit: "%"}}},
			{Title: "True rear wheel"},
		},
	})
	if *v.Cost != 25 || len(v.Work) != 2 || v.Work[0].Measurements[0].Value != 0.3 || v.Work[1].Title != "True rear wheel" {
		t.Errorf("visit = %+v", v)
	}
	if h, _ := s.History(ctx, VisitFilter{OpenAdvice: true}); len(h) != 1 {
		t.Errorf("open advice = %+v", h)
	}
	v, err := s.UpdateVisit(ctx, v.ID, VisitChange{PartsCost: p(15.0), OdometerKm: p(510.0), AdviceDone: p(true)})
	if err != nil || *v.Cost != 35 || *v.OdometerKm != 510 || v.DoneBy != "Corner Shop" || len(v.Work) != 2 {
		t.Errorf("updated = %+v, %v", v, err)
	}
	if h, _ := s.History(ctx, VisitFilter{OpenAdvice: true}); len(h) != 0 {
		t.Error("the advice was followed")
	}
	if v, err = s.UpdateVisit(ctx, v.ID, VisitChange{Work: []maintenance.Work{wax}}); err != nil || len(v.Work) != 1 {
		t.Errorf("work replaced = %+v, %v", v, err)
	}
	if _, err := s.DeleteVisit(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteVisit(ctx, v.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

func TestRenameAndRetire(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	if err := s.AddBike(ctx, "Gravel"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateBike(ctx, "Road", BikeChange{NewName: p("gravel")}); err == nil {
		t.Error("name in use: want an error")
	}
	if err := s.UpdateBike(ctx, "road", BikeChange{NewName: p("Aero"), Retired: p(true)}); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.Bikes(ctx); len(b) != 2 || b[0] != (Bike{Name: "Aero", Retired: true}) {
		t.Errorf("bikes = %+v", b)
	}
	if _, err := s.SaveJob(ctx, JobChange{Bike: "Gravel", Name: "Check", EveryDays: p(30)}); err != nil {
		t.Fatal(err)
	}
	if j, err := s.SaveJob(ctx, JobChange{Bike: "Aero", Name: "Wax", NewName: p("Hot wax")}); err != nil || j.Name != "Hot wax" || j.EveryKm != 300 {
		t.Errorf("job = %+v, %v", j, err)
	}
	if jobs, _ := s.Jobs(ctx); len(jobs) != 2 {
		t.Errorf("a rename must not add a job: %+v", jobs)
	}
}

func TestDataSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	s := open(t, path)
	if err := s.AddBike(t.Context(), "Road"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if b, err := open(t, path).Bikes(t.Context()); err != nil || len(b) != 1 {
		t.Errorf("bikes = %v, %v", b, err)
	}
}

func TestRefusesNewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	s := open(t, path)
	if _, err := s.db.ExecContext(t.Context(), "PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if _, err := Open(t.Context(), path, ""); err == nil {
		t.Error("want an error")
	}
}
