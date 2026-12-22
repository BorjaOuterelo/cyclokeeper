package maintenance

import (
	"math"
	"testing"
	"time"
)

func d(s string) *time.Time { t := day(s); return &t }

// chain has 200 km from an earlier use and was refitted at 1000 km.
func chain() Part {
	return Part{Type: "Chain", Name: "Chain 1", Uses: []Use{
		{Bike: "Road", FittedOn: d("2026-01-01"), RemovedOn: d("2026-02-01"), DistanceKm: p(200)},
		{Bike: "Road", FittedOn: d("2026-03-01"), FittedKm: p(1000)},
	}}
}

func TestPartKm(t *testing.T) {
	c := chain()
	if km, err := c.Km(p(1150)); err != nil || km != 350 {
		t.Errorf("km = %v, %v; want 350", km, err)
	}
	if _, err := c.Km(nil); err == nil {
		t.Error("a fitted part needs the odometer")
	}
	if _, err := c.Km(p(999)); err == nil {
		t.Error("an odometer below the fitting must be refused")
	}
	c.Uses = c.Uses[:1]
	if km, err := c.Km(nil); err != nil || km != 200 {
		t.Errorf("on the shelf: %v, %v; want 200", km, err)
	}
}

func TestEvaluatePart(t *testing.T) {
	wax := Job{Bike: "Road", Name: "wax", EveryKm: 300}
	both := Job{Bike: "Road", Name: "check", EveryKm: 300, EveryDays: 30}
	waxedAt := func(km float64) *PartService { return &PartService{DoneOn: day("2026-03-01"), PartKm: km} }
	unknownDate := Part{Type: "Frame", Uses: []Use{{Bike: "Road", FittedKm: p(0)}}}
	for name, tt := range map[string]struct {
		job  Job
		part Part
		last *PartService
		odo  *float64
		want Status
	}{
		"counts the part, not the bike":      {wax, chain(), waxedAt(200), p(1200), OK},
		"due on the part's km":               {wax, chain(), waxedAt(200), p(1300), Due},
		"never serviced counts from new":     {wax, chain(), nil, p(1100), Due},
		"no odometer":                        {wax, chain(), waxedAt(200), nil, NeedsReading},
		"date makes it due without odometer": {both, chain(), waxedAt(200), nil, Due},
		"unknown start date":                 {both, unknownDate, nil, p(10), NeverLogged},
		"unknown start date, km only":        {wax, unknownDate, nil, p(10), OK},
	} {
		if got := EvaluatePart(tt.job, tt.part, tt.last, tt.odo, day("2026-04-15")); got.Status != tt.want {
			t.Errorf("%s: %+v, want %s", name, got, tt.want)
		}
	}
}

func TestParsePartType(t *testing.T) {
	if got, err := ParsePartType(" front tyre "); err != nil || got != "Front Tire" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := ParsePartType("flux capacitor"); err == nil {
		t.Error("want an error")
	}
}

func TestLabelAndValidate(t *testing.T) {
	for want, p := range map[string]Part{
		"Chain":            {Type: "Chain"},
		"Chain 2":          {Type: "Chain", Name: "Chain 2"},
		"Acme C1":          {Type: "Chain", Brand: "Acme", Model: "C1"},
		"Chain 2 (Acme X)": {Type: "Chain", Name: "Chain 2", Brand: "Acme", Model: "X"},
	} {
		if got := p.Label(); got != want {
			t.Errorf("label %q, want %q", got, want)
		}
	}
	if (Part{WeightKg: math.NaN()}).Validate() == nil || (Part{ReplaceKm: -1}).Validate() == nil {
		t.Error("want errors")
	}
}
