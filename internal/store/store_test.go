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
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func withWax(t *testing.T) *Store {
	t.Helper()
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

func TestLastServiceIsLatestByDateNotByEntry(t *testing.T) {
	s := withWax(t)
	for _, v := range []maintenance.Service{
		{Bike: "Road", Job: "wax", DoneOn: on("2026-05-10"), OdometerKm: p(2000.0)},
		{Bike: "Road", Job: "wax", DoneOn: on("2026-05-01"), OdometerKm: p(1700.0)}, // entered late
	} {
		if _, _, err := s.LogService(t.Context(), v); err != nil {
			t.Fatal(err)
		}
	}
	last, err := s.LastServices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(last) != 1 {
		t.Fatalf("got %d, want 1", len(last))
	}
	for _, v := range last {
		if *v.OdometerKm != 2000 {
			t.Errorf("last odometer = %v, want 2000", *v.OdometerKm)
		}
	}
}

func TestLogServiceNeedsOdometerForKmJobs(t *testing.T) {
	s := withWax(t)
	if _, _, err := s.LogService(t.Context(), maintenance.Service{Bike: "Road", Job: "Wax", DoneOn: on("2026-05-10")}); err == nil {
		t.Error("want an error")
	}
	if h, _ := s.History(t.Context(), "", "", 10); len(h) != 0 {
		t.Error("nothing should be stored")
	}
}

func TestDeleteService(t *testing.T) {
	s := withWax(t)
	v, _, err := s.LogService(t.Context(), maintenance.Service{Bike: "Road", Job: "Wax", DoneOn: on("2026-05-10"), OdometerKm: p(1.0)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteService(t.Context(), v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteService(t.Context(), v.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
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
	if _, err := Open(t.Context(), path); err == nil {
		t.Error("want an error")
	}
}
