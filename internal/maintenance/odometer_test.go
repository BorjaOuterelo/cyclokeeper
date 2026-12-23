package maintenance

import (
	"math"
	"testing"
)

func TestLatestReadingWins(t *testing.T) {
	log := func(km float64, on string) Logged { return Logged{Bike: "Road", Km: km, On: d(on)} }
	for name, tt := range map[string]struct {
		readings []Logged
		want     string
	}{
		"further":                       {[]Logged{log(100, "2026-01-01"), log(150, "2026-01-09")}, "2026-01-09"},
		"rounded down since":            {[]Logged{log(100.3, "2026-01-01"), log(100.2, "2026-01-09")}, "2026-01-09"},
		"in any order":                  {[]Logged{log(100.2, "2026-01-09"), log(100.3, "2026-01-01")}, "2026-01-09"},
		"a wrong low one does not hide": {[]Logged{log(100, "2026-01-01"), log(50, "2026-01-09")}, "2026-01-01"},
	} {
		if got := LastLogged("road", tt.readings, nil, nil); got == nil || got.On.Format(DateLayout) != tt.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestReadingsMustGoUp(t *testing.T) {
	up := []Logged{{Km: 100, On: d("2026-01-01")}, {Km: 99.5, On: d("2026-01-02")}, {Km: 200, On: d("2026-01-03")}}
	if err := CheckOrder(up); err != nil {
		t.Error(err)
	}
	if CheckOrder(append(up, Logged{Km: 150, On: d("2026-01-04")})) == nil {
		t.Error("a lower reading accepted")
	}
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
