package store

import (
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

func TestSwapTyresFrontToRear(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	jan, mar := on("2026-01-01"), on("2026-03-01")
	a, _ := fit(t, s, Fit{Part: PartRef{Type: "Front Tire"}, Bike: "Road", On: &jan, OdometerKm: 0})
	b, _ := fit(t, s, Fit{Part: PartRef{Type: "Rear Tire"}, Bike: "Road", On: &jan, OdometerKm: 0})
	if _, _, err := s.FitPart(ctx, Fit{Part: PartRef{ID: a.ID, Type: "Rear Tire"}, Bike: "Road", OdometerKm: 2000}); err == nil {
		t.Error("a move without a date was accepted")
	}

	a, old := fit(t, s, Fit{Part: PartRef{ID: a.ID, Type: "Rear Tire"}, Bike: "Road", On: &mar, OdometerKm: 2000, KeepPrevious: true})
	if old == nil || old.ID != b.ID || old.Retired || a.Type != "Rear Tire" || len(a.Uses) != 2 || a.FinishedKm() != 2000 ||
		a.Uses[0].Type != "Front Tire" || a.Uses[1].Type != "Rear Tire" {
		t.Fatalf("moved %+v, off %+v", a, old)
	}
	b, old = fit(t, s, Fit{Part: PartRef{ID: b.ID, Type: "Front Tyre"}, Bike: "Road", On: &mar, OdometerKm: 2000})
	if old != nil || b.Type != "Front Tire" || b.Uses[0].Type != "Rear Tire" {
		t.Fatalf("the front was free: %+v, off %+v", b, old)
	}
	if km, _ := b.Km(maintenance.Odometers{"road": 2500}); km != 2500 {
		t.Errorf("km = %v", km)
	}

	// Taken off, it stays what it was last, and like the other end it can be a copy.
	if _, err := s.RemovePart(ctx, a.ID, on("2026-04-01"), 2600, nil, false, ""); err != nil {
		t.Fatal(err)
	}
	c, _ := fit(t, s, Fit{Part: PartRef{SameAs: b.ID, Type: "Rear Tire"}, Bike: "Road", On: p(on("2026-04-01")), OdometerKm: 2600})
	if c.Type != "Rear Tire" {
		t.Errorf("a copy for the other end: %+v", c)
	}
	for name, ref := range map[string]PartRef{"a chain": {ID: b.ID, Type: "Chain"}, "the same place": {ID: b.ID, Type: "Front Tire"}} {
		if _, _, err := s.FitPart(ctx, Fit{Part: ref, Bike: "Road", On: p(on("2026-05-01")), OdometerKm: 3000}); err == nil {
			t.Errorf("as %s: accepted", name)
		}
	}
	wheel, _ := fit(t, s, Fit{Part: PartRef{Type: "Front Wheel"}, Bike: "Road", On: &jan, OdometerKm: 0})
	_, _, err := s.FitPart(ctx, Fit{Part: PartRef{ID: wheel.ID, Type: "Rear Wheel"}, Bike: "Road", On: &mar, OdometerKm: 2000})
	wantError(t, "a wheel", err, "not a rear wheel")
}

func TestPastAndCorrectedEnds(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	now, _ := fit(t, s, Fit{Part: PartRef{Type: "Rear Tire"}, Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 1000})
	got, err := s.AddPastUse(ctx, PastUse{Part: PartRef{ID: now.ID, Type: "Front Tire"}, Bike: "Road", FittedOn: p(on("2026-01-01")), RemovedOn: p(on("2026-02-01")), DistanceKm: 500})
	if err != nil || got.Type != "Rear Tire" || got.Uses[0].Type != "Front Tire" {
		t.Fatalf("an earlier time at the front: %+v, %v", got, err)
	}
	if got, err = s.UpdateUse(ctx, now.ID, got.Uses[1].ID, UseChange{Type: p("front tyre")}); err != nil || got.Type != "Front Tire" || got.Uses[1].Type != "Front Tire" {
		t.Errorf("it is at the front: %+v, %v", got, err)
	}
	other, _ := fit(t, s, Fit{Part: PartRef{Type: "Rear Tire"}, Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 1000})
	_, err = s.UpdateUse(ctx, other.ID, other.Uses[0].ID, UseChange{Type: p("Front Tire")})
	wantError(t, "taken", err, "already has")
	_, err = s.UpdateUse(ctx, other.ID, other.Uses[0].ID, UseChange{Type: p("Chain")})
	wantError(t, "a chain", err, "not a chain")
}

func TestMoveOfASharedTyre(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	addBikes(t, s, "Turbo")
	jan, mar := on("2026-01-01"), on("2026-03-01")
	a, _ := fit(t, s, Fit{Part: PartRef{Type: "Rear Tire"}, Bike: "Road", On: &jan, OdometerKm: 0})
	if err := s.ShareParts(ctx, "Road", "Turbo", []string{"Rear Tire"}, jan, 0); err != nil {
		t.Fatal(err)
	}
	parts, _ := s.Parts(ctx)
	_, err := s.UpdateUse(ctx, a.ID, parts[0].Uses[0].ID, UseChange{Type: p("Front Tire")})
	wantError(t, "correcting", err, "shared")
	a, _ = fit(t, s, Fit{Part: PartRef{ID: a.ID, Type: "Front Tire"}, Bike: "Road", On: &mar, OdometerKm: 500, Others: maintenance.Odometers{"turbo": 100}})
	if len(a.Uses) != 3 || a.FinishedKm() != 600 {
		t.Errorf("only the rear one is shared: %+v", a.Uses)
	}
	for _, u := range a.Uses {
		if want := map[bool]string{true: "Front Tire", false: "Rear Tire"}[u.DistanceKm == nil]; u.Type != want {
			t.Errorf("%+v, want %s", u, want)
		}
	}
}

func TestMergeFrontAndRear(t *testing.T) {
	s := withWax(t)
	past := func(kind, from, to string) int64 {
		got, err := s.AddPastUse(t.Context(), PastUse{Part: PartRef{Type: kind}, Bike: "Road", FittedOn: p(on(from)), RemovedOn: p(on(to)), DistanceKm: 500})
		if err != nil {
			t.Fatal(err)
		}
		return got.ID
	}
	first, second := past("Front Tire", "2026-01-01", "2026-02-01"), past("Rear Tire", "2026-02-01", "2026-03-01")
	got, err := s.MergeParts(t.Context(), first, []int64{second}, "")
	if err != nil || got.Type != "Rear Tire" || got.Uses[0].Type != "Front Tire" || got.Uses[1].Type != "Rear Tire" {
		t.Errorf("merged %+v, %v", got, err)
	}
}

func TestWorkOnATyreThatMovedSince(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	if _, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Front sealant", EveryDays: p(90), PartType: p("Front Tire")}); err != nil {
		t.Fatal(err)
	}
	a, _ := fit(t, s, Fit{Part: PartRef{Type: "Front Tire"}, Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 0})
	fit(t, s, Fit{Part: PartRef{ID: a.ID, Type: "Rear Tire"}, Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 500})
	logged(t, s, visit("2026-02-01", nil, maintenance.Work{Job: "Front sealant", PartID: &a.ID, PartKm: p(300.0)}))
}

func TestUpgradeNotesTheEndOfEachUse(t *testing.T) {
	s := oldDatabase(t, 10, `
		INSERT INTO bikes (id, name) VALUES (1, 'Road');
		INSERT INTO parts (id, type) VALUES (1, 'Front Tire');
		INSERT INTO part_uses (part_id, bike_id, fitted_km) VALUES (1, 1, 0);`)
	parts, err := s.Parts(t.Context())
	if err != nil || parts[0].Uses[0].Type != "Front Tire" {
		t.Errorf("%+v, %v", parts, err)
	}
}
