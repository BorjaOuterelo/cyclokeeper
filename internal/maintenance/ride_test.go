package maintenance

import (
	"math"
	"testing"
)

func TestWetKmCountExtra(t *testing.T) {
	wax := Job{Bike: "Road", Name: "wax", EveryKm: 300, TopUpKm: 100, WetFactor: 2}
	plain := wax
	plain.WetFactor = 0
	last := &Service{DoneOn: day("2026-01-01"), OdometerKm: p(1000)}
	for name, tt := range map[string]struct {
		job  Job
		r    Reading
		want Status
		line string
	}{
		"wet km count double":            {wax, Reading{OdometerKm: p(1160), WetKm: 100}, OK, "260 of 300 km (160 ridden, 100 of them wet)"},
		"and make it due sooner":         {wax, Reading{OdometerKm: p(1200), WetKm: 100}, Due, "300 of 300 km (200 ridden, 100 of them wet)"},
		"not without a factor":           {plain, Reading{OdometerKm: p(1200), WetKm: 100}, OK, "200 of 300 km"},
		"never more wet than ridden":     {wax, Reading{OdometerKm: p(1100), WetKm: 500}, OK, "200 of 300 km (100 ridden, 100 of them wet)"},
		"a top-up after rain buys km":    {wax, Reading{OdometerKm: p(1250), WetKm: 100, TopUpKm: p(1200), TopUpWetKm: 100}, OK, "350 of 400 km (250 ridden, 100 of them wet), stretched by a top-up"},
		"rain after a top-up uses it up": {wax, Reading{OdometerKm: p(1350), WetKm: 50, TopUpKm: p(1300)}, Due, "400 of 400 km (350 ridden, 50 of them wet), stretched by a top-up"},
	} {
		if got := Evaluate(tt.job, last, tt.r, day("2026-01-10")); got.Status != tt.want || got.Usage[0] != tt.line {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for _, f := range []float64{0.5, -1, 11, math.NaN()} {
		if (Job{Name: "wax", EveryKm: 300, WetFactor: f}).Validate() == nil {
			t.Errorf("factor %v accepted", f)
		}
	}
	if (Job{Name: "sealant", EveryDays: 90, WetFactor: 2}).Validate() == nil {
		t.Error("factor without km accepted")
	}
}

// Work on the day of a ride counts as done after it, and rain only counts for
// the part that was on the bike.
func TestWetKmOfAPart(t *testing.T) {
	c := Part{Type: "Chain", Uses: []Use{
		{Bike: "Road", FittedOn: d("2026-01-01"), RemovedOn: d("2026-02-01"), DistanceKm: p(500)},
		{Bike: "Gravel", DistanceKm: p(10)}, // nobody knows when
		{Bike: "Gravel", FittedOn: d("2026-03-01"), FittedKm: p(0)},
	}}
	ride := func(bike, on string, km float64) Ride { return Ride{Bike: bike, On: day(on), Km: km, Wet: true} }
	rides := []Ride{
		ride("Road", "2026-01-01", 1), ride("Road", "2026-01-02", 2), ride("Road", "2026-02-01", 4), ride("Road", "2026-02-02", 8),
		ride("Gravel", "2026-01-15", 16), ride("Gravel", "2026-03-02", 32), {Bike: "Gravel", On: day("2026-03-03"), Km: 64},
	}
	if got := c.WetKm(rides, nil, nil); got != 2+4+32 {
		t.Errorf("all = %v", got)
	}
	if got := c.WetKm(rides, d("2026-01-02"), d("2026-02-01")); got != 4 {
		t.Errorf("between = %v", got)
	}
	if got := WetKm(rides, "Road", d("2026-01-01"), d("2026-02-01")); got != 6 {
		t.Errorf("bike = %v", got)
	}
}
