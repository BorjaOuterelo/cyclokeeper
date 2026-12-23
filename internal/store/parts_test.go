package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

func fit(t *testing.T, s *Store, f Fit) (maintenance.Part, *maintenance.Part) {
	t.Helper()
	a, b, err := s.FitPart(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	return a, b
}

func newChain(name string) PartRef {
	return PartRef{Type: "chain", PartChange: PartChange{Name: &name}}
}

func TestRotatingTwoChains(t *testing.T) {
	s := withWax(t)
	one, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "road", On: p(on("2026-01-01")), OdometerKm: 1000})
	two, old := fit(t, s, Fit{Part: newChain("2"), Bike: "Road", On: p(on("2026-02-01")), OdometerKm: 1300, KeepPrevious: true})
	if old == nil || old.ID != one.ID || old.Retired || old.FinishedKm() != 300 {
		t.Fatalf("replaced = %+v", old)
	}
	again, old := fit(t, s, Fit{Part: PartRef{ID: one.ID}, Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 1500})
	if old == nil || old.ID != two.ID || !old.Retired || old.FinishedKm() != 200 {
		t.Fatalf("replaced = %+v", old)
	}
	if km, err := again.Km(maintenance.Odometers{"road": 1550}); err != nil || km != 350 {
		t.Errorf("chain 1 has %v km, %v; want 350", km, err)
	}
	if parts, _ := s.Parts(t.Context()); len(parts) != 2 {
		t.Errorf("got %d parts, want 2", len(parts))
	}
}

func TestFitPartRefusesAndChangesNothing(t *testing.T) {
	s := withWax(t)
	a, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-02-01")), OdometerKm: 1000})
	for name, f := range map[string]Fit{
		"lower odometer":  {Part: newChain("2"), Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 900},
		"earlier date":    {Part: newChain("2"), Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 1100},
		"no date":         {Part: newChain("2"), Bike: "Road", OdometerKm: 1100},
		"already fitted":  {Part: PartRef{ID: a.ID}, Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 1100},
		"unknown bike":    {Part: newChain("2"), Bike: "Raod", On: p(on("2026-03-01")), OdometerKm: 1100},
		"unknown type":    {Part: PartRef{Type: "wings"}, Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 1100},
		"unknown part id": {Part: PartRef{ID: 99}, Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 1100},
	} {
		if _, _, err := s.FitPart(t.Context(), f); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	parts, _ := s.Parts(t.Context())
	if len(parts) != 1 {
		t.Fatalf("got %d parts, want 1", len(parts))
	}
	if _, ok := parts[0].Fitted(); !ok {
		t.Error("the chain should still be fitted")
	}
}

func TestServiceOnPart(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	if _, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Wax", PartType: p("chain")}); err != nil {
		t.Fatal(err)
	}
	wax := func(date string, odo, partKm *float64, id *int64) (maintenance.Service, error) {
		v, _, err := s.LogService(ctx, maintenance.Service{Bike: "Road", Job: "Wax", DoneOn: on(date), OdometerKm: odo, PartKm: partKm, PartID: id})
		return v, err
	}
	if _, err := wax("2026-02-02", p(1010.0), nil, nil); err == nil {
		t.Error("no chain fitted: want an error")
	}
	one, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-02-01")), OdometerKm: 1000})
	if v, err := wax("2026-03-01", p(1250.0), nil, nil); err != nil || *v.PartKm != 250 || *v.PartID != one.ID {
		t.Errorf("fitted chain: %+v, %v", v, err)
	}
	if _, err := wax("2026-01-01", p(900.0), nil, nil); err == nil {
		t.Error("before it was fitted: want an error")
	}
	if v, err := wax("2026-01-01", nil, p(0.0), nil); err != nil || *v.PartKm != 0 {
		t.Errorf("with part_km: %v", err)
	}
	fit(t, s, Fit{Part: newChain("2"), Bike: "Road", On: p(on("2026-04-01")), OdometerKm: 1300, KeepPrevious: true})
	if v, err := wax("2026-04-02", nil, nil, &one.ID); err != nil || *v.PartKm != 300 {
		t.Errorf("on the shelf: %+v, %v", v, err)
	}
	if h, _ := s.PartServices(ctx); len(h) != 3 || h[0].Part != "1" {
		t.Errorf("services = %+v", h)
	}

	if _, err := s.DeletePart(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.PartServices(ctx); len(h) != 0 {
		t.Error("its services should go with the part")
	}
	if _, err := s.RemovePart(ctx, one.ID, on("2026-05-01"), 1, nil, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted part: %v", err)
	}
}

func TestPastUsesAddUp(t *testing.T) {
	s := withWax(t)
	a, err := s.AddPastUse(t.Context(), PastUse{Part: newChain("1"), Bike: "Road", FittedOn: p(on("2025-01-01")), RemovedOn: p(on("2025-02-01")), DistanceKm: 100})
	if err != nil {
		t.Fatal(err)
	}
	a, err = s.AddPastUse(t.Context(), PastUse{Part: PartRef{ID: a.ID, PartChange: PartChange{Retired: p(true)}}, Bike: "Road", DistanceKm: 50})
	if err != nil || a.FinishedKm() != 150 || !a.Retired || a.Name != "1" {
		t.Errorf("part = %+v, %v", a, err)
	}
	if _, err := s.AddPastUse(t.Context(), PastUse{Part: newChain("x"), Bike: "Road", FittedOn: p(on("2025-02-01")), RemovedOn: p(on("2025-01-01"))}); err == nil {
		t.Error("removed before fitted: want an error")
	}
}

func TestUpgradeKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(context.Background(), migrations[0]+`
		INSERT INTO bikes (name) VALUES ('Road');
		INSERT INTO jobs (bike_id, name, every_km) VALUES (1, 'Wax', 300);
		INSERT INTO services (job_id, done_on, odometer_km) VALUES (1, '2026-01-01', 100);
		PRAGMA user_version = 1;`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	s := open(t, path)
	h, err := s.History(t.Context(), "", "", 10)
	if err != nil || len(h) != 1 || *h[0].OdometerKm != 100 || h[0].PartID != nil {
		t.Errorf("history = %+v, %v", h, err)
	}
}

func TestTrainerLink(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	for _, b := range []string{"Turbo", "Gravel"} {
		if err := s.AddBike(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	one, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 1000})
	tire, _ := fit(t, s, Fit{Part: PartRef{Type: "Rear Tire"}, Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 1000})
	fit(t, s, Fit{Part: PartRef{Type: "Cassette"}, Bike: "Turbo", OdometerKm: 0})
	if err := s.SetTrainer(ctx, "turbo", "road", on("2025-12-01"), 400); err == nil {
		t.Error("before the chain was fitted: want an error")
	}
	if err := s.SetTrainer(ctx, "turbo", "road", on("2026-02-01"), 500); err != nil {
		t.Fatal(err)
	}
	for name, l := range map[string][2]string{
		"itself": {"Gravel", "Gravel"}, "second trainer": {"Gravel", "Road"}, "a trainer as bike": {"Gravel", "Turbo"},
		"a bike as trainer": {"Road", "Gravel"}, "not linked": {"Gravel", ""}, "unknown": {"Turbo", "Raod"},
	} {
		if err := s.SetTrainer(ctx, l[0], l[1], on("2026-02-02"), 500); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if links, _ := s.Trainers(ctx); len(links) != 1 || links[0] != (Trainer{"Turbo", "Road"}) {
		t.Fatalf("links = %+v", links)
	}

	next := Fit{Part: newChain("2"), Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 1100, KeepPrevious: true}
	if _, _, err := s.FitPart(ctx, next); err == nil {
		t.Error("the trainer's odometer is required")
	}
	onTurbo := next
	onTurbo.Bike = "Turbo"
	if _, _, err := s.FitPart(ctx, onTurbo); err == nil {
		t.Error("the trainer uses the bike's chain: want an error")
	}
	if _, err := s.SaveJob(ctx, JobChange{Bike: "Turbo", Name: "Wax", EveryKm: p(300.0), PartType: p("Chain")}); err == nil {
		t.Error("chain job on the trainer: want an error")
	}
	next.TrainerKm = p(750.0)
	two, old := fit(t, s, next)
	if old.ID != one.ID || old.FinishedKm() != 350 {
		t.Errorf("chain 1 did %v km, want 100 outdoors and 250 indoors", old.FinishedKm())
	}
	if err := s.SetTrainer(ctx, "Turbo", "", on("2026-04-01"), 800); err != nil {
		t.Fatal(err)
	}
	off, err := s.RemovePart(ctx, two.ID, on("2026-05-01"), 1200, nil, true)
	if err != nil || off.FinishedKm() != 150 {
		t.Errorf("chain 2 did %v km, %v; want 150", off.FinishedKm(), err)
	}
	off, err = s.RemovePart(ctx, tire.ID, on("2026-05-01"), 1200, nil, true)
	if err != nil || off.FinishedKm() != 200 {
		t.Errorf("tyre did %v km, %v; want 200", off.FinishedKm(), err)
	}
}

func TestTrainerWithItsOwnChainIsRefused(t *testing.T) {
	s := withWax(t)
	if err := s.AddBike(t.Context(), "Turbo"); err != nil {
		t.Fatal(err)
	}
	fit(t, s, Fit{Part: newChain("t"), Bike: "Turbo", OdometerKm: 0})
	if err := s.SetTrainer(t.Context(), "Turbo", "Road", on("2026-02-01"), 10); err == nil {
		t.Error("want an error")
	}
	if links, _ := s.Trainers(t.Context()); len(links) != 0 {
		t.Errorf("links = %+v", links)
	}
}

func TestUpgradeKeepsParts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(context.Background(), migrations[0]+migrations[1]+`
		INSERT INTO bikes (name) VALUES ('Road'), ('Turbo');
		INSERT INTO parts (type) VALUES ('Chain');
		INSERT INTO part_uses (part_id, bike_id, fitted_on, fitted_km) VALUES (1, 1, '2026-01-01', 100);
		PRAGMA user_version = 2;`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	s := open(t, path)
	if err := s.SetTrainer(t.Context(), "Turbo", "Road", on("2026-01-02"), 50); err != nil {
		t.Fatal(err)
	}
	parts, err := s.Parts(t.Context())
	if err != nil || len(parts) != 1 {
		t.Fatalf("parts = %+v, %v", parts, err)
	}
	if km, err := parts[0].Km(maintenance.Odometers{"road": 110, "turbo": 70}); err != nil || km != 30 {
		t.Errorf("km = %v, %v; want 30", km, err)
	}
}
