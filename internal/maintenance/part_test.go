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
	if km, err := c.Km(Odometers{"road": 1150}); err != nil || km != 350 {
		t.Errorf("km = %v, %v; want 350", km, err)
	}
	if _, err := c.Km(nil); err == nil {
		t.Error("a fitted part needs the odometer")
	}
	if _, err := c.Km(Odometers{"road": 999}); err == nil {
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
		odo  Odometers
		want Status
	}{
		"counts the part, not the bike":      {wax, chain(), waxedAt(200), Odometers{"road": 1200}, OK},
		"due on the part's km":               {wax, chain(), waxedAt(200), Odometers{"road": 1300}, Due},
		"never serviced counts from new":     {wax, chain(), nil, Odometers{"road": 1100}, Due},
		"no odometer":                        {wax, chain(), waxedAt(200), nil, NeedsReading},
		"date makes it due without odometer": {both, chain(), waxedAt(200), nil, Due},
		"unknown start date":                 {both, unknownDate, nil, Odometers{"road": 10}, NeverLogged},
		"unknown start date, km only":        {wax, unknownDate, nil, Odometers{"road": 10}, OK},
	} {
		if got := EvaluatePart(tt.job, tt.part, tt.last, nil, nil, tt.odo, day("2026-04-15")); got.Status != tt.want {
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
	for want, part := range map[string]Part{
		"Chain":               {Type: "Chain"},
		"Chain 2":             {Type: "Chain", Name: "Chain 2"},
		"Chain #7 (Acme C1)":  {ID: 7, Type: "Chain", Brand: "Acme", Model: "C1"},
		"Chain 2 #8 (Acme X)": {ID: 8, Type: "Chain", Name: "Chain 2", Brand: "Acme", Model: "X"},
	} {
		if got := part.Label(); got != want {
			t.Errorf("label %q, want %q", got, want)
		}
	}
	if (Part{WeightKg: math.NaN()}).Validate() == nil || (Part{ReplaceKm: -1}).Validate() == nil || (Part{Price: p(-1)}).Validate() == nil {
		t.Error("want errors")
	}
}

func TestSharedKmCount(t *testing.T) {
	c := chain()
	c.Uses = append(c.Uses, Use{Bike: "Turbo", FittedOn: d("2026-03-01"), FittedKm: p(500), Borrowed: true})
	if u, ok := c.Fitted(); !ok || u.Bike != "Road" {
		t.Errorf("fitted = %+v", u)
	}
	if km, err := c.Km(Odometers{"road": 1100, "turbo": 550}); err != nil || km != 350 {
		t.Errorf("km = %v, %v; want 350", km, err)
	}
	got := EvaluatePart(Job{Bike: "Road", Name: "wax", EveryKm: 300}, c, nil, nil, nil, Odometers{}, day("2026-04-15"))
	if got.Status != NeedsReading || len(got.Missing) != 2 {
		t.Errorf("want both odometers asked for, got %+v", got)
	}
}

func TestSpare(t *testing.T) {
	wax := Job{Name: "Wax chain", EveryKm: 300}
	c := chain()
	c.ID, c.Uses = 3, c.Uses[:1]
	for want, last := range map[string]*PartService{
		"Chain 1 #3 is on the shelf, ready to fit":                                          {PartKm: 200},
		"Chain 1 #3 is on the shelf but not ready: 50 km since \"Wax chain\" was last done": {PartKm: 150},
	} {
		if got := Spare(wax, c, last); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if got := Spare(wax, Part{Type: "Chain"}, nil); got != "Chain is on the shelf, ready to fit" {
		t.Errorf("new chain: %q", got)
	}
}

func TestParseReason(t *testing.T) {
	if got, err := ParseReason(" Worn "); err != nil || got != "worn" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := ParseReason("bored"); err == nil {
		t.Error("want an error")
	}
}

func TestLastLogged(t *testing.T) {
	day := func(d int) *time.Time { v := time.Date(2026, 3, d, 0, 0, 0, 0, time.UTC); return &v }
	km := func(v float64) *float64 { return &v }
	visits := []Visit{
		{Bike: "Road", DoneOn: *day(9), OdometerKm: km(900)},
		{Bike: "road ", DoneOn: *day(5), OdometerKm: km(700)},
		{Bike: "Road", DoneOn: *day(20)}, // no reading
		{Bike: "Gravel", DoneOn: *day(21), OdometerKm: km(5000)},
	}
	if got := LastLogged("Road", nil, visits, nil); got == nil || got.Km != 900 || !got.On.Equal(*day(9)) {
		t.Errorf("from services: %+v", got)
	}
	parts := []Part{{Uses: []Use{{Bike: "Road", FittedKm: km(950)}, {Bike: "Road", FittedKm: km(950), FittedOn: day(12)}, {Bike: "Road", DistanceKm: km(40)}}}}
	if got := LastLogged("Road", nil, visits, parts); got == nil || got.Km != 950 || got.On == nil || !got.On.Equal(*day(12)) {
		t.Errorf("from parts: %+v", got)
	}
	if got := LastLogged("Turbo", nil, visits, parts); got != nil {
		t.Errorf("no readings: %+v", got)
	}
}
