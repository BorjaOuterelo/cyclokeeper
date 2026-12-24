package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

func TestOdometers(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	addBikes(t, s, "Gravel")
	save := func(c ...OdometerChange) error { t.Helper(); return s.SaveOdometers(ctx, c) }
	jan, feb, mar := on("2026-01-01"), on("2026-02-01"), on("2026-03-01")
	if err := save(OdometerChange{Bike: "road", On: feb, Km: p(200.0), Source: "app"}, OdometerChange{Bike: "Road", On: jan, Km: p(100.0)}, OdometerChange{Bike: "Gravel", On: jan, Km: p(900.0)}); err != nil {
		t.Fatal(err)
	}
	if err := save(OdometerChange{Bike: "Road", On: feb, Km: p(210.0), Source: "app"}); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]OdometerChange{
		"lower than before": {Bike: "Road", On: mar, Km: p(float64(150))},
		"higher than after": {Bike: "Road", On: jan, Km: p(float64(500))},
		"unknown bike":      {Bike: "Raod", On: mar, Km: p(float64(300))},
		"metres":            {Bike: "Road", On: mar, Km: p(float64(3e6))},
		"nothing to remove": {Bike: "Road", On: mar, Remove: true},
	} {
		if save(OdometerChange{Bike: "Gravel", On: mar, Km: p(950.0)}, c) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	got, err := s.Odometers(ctx, "", nil)
	if err != nil || len(got) != 3 || got[0].Bike != "Gravel" || got[2].Km != 210 || got[2].Source != "app" || !got[2].On.Equal(feb) {
		t.Errorf("readings = %+v, %v", got, err)
	}
	if err := save(OdometerChange{Bike: "Road", On: feb, Remove: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Odometers(ctx, "road", nil); len(got) != 1 {
		t.Errorf("after removing: %+v", got)
	}
	// A reading is not a change to take back, and it does not stand in the way of one.
	if undone, _, err := s.UndoLast(ctx); err != nil || undone.What != "add bike Gravel" {
		t.Errorf("undone %+v, %v", undone, err)
	}
	if got, _ := s.Odometers(ctx, "", nil); len(got) != 1 || got[0].Bike != "Road" {
		t.Errorf("after undoing the bike: %+v", got)
	}
}

func TestImportRides(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	if _, err := s.SaveRide(ctx, 0, wetRide); err != nil { // has a source id
		t.Fatal(err)
	}
	again := maintenance.Ride{Bike: "Road", On: wetRide.On, Km: wetRide.Km, Hours: 2, Title: "Mud", SourceID: wetRide.SourceID}
	other := maintenance.Ride{Bike: "Road", On: on("2026-02-02"), Km: 30}
	added, updated, err := s.ImportRides(ctx, []maintenance.Ride{again, other})
	if err != nil || added != 1 || updated != 1 {
		t.Fatalf("%d added, %d updated, %v", added, updated, err)
	}
	if added, updated, err = s.ImportRides(ctx, []maintenance.Ride{again, other}); err != nil || added != 0 || updated != 2 {
		t.Errorf("again: %d added, %d updated, %v", added, updated, err)
	}
	rides, _ := s.Rides(ctx, "", nil)
	if len(rides) != 2 || rides[0].WetKnown || !rides[1].Wet || !rides[1].WetKnown || rides[1].Note != "it's muddy" || rides[1].Hours != 2 {
		t.Errorf("rides = %+v", rides)
	}
	if _, err := s.SaveRide(ctx, rides[0].ID, maintenance.Ride{Bike: "Road", On: other.On, Km: 30, Wet: true}); err != nil {
		t.Fatal(err)
	}
	if rides, _ = s.Rides(ctx, "", nil); !rides[0].Wet || !rides[0].WetKnown {
		t.Errorf("after asking: %+v", rides[0])
	}
	if _, _, err := s.ImportRides(ctx, []maintenance.Ride{{Bike: "Road", On: other.On, Km: 5}, {Bike: "Road", On: other.On, Km: 9000}}); err == nil {
		t.Error("9000 km accepted")
	}
	if rides, _ = s.Rides(ctx, "", nil); len(rides) != 2 {
		t.Errorf("part of a bad list was saved: %d", len(rides))
	}
}

func TestUpgradeKeepsRides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(context.Background(), migrations[0]+migrations[1]+migrations[2]+migrations[3]+`
		INSERT INTO bikes (name) VALUES ('Road');
		INSERT INTO rides (bike_id, ridden_on, km, wet, note) VALUES (1, '2026-01-01', 50, 0, 'light spray');
		PRAGMA user_version = 4;`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	s := open(t, path)
	rides, err := s.Rides(t.Context(), "", nil)
	if err != nil || len(rides) != 1 || rides[0].Km != 50 || rides[0].Wet || !rides[0].WetKnown || rides[0].Note != "light spray" {
		t.Errorf("rides = %+v, %v", rides, err)
	}
}
