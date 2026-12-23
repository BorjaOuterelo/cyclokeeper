package store

import (
	"slices"
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

func TestTheOnlyWaxInUseIsAssumed(t *testing.T) {
	s := withWax(t) // the job "Wax"
	ctx := t.Context()
	if _, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Sealant", EveryDays: p(90)}); err != nil {
		t.Fatal(err)
	}
	log := func(date, job string) (*int64, error) {
		v, err := s.LogVisit(ctx, visit(date, p(float64(on(date).YearDay())), maintenance.Work{Job: job}), nil)
		if err != nil {
			return nil, err
		}
		return v.Work[0].WaxID, nil
	}
	check := func(name, date, job string, want int64) {
		t.Helper()
		got, err := log(date, job)
		if err != nil || (got == nil) != (want == 0) || (got != nil && *got != want) {
			t.Errorf("%s: %v, %v; want %d", name, got, err, want)
		}
	}
	check("no pot", "2026-01-02", "Wax", 0)
	jan, feb := on("2026-01-05"), on("2026-02-01")
	if _, err := s.SaveWax(ctx, WaxChange{Name: p("Pot"), FilledOn: &jan}); err != nil {
		t.Fatal(err)
	}
	check("the only one", "2026-01-10", "Wax", 1)
	check("before it was filled", "2026-01-03", "Wax", 0)
	check("no waxing", "2026-01-11", "Sealant", 0)
	if _, err := s.SaveWax(ctx, WaxChange{Replaces: 1, FilledOn: &feb}); err != nil {
		t.Fatal(err)
	}
	check("the one in the pot on that day", "2026-01-20", "Wax", 1)
	check("the fresh one", "2026-02-10", "Wax", 2)
	_, err := log("2026-02-01", "Wax")
	wantError(t, "either, on the day of the change", err, "which wax was used?", "Pot #1", "Pot #2")
	if _, err := s.SaveWax(ctx, WaxChange{Name: p("Other pot"), FilledOn: &feb}); err != nil {
		t.Fatal(err)
	}
	_, err = log("2026-02-12", "Wax")
	wantError(t, "two pots", err, "which wax was used?")
}

func TestFittingASetNamesIt(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	jan, feb, mar := on("2026-01-01"), on("2026-02-01"), on("2026-03-01")
	fit(t, s, Fit{Part: PartRef{Type: "Rear Wheel"}, Bike: "Road", On: &jan, OdometerKm: 1000})
	var ids []int64
	for _, kind := range []string{"Rear Wheel", "Rear Tire"} {
		a, err := s.AddPastUse(ctx, PastUse{Part: PartRef{Type: kind}, Bike: "Road", DistanceKm: 10})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	f := SetFit{Set: "Winter", Bike: "Road", On: feb, OdometerKm: 1100, PartIDs: ids}
	fitted, removed, err := s.FitSet(ctx, f)
	if err != nil || len(fitted) != 2 || len(removed) != 1 || !slices.ContainsFunc(fitted, func(p maintenance.Part) bool { return p.Set == "Winter" }) {
		t.Fatalf("fitted %+v, removed %+v, %v", fitted, removed, err)
	}
	f = SetFit{Set: "Summer", Bike: "Road", On: mar, OdometerKm: 1200, PartIDs: []int64{removed[0].ID, ids[1]}}
	_, _, err = s.FitSet(ctx, f)
	wantError(t, "in another set", err, `Rear Tire #3 is in set "Winter"`)
	f.PartIDs = []int64{99}
	_, _, err = s.FitSet(ctx, f)
	wantError(t, "unknown part", err, "part 99")
	f.PartIDs, f.Set = []int64{removed[0].ID}, " "
	_, _, err = s.FitSet(ctx, f)
	wantError(t, "no name", err, "name")
}
