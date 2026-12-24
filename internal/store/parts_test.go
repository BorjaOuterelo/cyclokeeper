package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	wax := func(date string, odo, partKm *float64, id *int64) (maintenance.Work, error) {
		v, err := s.LogVisit(ctx, visit(date, odo, maintenance.Work{Job: "Wax", PartKm: partKm, PartID: id}), nil)
		if err != nil {
			return maintenance.Work{}, err
		}
		return v.Work[0], nil
	}
	if _, err := wax("2026-02-02", p(1010.0), nil, nil); err == nil {
		t.Error("no chain fitted: want an error")
	}
	one, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-02-01")), OdometerKm: 1000})
	if w, err := wax("2026-03-01", p(1250.0), nil, nil); err != nil || *w.PartKm != 250 || *w.PartID != one.ID || w.Part != "1 #1" {
		t.Errorf("fitted chain: %+v, %v", w, err)
	}
	if _, err := wax("2026-03-01", nil, nil, nil); err == nil {
		t.Error("the odometer is required")
	}
	if _, err := wax("2026-01-01", p(900.0), nil, nil); err == nil {
		t.Error("before it was fitted: want an error")
	}
	if w, err := wax("2026-01-01", nil, p(0.0), nil); err != nil || *w.PartKm != 0 {
		t.Errorf("with part_km: %v", err)
	}
	fit(t, s, Fit{Part: newChain("2"), Bike: "Road", On: p(on("2026-04-01")), OdometerKm: 1300, KeepPrevious: true})
	if w, err := wax("2026-04-02", nil, nil, &one.ID); err != nil || *w.PartKm != 300 {
		t.Errorf("on the shelf: %+v, %v", w, err)
	}
	if h, _ := s.PartWork(ctx); len(h) != 3 || h[0].PartKm != 0 {
		t.Errorf("work = %+v", h)
	}
	if h, _ := s.History(ctx, VisitFilter{PartID: one.ID, Limit: 2}); len(h) != 2 {
		t.Errorf("history of the part = %+v", h)
	}
	if v, err := s.UpdateVisit(ctx, 1, VisitChange{OdometerKm: p(1240.0)}); err != nil || *v.Work[0].PartKm != 240 {
		t.Errorf("the part's km have to follow the odometer: %+v, %v", v, err)
	}

	if _, err := s.DeletePart(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.History(ctx, VisitFilter{}); len(h) != 0 {
		t.Error("its services should go with the part")
	}
	if _, err := s.RemovePart(ctx, one.ID, on("2026-05-01"), 1, nil, true, ""); !errors.Is(err, ErrNotFound) {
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
	h, err := s.History(t.Context(), VisitFilter{})
	if err != nil || len(h) != 1 || *h[0].OdometerKm != 100 || h[0].Work[0].Job != "Wax" || h[0].Work[0].PartID != nil {
		t.Errorf("history = %+v, %v", h, err)
	}
}

func addBikes(t *testing.T, s *Store, names ...string) {
	t.Helper()
	for _, b := range names {
		if err := s.AddBike(t.Context(), b); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSharedChain(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	addBikes(t, s, "Turbo", "Gravel")
	one, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 1000})
	tire, _ := fit(t, s, Fit{Part: PartRef{Type: "Rear Tire"}, Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 1000})
	fit(t, s, Fit{Part: PartRef{Type: "Cassette"}, Bike: "Turbo", OdometerKm: 0})
	share := func(bike, with, kind, date string) error {
		return s.ShareParts(ctx, bike, with, []string{kind}, on(date), 500)
	}
	if share("road", "turbo", "chain", "2025-12-01") == nil {
		t.Error("before the chain was fitted: want an error")
	}
	if err := s.ShareParts(ctx, "road", "turbo", []string{"chain", "Pedals"}, on("2026-02-01"), 500); err != nil {
		t.Fatal(err)
	}
	if err := share("road", "turbo", "chain", "2026-02-01"); err != nil {
		t.Errorf("sharing it again: %v", err)
	}
	for name, l := range map[string][3]string{
		"itself": {"Gravel", "Gravel", "Chain"}, "second owner": {"Gravel", "Turbo", "Chain"},
		"borrower lends on": {"Turbo", "Gravel", "Chain"}, "owner borrows": {"Gravel", "Road", "Chain"},
		"has its own": {"Road", "Turbo", "Cassette"}, "unknown bike": {"Raod", "Turbo", "Saddle"}, "unknown type": {"Road", "Turbo", "wings"},
	} {
		if share(l[0], l[1], l[2], "2026-02-02") == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := s.UpdateBike(ctx, "Turbo", BikeChange{Retired: p(true)}); err == nil {
		t.Error("retiring a bike that shares: want an error")
	}

	next := Fit{Part: newChain("2"), Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 1100, KeepPrevious: true}
	if _, _, err := s.FitPart(ctx, next); err == nil {
		t.Error("the odometer of the other bike is required")
	}
	onTurbo := next
	onTurbo.Bike = "Turbo"
	if _, _, err := s.FitPart(ctx, onTurbo); err == nil {
		t.Error("it uses the other bike's chain: want an error")
	}
	if _, err := s.SaveJob(ctx, JobChange{Bike: "Turbo", Name: "Wax", EveryKm: p(300.0), PartType: p("Chain")}); err == nil {
		t.Error("chain job on the borrower: want an error")
	}
	next.Others = maintenance.Odometers{"turbo": 750}
	two, old := fit(t, s, next) // and the new chain is shared without asking
	if old.ID != one.ID || old.FinishedKm() != 350 {
		t.Errorf("chain 1 did %v km, want 100 outdoors and 250 indoors", old.FinishedKm())
	}
	// Pedals ridden on both bikes count both, whichever one is out today.
	pedals, _ := fit(t, s, Fit{Part: PartRef{Type: "Pedals"}, Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 1100, Others: next.Others})
	if km, err := pedals.Km(maintenance.Odometers{"road": 1110, "turbo": 755}); err != nil || km != 15 {
		t.Errorf("pedals = %v, %v; want 15", km, err)
	}
	if err := s.StopSharing(ctx, "Road", "Turbo", []string{"Saddle"}, on("2026-04-01"), 800); err == nil {
		t.Error("not shared: want an error")
	}
	if err := s.StopSharing(ctx, "Road", "Turbo", nil, on("2026-04-01"), 800); err != nil {
		t.Fatal(err)
	}
	if left, _ := s.Shares(ctx); len(left) != 0 {
		t.Errorf("shares = %+v", left)
	}
	off, err := s.RemovePart(ctx, two.ID, on("2026-05-01"), 1200, nil, true, "worn")
	if err != nil || off.FinishedKm() != 150 || off.Uses[0].Reason+off.Uses[1].Reason != "worn" {
		t.Errorf("chain 2 did %v km, %v; want 150: %+v", off.FinishedKm(), err, off.Uses)
	}
	off, err = s.RemovePart(ctx, tire.ID, on("2026-05-01"), 1200, nil, true, "")
	if err != nil || off.FinishedKm() != 200 {
		t.Errorf("tyre did %v km, %v; want 200", off.FinishedKm(), err)
	}
}

func TestMoveBetweenBikesAndSameAs(t *testing.T) {
	s := withWax(t)
	addBikes(t, s, "Gravel")
	a, _ := fit(t, s, Fit{Part: PartRef{Type: "Pedals", PartChange: PartChange{Brand: p("Acme"), Price: p(40.0), Seller: p(" Bike shop ")}}, Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 1000})
	move := Fit{Part: PartRef{ID: a.ID}, Bike: "Gravel", On: p(on("2026-02-01")), OdometerKm: 50}
	if _, _, err := s.FitPart(t.Context(), move); err == nil {
		t.Error("the odometer of the bike it leaves is required")
	}
	move.Others = maintenance.Odometers{"road": 1100}
	moved, _ := fit(t, s, move)
	if km, err := moved.Km(maintenance.Odometers{"gravel": 80}); err != nil || km != 130 {
		t.Errorf("km = %v, %v; want 130", km, err)
	}
	b, _ := fit(t, s, Fit{Part: PartRef{SameAs: a.ID}, Bike: "Road", On: p(on("2026-02-01")), OdometerKm: 1100})
	if b.ID == a.ID || b.Type != "Pedals" || b.Brand != "Acme" || b.Price != nil || b.Seller != "" || a.Seller != "Bike shop" {
		t.Errorf("same again = %+v", b)
	}
}

func TestWheelSets(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	newIn := func(kind, set string) PartRef { return PartRef{Type: kind, PartChange: PartChange{Set: &set}} }
	jan, feb, mar := on("2026-01-01"), on("2026-02-01"), on("2026-03-01")
	for _, kind := range []string{"Rear Wheel", "Rear Tire", "Cassette"} {
		fit(t, s, Fit{Part: newIn(kind, "Summer"), Bike: "Road", On: &jan, OdometerKm: 1000})
	}
	fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: &jan, OdometerKm: 1000})
	for _, kind := range []string{"Rear Wheel", "Rear Tire"} { // no cassette of its own
		if _, err := s.AddPastUse(ctx, PastUse{Part: newIn(kind, "Winter"), Bike: "Road", DistanceKm: 10}); err != nil {
			t.Fatal(err)
		}
	}
	on, off, err := s.FitSet(ctx, SetFit{Set: "winter", Bike: "Road", On: feb, OdometerKm: 1100})
	if err != nil || len(on) != 2 || len(off) != 3 || off[0].Retired || off[0].FinishedKm() != 100 {
		t.Fatalf("on = %+v, off = %+v, %v", on, off, err)
	}
	if _, _, err := s.FitSet(ctx, SetFit{Set: "Winter", Bike: "Road", On: feb, OdometerKm: 1100}); err == nil {
		t.Error("already on: want an error")
	}
	if _, _, err := s.FitSet(ctx, SetFit{Set: "Spring", Bike: "Road", On: feb, OdometerKm: 1100}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown set: %v", err)
	}
	tire, old := fit(t, s, Fit{Part: PartRef{Type: "Rear Tire"}, Bike: "Road", On: &feb, OdometerKm: 1150, PreviousReason: "damaged"})
	if tire, err = s.UpdatePart(ctx, tire.ID, PartChange{}); err != nil || tire.Set != "Winter" || !old.Retired || old.Uses[1].Reason != "damaged" {
		t.Errorf("new tyre = %+v, old = %+v, %v", tire, old, err)
	}
	if on, off, err = s.FitSet(ctx, SetFit{Set: "Summer", Bike: "Road", On: mar, OdometerKm: 1200}); err != nil || len(on) != 3 || len(off) != 2 {
		t.Errorf("back to summer: on = %+v, off = %+v, %v", on, off, err)
	}
	chain, _ := fittedPart(ctx, mustTx(t, s), "Road", maintenance.Slot{Type: "Chain"})
	if chain == nil {
		t.Error("the chain is in no set and stays")
	}
}

func mustTx(t *testing.T, s *Store) *sql.Tx {
	t.Helper()
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	return tx
}

func TestImport(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	list := []ImportedPart{
		{Current: true, PastUse: PastUse{Part: PartRef{Type: "Chain"}, DistanceKm: 300, FittedOn: p(on("2026-02-01"))}},
		{PastUse: PastUse{Part: PartRef{Type: "Chain", PartChange: PartChange{Retired: p(true)}}, DistanceKm: 2000, Reason: "worn"}},
		{Current: true, PastUse: PastUse{Part: PartRef{Type: "wings"}}},
	}
	if _, err := s.ImportParts(ctx, "Road", 5000, nil, list); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("bad line: %v", err)
	}
	if parts, _ := s.Parts(ctx); len(parts) != 0 {
		t.Fatal("nothing should be imported")
	}
	got, err := s.ImportParts(ctx, "Road", 5000, nil, list[:2])
	if err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	if km, err := got[0].Km(maintenance.Odometers{"road": 5010}); err != nil || km != 310 {
		t.Errorf("km = %v, %v; want 310", km, err)
	}
	if _, err := s.ImportParts(ctx, "Road", 5000, nil, list[:1]); err == nil {
		t.Error("a second chain on the bike: want an error")
	}
	if _, _, err := s.UndoLast(ctx); err != nil {
		t.Fatal(err)
	}
	if parts, _ := s.Parts(ctx); len(parts) != 0 {
		t.Error("an import is undone as a whole")
	}
}

func TestCorrectUse(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	if _, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Wax", PartType: p("chain")}); err != nil {
		t.Fatal(err)
	}
	one, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 1000})
	logged(t, s, visit("2026-01-10", p(1200.0), wax))
	// It was really fitted at 900, so it has 100 km more, before the waxing too.
	got, err := s.UpdateUse(ctx, one.ID, one.Uses[0].ID, UseChange{FittedKm: p(900.0)})
	if err != nil {
		t.Fatal(err)
	}
	if km, _ := got.Km(maintenance.Odometers{"road": 1250}); km != 350 {
		t.Errorf("km = %v, want 350", km)
	}
	if w, _ := s.PartWork(ctx); w[0].PartKm != 300 {
		t.Errorf("waxed at %v, want 300", w[0].PartKm)
	}
	if _, err := s.UpdateUse(ctx, one.ID, one.Uses[0].ID, UseChange{DistanceKm: p(1.0)}); err == nil {
		t.Error("still fitted: want an error")
	}
	if _, err := s.RemovePart(ctx, one.ID, on("2026-02-01"), 1300, nil, false, ""); err != nil {
		t.Fatal(err)
	}
	got, err = s.UpdateUse(ctx, one.ID, one.Uses[0].ID, UseChange{DistanceKm: p(410.0), Reason: p("worn")})
	if err != nil || got.FinishedKm() != 410 || got.Uses[0].Reason != "worn" {
		t.Errorf("got %+v, %v", got, err)
	}
	if w, _ := s.PartWork(ctx); w[0].PartKm != 300 {
		t.Errorf("waxed mid-stretch at %v, want 300 still", w[0].PartKm)
	}
}

// The upgrade must keep every figure of a database written by the last release.
func TestUpgradeFromTrainerLink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(context.Background(), migrations[0]+migrations[1]+migrations[2]+`
		INSERT INTO bikes (name) VALUES ('Road'), ('Turbo');
		UPDATE bikes SET trainer_for = 1 WHERE name = 'Turbo';
		INSERT INTO parts (type, name) VALUES ('Chain', '1');
		INSERT INTO part_uses (part_id, bike_id, fitted_on, fitted_km, borrowed) VALUES (1, 1, '2026-01-01', 100, 0), (1, 2, '2026-01-02', 50, 1);
		INSERT INTO jobs (bike_id, name, every_km, part_type) VALUES (1, 'Wax', 300, 'Chain');
		INSERT INTO services (id, job_id, done_on, odometer_km, cost, note, part_id, part_km) VALUES (7, 1, '2026-01-03', 105, 4, 'hot', 1, 15);
		PRAGMA user_version = 3;`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	backups := filepath.Join(dir, "backups")
	s, err := Open(t.Context(), path, backups)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := os.Stat(filepath.Join(backups, "before-upgrade-from-3.db")); err != nil {
		t.Error(err)
	}
	if sh, _ := s.Shares(t.Context()); len(sh) != 11 || sh[0].Bike != "Road" || sh[0].With != "Turbo" {
		t.Errorf("shares = %+v", sh)
	}
	parts, err := s.Parts(t.Context())
	if err != nil || len(parts) != 1 {
		t.Fatalf("parts = %+v, %v", parts, err)
	}
	if km, err := parts[0].Km(maintenance.Odometers{"road": 110, "turbo": 70}); err != nil || km != 30 {
		t.Errorf("km = %v, %v; want 30", km, err)
	}
	h, _ := s.History(t.Context(), VisitFilter{})
	if len(h) != 1 || h[0].ID != 7 || h[0].Bike != "Road" || *h[0].Cost != 4 || h[0].Note != "hot" || *h[0].Work[0].PartKm != 15 {
		t.Errorf("history = %+v", h)
	}
	if _, _, err := s.UndoLast(t.Context()); err == nil {
		t.Error("an upgrade cannot be undone")
	}
}
