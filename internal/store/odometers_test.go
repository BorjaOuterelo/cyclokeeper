package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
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
