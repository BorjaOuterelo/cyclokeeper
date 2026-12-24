package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

func TestOtherParts(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	jan, feb := on("2026-01-01"), on("2026-02-01")
	other := func(name string) PartRef { return PartRef{Type: "other", PartChange: PartChange{Name: &name}} }
	bell, _ := fit(t, s, Fit{Part: other("Bell"), Bike: "Road", On: &jan, OdometerKm: 100})
	fit(t, s, Fit{Part: other("Child seat"), Bike: "Road", On: &jan, OdometerKm: 100})
	_, replaced, err := s.FitPart(ctx, Fit{Part: other("bell"), Bike: "Road", On: &feb, OdometerKm: 200})
	if err != nil || replaced == nil || replaced.ID != bell.ID {
		t.Errorf("a new bell replaces the old one: %+v, %v", replaced, err)
	}
	_, _, err = s.FitPart(ctx, Fit{Part: PartRef{Type: "Other"}, Bike: "Road", On: &feb, OdometerKm: 200})
	wantError(t, "no name", err, "name")
	_, err = s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Oil", EveryKm: p(100.0), PartType: p("Other")})
	wantError(t, "a job that follows it", err, "Other")
	addBikes(t, s, "Turbo")
	wantError(t, "sharing it", s.ShareParts(ctx, "Road", "Turbo", []string{"Other"}, feb, 0), "Other")
}

func TestNewPartOnTheShelf(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	addBikes(t, s, "Gravel")
	line := func(kind string) ImportedPart {
		return ImportedPart{Spare: true, PastUse: PastUse{Part: PartRef{Type: kind, PartChange: PartChange{Brand: p("Acme")}}}}
	}
	out, err := s.ImportParts(ctx, "road", 0, nil, []ImportedPart{line("Chain")})
	if err != nil || len(out) != 1 || len(out[0].Uses) != 0 || out[0].Retired || out[0].ForBike != "Road" {
		t.Fatalf("spare = %+v, %v", out, err)
	}
	used := line("Chain")
	used.DistanceKm = 5
	_, err = s.ImportParts(ctx, "Road", 0, nil, []ImportedPart{used})
	wantError(t, "new with km", err, "never on a bike")
	feb := on("2026-02-01")
	got, _, err := s.FitPart(ctx, Fit{Part: PartRef{ID: out[0].ID}, Bike: "Gravel", On: &feb, OdometerKm: 10})
	if err != nil || len(got.Uses) != 1 {
		t.Errorf("fitted later, on another bike: %+v, %v", got, err)
	}
}

// oldDatabase makes a database as an older version left it, and opens it.
func oldDatabase(t *testing.T, version int, setup string) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range append(slices.Clone(migrations[:version]), setup, "PRAGMA user_version = "+string(rune('0'+version))) {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestUpgradeJoinsForkAndFrontShock(t *testing.T) {
	s := oldDatabase(t, 6, `
		INSERT INTO bikes (id, name) VALUES (1, 'MTB'), (2, 'Trail'), (3, 'Turbo');
		INSERT INTO parts (id, type, name) VALUES (1, 'Front Shock', ''), (2, 'Fork', ''), (3, 'Front Shock', ''), (4, 'Front Shock', 'Old one');
		INSERT INTO part_uses (part_id, bike_id, fitted_km) VALUES (1, 1, 0), (2, 2, 0), (3, 2, 0);
		INSERT INTO part_uses (part_id, bike_id, distance_km) VALUES (4, 2, 500);
		INSERT INTO jobs (bike_id, name, every_days, part_type) VALUES (1, 'Service', 365, 'Front Shock');
		INSERT INTO shares (part_type, bike_id, with_id) VALUES ('Front Shock', 1, 3);`)
	parts, err := s.Parts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[int64]string{}
	for _, p := range parts {
		got[p.ID] = p.Type + "/" + p.Name
	}
	if got[1] != "Fork/" || got[2] != "Fork/" || got[3] != "Other/Front Shock" || got[4] != "Fork/Old one" {
		t.Errorf("parts = %v", got)
	}
	jobs, _ := s.Jobs(t.Context())
	shares, _ := s.Shares(t.Context())
	if jobs[0].PartType != "Fork" || shares[0].PartType != "Fork" {
		t.Errorf("jobs %+v, shares %+v", jobs, shares)
	}
}

func TestExport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	s, err := Open(t.Context(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	addBikes(t, s, "Road")
	work := maintenance.Work{Title: `Bleed "rear"`, Measurements: []maintenance.Measurement{{What: "pad", Value: 1.5, Unit: "mm"}}}
	if _, err := s.LogVisit(t.Context(), visit("2026-01-02", p(100.0), work), nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveOdometers(t.Context(), []OdometerChange{{Bike: "Road", Km: p(120.0), On: on("2026-01-03")}}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := Export(t.Context(), path, &buf); err != nil { // while the server has it open
		t.Fatal(err)
	}
	var out map[string][]map[string]any
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("%v in %s", err, buf.String())
	}
	if out["bikes"][0]["name"] != "Road" || out["odometers"][0]["km"] != 120.0 || out["work"][0]["title"] != `Bleed "rear"` {
		t.Errorf("export = %s", buf.String())
	}
	if m, ok := out["work"][0]["measurements"].([]any); !ok || len(m) != 1 {
		t.Errorf("measurements are a list, not text: %v", out["work"][0])
	}
	// Whatever table is added later must be in it too.
	tables, err := collect(t.Context(), s.db, scanString, "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite%'")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range tables {
		if _, ok := out[name]; !ok && name != "changes" && name != "undo_log" {
			t.Errorf("%s is not exported", name)
		}
	}
	missing := filepath.Join(t.TempDir(), "none.db")
	if err := Export(t.Context(), missing, &buf); err == nil || !strings.Contains(err.Error(), missing) {
		t.Errorf("no database: %v", err)
	}
}
