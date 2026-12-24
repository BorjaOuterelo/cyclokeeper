package maintenance

import (
	"strings"
	"testing"
)

func TestNext(t *testing.T) {
	today := day("2026-05-01")
	either := Job{Bike: "Road", Name: "Bolts", EveryKm: 1000, EveryDays: 100, WetFactor: 2}
	hours := Job{Bike: "Road", Name: "Fork", EveryHours: 50}
	last := &Service{DoneOn: day("2026-04-01"), OdometerKm: p(4000)}
	for name, tt := range map[string]struct {
		job  Job
		r    Reading
		at   *float64
		want string
	}{
		"km and days":            {either, Reading{OdometerKm: p(4200)}, p(4200), "at 5000 km or on 2026-07-10, whichever comes first"},
		"wet km bring it nearer": {either, Reading{OdometerKm: p(4200), WetKm: 50}, p(4200), "at 4950 km or on 2026-07-10, whichever comes first"},
		"on two bikes":           {Job{Bike: "Road", Name: "x", EveryKm: 300}, Reading{OdometerKm: p(4200)}, nil, "after 100 more km"},
		"hours":                  {hours, Reading{Hours: p(20)}, p(4200), "after 30 more riding hours"},
		"overdue":                {either, Reading{OdometerKm: p(5200)}, p(5200), ""},
		"nothing known":          {hours, Reading{}, nil, ""},
	} {
		if got := Evaluate(tt.job, last, tt.r, today).Next(tt.at, today); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

func TestPace(t *testing.T) {
	today := day("2026-05-01")
	for name, tt := range map[string]struct {
		known []Logged
		want  float64 // 0 is unknown
	}{
		"steady":               {[]Logged{reading(1000, "2026-03-22"), reading(1200, "2026-04-11"), reading(1400, "2026-05-01")}, 10},
		"older rides are past": {[]Logged{reading(0, "2025-05-01"), reading(1000, "2026-04-01"), reading(1060, "2026-05-01")}, 2},
		"too short a time":     {[]Logged{reading(1000, "2026-04-28"), reading(1200, "2026-05-01")}, 0},
		"one reading":          {[]Logged{reading(1000, "2026-04-28")}, 0},
		"goes down":            {[]Logged{reading(1000, "2026-03-28"), reading(100, "2026-05-01")}, 0},
		"long ago":             {[]Logged{reading(1000, "2025-03-28"), reading(2000, "2025-05-01")}, 0},
	} {
		if got := Pace("Road", tt.known, today); got != tt.want {
			t.Errorf("%s: %v km a day, want %v", name, got, tt.want)
		}
	}
}

func TestMonths(t *testing.T) {
	got := Months("Road", []Logged{reading(100, "2026-01-30"), reading(400, "2026-02-27"), reading(450, "2026-04-10"), reading(500, "2026-04-20"), {Bike: "Turbo", Km: 1, On: d("2026-02-02")}})
	want := []Span{
		{From: day("2026-04-10"), To: day("2026-04-20"), Km: 50}, // the reading of February is too far from 1 April
		{From: day("2026-01-30"), To: day("2026-02-27"), Km: 300},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("got %+v", got)
	}
}

func TestLives(t *testing.T) {
	retired := func(kind, model string, km float64, from, to, reason string) Part {
		u := Use{Bike: "Road", DistanceKm: p(km), Reason: reason}
		if from != "" {
			u.FittedOn, u.RemovedOn = d(from), d(to)
		}
		return Part{Type: kind, Brand: "Acme", Model: model, Retired: true, Uses: []Use{u}}
	}
	parts := []Part{
		retired("Rear Tire", "Fast", 3000, "2025-01-01", "2025-04-11", "worn"), // 100 days
		retired("Rear Tire", "Fast", 5000, "", "", ""),
		retired("Rear Tire", "Slow", 4000, "2025-04-11", "2025-10-28", "damaged"), // 200 days
		retired("Rear Tire", "Slow", 100, "2025-04-11", "2025-04-12", "upgraded"), // not worn out
		{Type: "Rear Tire", Uses: []Use{{Bike: "Road", FittedKm: p(1)}}},          // still in use
		retired("Chain", "C", 2000, "", "", "worn"),
	}
	got := Lives(parts)
	if len(got) != 4 {
		t.Fatalf("got %d: %+v", len(got), got)
	}
	if l := got[0]; l.Type != "Chain" || l.Parts != 1 || l.AverageKm != 2000 || l.AverageDays != 0 {
		t.Errorf("chain = %+v", l)
	}
	if l := got[1]; l.Type != "Rear Tire" || l.Model != "" || l.Parts != 3 || l.AverageKm != 4000 || l.ShortestKm != 3000 || l.LongestKm != 5000 || l.AverageDays != 150 || l.LeftOut != 1 {
		t.Errorf("tyres = %+v", l)
	}
	if l := got[2]; l.Model != "Acme Fast" || l.Parts != 2 || l.AverageKm != 4000 {
		t.Errorf("one model = %+v", l)
	}
}

func TestDaysOfAPart(t *testing.T) {
	today := day("2026-05-01")
	c := chain() // 31 days, then on since 1 March
	if got, ok := c.Days(today); !ok || got != 31+61 {
		t.Errorf("got %d, %v", got, ok)
	}
	c.Uses = append(c.Uses, Use{Bike: "Turbo", FittedOn: d("2026-03-01"), FittedKm: p(0), Borrowed: true})
	if got, _ := c.Days(today); got != 92 {
		t.Errorf("shared with a trainer: %d", got)
	}
	c.Uses[0].FittedOn = nil
	if _, ok := c.Days(today); ok {
		t.Error("a date is unknown")
	}
}

func TestToAskAbout(t *testing.T) {
	rides := []Ride{
		{ID: 1, Bike: "Road", On: day("2026-04-01"), Km: 50},
		{ID: 2, Bike: "Road", On: day("2026-04-05"), Km: 50, WetKnown: true},
		{ID: 3, Bike: "Road", On: day("2026-04-06"), Km: 50},
		{ID: 4, Bike: "Gravel", On: day("2026-04-06"), Km: 50},
	}
	if got := ToAskAbout(rides, "Road", d("2026-04-01")); len(got) != 1 || got[0].ID != 3 {
		t.Errorf("got %+v", got)
	}
}

func TestWithout(t *testing.T) {
	for _, tt := range []struct{ status, want Status }{{OK, NeedsReading}, {Soon, Soon}, {Due, Due}} {
		if got := (Result{Status: tt.status}).Without([]string{"planned km"}); got.Status != tt.want {
			t.Errorf("%s became %s", tt.status, got.Status)
		}
	}
	if got := (Result{Status: OK}).Without(nil); got.Status != OK {
		t.Errorf("nothing missing: %s", got.Status)
	}
}

func TestRecaps(t *testing.T) {
	id := func(n int64) *int64 { return &n }
	visits := []Visit{ // newest first
		{Bike: "Road", DoneOn: day("2026-04-01"), OdometerKm: p(900), Work: []Work{{Job: "Wax", PartID: id(1), Part: "A #1", PartKm: p(700)}}},
		{Bike: "Road", DoneOn: day("2026-03-20"), Work: []Work{{Job: "Wax", PartID: id(1), Part: "A #1", TopUp: true}}},
		{Bike: "Road", DoneOn: day("2026-03-02"), OdometerKm: p(500), Work: []Work{{Job: "Wax", PartID: id(1), Part: "A #1", PartKm: p(300)}, {Title: "Wash"}}},
		{Bike: "Gravel", DoneOn: day("2026-01-01"), Work: []Work{{Job: "Wax"}}},
	}
	got := Recaps(visits, func(w Work) bool { return w.Job == "Wax" })
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if r := got[0]; r.Bike != "Road" || r.What != "Wax" || r.Part != "A #1" || r.Times != 2 || r.AverageDays != 30 || *r.AverageKm != 400 || *r.LastKm != 700 {
		t.Errorf("road = %+v", r)
	}
	if r := got[1]; r.Times != 1 || r.AverageKm != nil || r.LastKm != nil {
		t.Errorf("gravel = %+v", r)
	}
}

func TestPartTypesLike(t *testing.T) {
	for in, want := range map[string]string{
		"chain": "Chain", "Rear tyre": "Rear Tire", "tyres": "Front Tire,Rear Tire", "brake pads": "Front Brake Pads,Rear Brake Pads",
	} {
		if got, err := PartTypesLike(in); err != nil || strings.Join(got, ",") != want {
			t.Errorf("%s: %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"wings", "", "true the rear wheel"} {
		if got, err := PartTypesLike(in); err == nil {
			t.Errorf("%q: %q", in, got)
		}
	}
}
