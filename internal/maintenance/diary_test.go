package maintenance

import (
	"math"
	"testing"
	"time"
)

func TestDiary(t *testing.T) {
	day := func(s string) time.Time {
		d, err := time.Parse(DateLayout, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	at := func(s string) *time.Time { d := day(s); return &d }
	km := func(f float64) *float64 { return &f }

	visits := []Visit{
		{ID: 1, Bike: "Road", DoneOn: day("2025-11-01"), OdometerKm: km(900), Cost: km(40), DoneBy: "Shop", Work: []Work{{Job: "Wax chain", Part: "Chain #1", Products: "hot wax"}, {Title: "True wheel"}}},
		{ID: 2, Bike: "Road", DoneOn: day("2026-03-01"), Cost: km(10), Work: []Work{{Job: "Wax chain", TopUp: true}}, Note: "in a hurry"},
		{ID: 3, Bike: "Gravel", DoneOn: day("2026-03-02"), Cost: km(99), Work: []Work{{Title: "Wash"}}},
	}
	parts := []Part{
		{ID: 1, Type: "Chain", Uses: []Use{{Bike: "Road", FittedOn: at("2025-10-01"), FittedKm: km(800), RemovedOn: at("2026-02-01"), DistanceKm: km(700), Reason: "worn"}}},
		{ID: 4, Type: "Pedals", Uses: []Use{ // off and on again on one day
			{Bike: "Road", FittedKm: km(0), RemovedOn: at("2026-02-10"), DistanceKm: km(1600)}, {Bike: "Road", FittedOn: at("2026-02-10"), FittedKm: km(1600)}}},
		{ID: 2, Type: "Chain", Brand: "Acme", Uses: []Use{{Bike: "Road", FittedOn: at("2026-02-01"), FittedKm: km(1500)}, {Bike: "Turbo", FittedOn: at("2026-02-01"), FittedKm: km(5), Borrowed: true}}},
		{ID: 3, Type: "Saddle", Uses: []Use{{Bike: "Road", FittedKm: km(0)}}}, // came with the bike
	}
	rides := []Ride{
		{Bike: "Road", On: day("2026-03-03"), Km: 60, Wet: true, Title: "Coast", Note: "mud everywhere"},
		{Bike: "Road", On: day("2026-03-04"), Km: 30},
	}

	var got []string
	for _, e := range Diary("Road", visits, parts, rides, nil, nil) {
		got = append(got, e.On.Format(DateLayout)+" "+e.Kind+": "+e.Text)
	}
	want := []string{
		"2026-03-03 ride: Coast: wet: mud everywhere",
		"2026-03-01 service: Wax chain (top-up). in a hurry",
		"2026-02-01 parts: Off: Chain #1 after 700 km, worn. On: Chain #2 (Acme)",
		"2025-11-01 service: Wax chain on Chain #1 with hot wax; True wheel, by Shop",
		"2025-10-01 parts: On: Chain #1",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries: %q", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %q, want %q", i, got[i], want[i])
		}
	}
	if e := Diary("Turbo", visits, parts, rides, nil, nil); len(e) != 0 {
		t.Errorf("borrowed parts are in the diary: %+v", e)
	}

	readings := []Logged{{Bike: "Road", Km: 2000, On: at("2026-04-01")}, {Bike: "Gravel", Km: 9000, On: at("2026-04-01")}, {Bike: "Road", Km: 5}}
	years := Years("Road", Known(readings, visits, parts, nil, nil), visits)
	if len(years) != 2 || years[0].Year != 2026 || years[1].Year != 2025 {
		t.Fatalf("years = %+v", years)
	}
	if y := years[0]; *y.Km != 500 || !y.From.Equal(day("2026-02-01")) || !y.To.Equal(day("2026-04-01")) || y.Services != 1 || y.Cost != 10 {
		t.Errorf("2026 = %+v", y)
	}
	if y := years[1]; *y.Km != 100 || y.Services != 1 || y.Cost != 40 {
		t.Errorf("2025 = %+v", y)
	}
	// An odometer long before the year is a worse start than an early one in it.
	if y := Years("Road", []Logged{{Bike: "Road", Km: 100, On: at("2025-05-01")}, {Bike: "Road", Km: 700, On: at("2026-02-01")}, {Bike: "Road", Km: 900, On: at("2026-06-01")}}, nil); *y[0].Km != 200 || y[1].Km != nil {
		t.Errorf("from the nearest odometer = %+v", y)
	}
	cents := []Visit{{Bike: "Road", DoneOn: day("2026-01-01"), Cost: km(0.1)}, {Bike: "Road", DoneOn: day("2026-01-02"), Cost: km(0.2)}}
	if y := Years("Road", nil, cents); y[0].Cost != 0.3 {
		t.Errorf("cost = %v", y[0].Cost)
	}
	if y := Years("Gravel", nil, visits); len(y) != 1 || y[0].Km != nil || y[0].Cost != 99 {
		t.Errorf("without odometers = %+v", y)
	}
}

func TestBikeValidate(t *testing.T) {
	bad := -1.0
	for name, b := range map[string]Bike{
		"no name": {}, "short year": {Name: "x", Year: 24}, "grams": {Name: "x", WeightKg: 8200},
		"not a number": {Name: "x", WeightKg: math.NaN()}, "price": {Name: "x", Price: &bad},
	} {
		if b.Validate() == nil {
			t.Errorf("%s is accepted", name)
		}
	}
	if err := (Bike{Name: "x", Year: 2024, WeightKg: 8.2}).Validate(); err != nil {
		t.Error(err)
	}
}
