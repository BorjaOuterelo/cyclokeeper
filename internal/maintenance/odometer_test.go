package maintenance

import (
	"math"
	"slices"
	"strings"
	"testing"
)

func reading(km float64, on string) Logged {
	l := Logged{Bike: "Road", Km: km}
	if on != "" {
		l.On = d(on)
	}
	return l
}

func TestLatestReadingWins(t *testing.T) {
	for name, tt := range map[string]struct {
		known []Logged
		want  float64
	}{
		"further":                         {[]Logged{reading(100, "2026-01-01"), reading(150, "2026-01-09")}, 150},
		"rounded down since":              {[]Logged{reading(100.3, "2026-01-01"), reading(100.2, "2026-01-09")}, 100.2},
		"in any order":                    {[]Logged{reading(100.2, "2026-01-09"), reading(100.3, "2026-01-01")}, 100.2},
		"a wrong high one does not stick": {[]Logged{reading(41000, "2026-01-01"), reading(4100, "2026-01-09")}, 4100},
		"after the ride of that day":      {[]Logged{reading(180, "2026-01-09"), reading(100, "2026-01-09")}, 180},
		"a date beats none":               {[]Logged{reading(500, ""), reading(100, "2026-01-01")}, 100},
		"without dates":                   {[]Logged{reading(100, ""), reading(500, ""), reading(300, "")}, 500},
	} {
		if got := LastLogged("road", tt.known); got == nil || got.Km != tt.want {
			t.Errorf("%s: %+v, want %v", name, got, tt.want)
		}
	}
	if got := LastLogged("Turbo", []Logged{reading(100, "2026-01-01")}); got != nil {
		t.Errorf("another bike: %+v", got)
	}
}

func TestKnownOdometersComeFromEveryRecord(t *testing.T) {
	visits := []Visit{
		{ID: 7, Bike: "Road", DoneOn: day("2026-03-01"), OdometerKm: p(900)},
		{ID: 8, Bike: "Road", DoneOn: day("2026-03-02")}, // no odometer
	}
	parts := []Part{{ID: 3, Type: "Chain", Uses: []Use{
		{Bike: "Road", DistanceKm: p(40)}, // imported without odometer
		{Bike: "Road", FittedOn: d("2026-03-03"), FittedKm: p(950), RemovedOn: d("2026-03-09"), DistanceKm: p(50)},
		{Bike: "Turbo", FittedKm: p(5), Borrowed: true},
	}}}
	jobs := []Job{{Bike: "Road", Name: "Bolts", StartOn: d("2026-01-01"), StartKm: p(100)}, {Bike: "Road", Name: "Wax"}}
	var got []string
	for _, l := range Known([]Logged{reading(1200, "2026-04-01")}, visits, parts, jobs, nil) {
		got = append(got, l.String())
	}
	want := []string{
		"Road at 1200.0 km on 2026-04-01 (saved odometer)",
		"Road at 900.0 km on 2026-03-01 (service 7)",
		"Road at 950.0 km on 2026-03-03 (when Chain #3 went on)",
		"Road at 1000.0 km on 2026-03-09 (when Chain #3 came off)",
		"Turbo at 5.0 km on an unknown date (when Chain #3 went on)",
		`Road at 100.0 km on 2026-01-01 (start of "Bolts")`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestClashes(t *testing.T) {
	for name, tt := range map[string]struct {
		known []Logged
		want  int
	}{
		"goes up":                 {[]Logged{reading(200, "2026-01-03"), reading(100, "2026-01-01")}, 0},
		"rounded down":            {[]Logged{reading(100, "2026-01-01"), reading(99.5, "2026-01-02")}, 0},
		"goes down":               {[]Logged{reading(100, "2026-01-01"), reading(98, "2026-01-02")}, 1},
		"before and after a ride": {[]Logged{reading(300, "2026-01-01"), reading(100, "2026-01-01")}, 0},
		"later than the ride":     {[]Logged{reading(300, "2026-01-01"), reading(100, "2026-01-01"), reading(200, "2026-01-02")}, 1},
		"a digit too many":        {[]Logged{reading(4100, "2026-01-01"), reading(41000, "2026-01-02")}, 1},
		"the same, on one day":    {[]Logged{reading(4100, "2026-01-01"), reading(41000, "2026-01-01")}, 1},
		"far, over a long time":   {[]Logged{reading(100, "2024-01-01"), reading(41000, "2026-01-01")}, 0},
		"no date, no say":         {[]Logged{reading(900, ""), reading(100, "2026-01-01")}, 0},
		"another bike":            {[]Logged{{Bike: "Turbo", Km: 900, On: d("2026-01-01")}, reading(100, "2026-01-02")}, 0},
	} {
		if got := Clashes(tt.known); len(got) != tt.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	old := []Logged{reading(100, "2026-01-01"), reading(50, "2026-01-02"), reading(300, "2026-01-09")}
	if err := NewClash(old, old); err != nil {
		t.Errorf("an old mistake must not stand in the way: %v", err)
	}
	if err := NewClash(old, append(old[:0:0], old[0], old[2])); err != nil {
		t.Errorf("removing one is always fine: %v", err)
	}
	wrong := reading(200, "2026-01-10")
	wrong.Record = "service 9" // not saved yet, so its number means nothing
	err := NewClash(old, append(old[:3:3], wrong))
	if err == nil || !strings.Contains(err.Error(), "Road at 300.0 km on 2026-01-09 (saved odometer)") || strings.Contains(err.Error(), "service 9") {
		t.Errorf("lower than before: %v", err)
	}
}

// A later odometer that is lower proves that one of the two is wrong. What
// counts from it may then say due, but not that all is well.
func TestDoubt(t *testing.T) {
	known := []Logged{reading(4000, "2026-01-01"), reading(410, "2026-01-09"), {Bike: "Gravel", Km: 9, On: d("2026-01-09")}}
	if c := Doubt("Road", known); c == nil || c.Before.Km != 4000 || c.After.Km != 410 {
		t.Errorf("got %v", c)
	}
	if c := Doubt("Gravel", known); c != nil {
		t.Errorf("got %v", c)
	}
	if c := Doubt("Road", append(known, reading(4200, "2026-01-10"))); c != nil {
		t.Errorf("an old mistake that no longer matters: %v", c)
	}
	for status, want := range map[Status]Status{OK: NeedsReading, Due: Due, Soon: Soon} {
		if got := (Result{Status: status}).WithDoubts([]string{"x"}); got.Status != want || (len(got.Missing) == 1) != (status == OK) {
			t.Errorf("%s: %+v", status, got)
		}
	}
	if got := (Result{Status: OK}).WithDoubts(nil); got.Status != OK {
		t.Errorf("no doubt: %+v", got)
	}
}

func TestReadingValidate(t *testing.T) {
	for _, km := range []float64{-1, 5e6, math.NaN()} {
		if (Logged{Km: km}).Validate() == nil {
			t.Errorf("%v km accepted", km)
		}
	}
}

func TestOldReadings(t *testing.T) {
	today := day("2026-01-10")
	for name, tt := range map[string]struct {
		status Status
		on     string
		want   Status
	}{
		"due stays due":           {Due, "2025-01-01", Due},
		"soon stays soon":         {Soon, "2025-01-01", Soon},
		"ok yesterday is ok":      {OK, "2026-01-09", OK},
		"ok days ago needs a new": {OK, "2026-01-08", NeedsReading},
	} {
		got := Result{Status: tt.status}.WithOld([]Logged{{Bike: "Road", Km: 100, On: d(tt.on)}}, today)
		if got.Status != tt.want || (len(got.Missing) == 1) != (tt.want == NeedsReading) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := (Result{Status: OK}).WithOld([]Logged{{Bike: "Road"}}, today); got.Status != NeedsReading {
		t.Errorf("unknown date: %+v", got)
	}
}

func TestClashesWith(t *testing.T) {
	old := []Logged{reading(100, "2026-01-01"), reading(50, "2026-01-02"), reading(300, "2026-01-09")}
	if got := ClashesWith([]Logged{reading(300, "2026-01-09")}, old); len(got) != 0 {
		t.Errorf("an old mistake is no news: %v", got)
	}
	if got := ClashesWith([]Logged{reading(50, "2026-01-02")}, old); len(got) != 1 {
		t.Errorf("got %v", got)
	}
}
