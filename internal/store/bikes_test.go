package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestBikeDetails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(context.Background(), migrations[0]+migrations[1]+migrations[2]+migrations[3]+migrations[4]+`
		INSERT INTO bikes (name, retired) VALUES ('Road', 0), ('Old', 1);
		INSERT INTO odometers (bike_id, read_on, km) VALUES (1, '2026-01-01', 50);
		PRAGMA user_version = 5;`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	s := open(t, path)
	ctx := t.Context()
	if b, err := s.Bikes(ctx); err != nil || len(b) != 2 || b[0] != (Bike{Name: "Old", Retired: true}) || b[1] != (Bike{Name: "Road"}) {
		t.Fatalf("after the upgrade: %+v, %v", b, err)
	}
	if err := s.UpdateBike(ctx, "road", BikeChange{NewName: p(" Racer "), Size: p("54"), BoughtOn: p(on("2024-05-01")), Price: p(900.0)}); err != nil {
		t.Fatal(err)
	}
	b, _ := s.Bikes(ctx)
	if got := b[1]; got.Name != "Racer" || got.Size != "54" || *got.Price != 900 || !got.BoughtOn.Equal(on("2024-05-01")) {
		t.Errorf("bike = %+v", got)
	}
	for name, c := range map[string]BikeChange{"taken": {NewName: p("old")}, "empty": {NewName: p(" ")}, "year": {Year: p(24)}} {
		if s.UpdateBike(ctx, "Racer", c) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, _, err := s.UndoLast(ctx); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.Bikes(ctx); b[1] != (Bike{Name: "Road"}) {
		t.Errorf("after undoing: %+v", b[1])
	}
}
