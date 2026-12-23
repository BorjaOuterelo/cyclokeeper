package store

import (
	"reflect"
	"strings"
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// past adds a finished stretch of a new chain.
func past(t *testing.T, s *Store, name, from, to string, km float64) maintenance.Part {
	t.Helper()
	u := PastUse{Part: newChain(name), Bike: "Road", DistanceKm: km}
	if from != "" {
		u.FittedOn = p(on(from))
	}
	if to != "" {
		u.RemovedOn = p(on(to))
	}
	part, err := s.AddPastUse(t.Context(), u)
	if err != nil {
		t.Fatal(err)
	}
	return part
}

func followChain(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.SaveJob(t.Context(), JobChange{Bike: "Road", Name: "Wax", PartType: p("Chain")}); err != nil {
		t.Fatal(err)
	}
}

func waxedAt(t *testing.T, s *Store) (out []float64) {
	t.Helper()
	work, err := s.PartWork(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range work {
		if w.PartID != 1 {
			t.Errorf("work left on part %d", w.PartID)
		}
		out = append(out, w.PartKm)
	}
	return out
}

func TestMergeOneEntryPerWax(t *testing.T) {
	s := withWax(t)
	followChain(t, s)
	past(t, s, "2-w1", "2026-01-01", "2026-02-01", 310)
	past(t, s, "2-w2", "2026-02-01", "2026-03-01", 290)
	fit(t, s, Fit{Part: newChain("2-w3"), Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 1600})
	before := dump(t, s)

	// Given out of order, and one wax is already logged.
	if _, err := s.LogVisit(t.Context(), visit("2026-03-01", p(1600.0), maintenance.Work{Job: "Wax"}), nil); err != nil {
		t.Fatal(err)
	}
	m, err := s.MergeParts(t.Context(), 1, []int64{3, 2}, "wax")
	if err != nil {
		t.Fatal(err)
	}
	if km, err := m.Km(maintenance.Odometers{"road": 1700}); err != nil || km != 700 || m.Name != "2-w1" || m.Retired || len(m.Uses) != 3 {
		t.Errorf("merged = %+v, %v km, %v", m, km, err)
	}
	if got := waxedAt(t, s); !reflect.DeepEqual(got, []float64{0, 310, 600}) {
		t.Errorf("waxed at %v", got)
	}
	if parts, _ := s.Parts(t.Context()); len(parts) != 1 {
		t.Errorf("%d parts left", len(parts))
	}
	for range 2 {
		if _, _, err := s.UndoLast(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := dump(t, s); !reflect.DeepEqual(got, before) {
		t.Errorf("undone:\n got %v\nwant %v", got, before)
	}
}

// Chain 1 was used, rested while an entry for the same chain was used, and went
// back on. Its later services move up by the km in between.
func TestMergeInterleavedKeepsServicesInPlace(t *testing.T) {
	s := withWax(t)
	followChain(t, s)
	past(t, s, "1", "2026-01-01", "2026-02-01", 100)
	past(t, s, "1 again", "2026-02-01", "2026-03-01", 50)
	fit(t, s, Fit{Part: PartRef{ID: 1}, Bike: "Road", On: p(on("2026-03-01")), OdometerKm: 1150})
	log := func(date string, part int64, km float64) {
		t.Helper()
		if _, err := s.LogVisit(t.Context(), visit(date, nil, maintenance.Work{Job: "Wax", PartID: &part, PartKm: &km}), nil); err != nil {
			t.Fatal(err)
		}
	}
	log("2026-01-15", 1, 40)
	log("2026-02-01", 1, 100) // at the end of the first stretch
	log("2026-02-10", 2, 20)
	log("2026-03-01", 1, 100) // at the start of the last one
	log("2026-03-10", 1, 130)
	if _, err := s.MergeParts(t.Context(), 1, []int64{2}, ""); err != nil {
		t.Fatal(err)
	}
	if got := waxedAt(t, s); !reflect.DeepEqual(got, []float64{40, 100, 120, 150, 180}) {
		t.Errorf("waxed at %v", got)
	}
}

func TestMergeRefusesAndChangesNothing(t *testing.T) {
	s := withWax(t)
	followChain(t, s)
	past(t, s, "a", "2026-01-01", "2026-02-06", 100)
	past(t, s, "b", "2026-02-01", "2026-03-01", 100) // overlaps a
	past(t, s, "c", "", "", 100)
	fit(t, s, Fit{Part: newChain("d"), Bike: "Road", On: p(on("2026-04-01")), OdometerKm: 1000})
	if err := s.AddBike(t.Context(), "MTB"); err != nil {
		t.Fatal(err)
	}
	fit(t, s, Fit{Part: newChain("e"), Bike: "MTB", On: p(on("2026-04-01")), OdometerKm: 10})
	fit(t, s, Fit{Part: PartRef{Type: "Cassette"}, Bike: "Road", On: p(on("2026-04-01")), OdometerKm: 1000})
	before := dump(t, s)
	for want, tt := range map[string]struct {
		others []int64
		job    string
	}{
		"both on Road":       {[]int64{2}, ""},
		"is not known":       {[]int64{3}, "Wax"},
		"is a cassette":      {[]int64{6}, ""},
		"given twice":        {[]int64{1}, ""},
		"not found":          {[]int64{99}, ""},
		"at least two":       {nil, ""},
		"on a bike now":      {[]int64{4, 5}, ""},
		`job "Polish" on bi`: {[]int64{4}, "Polish"},
	} {
		if _, err := s.MergeParts(t.Context(), 1, tt.others, tt.job); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	if got := dump(t, s); !reflect.DeepEqual(got, before) {
		t.Error("a refused merge changed something")
	}
}
