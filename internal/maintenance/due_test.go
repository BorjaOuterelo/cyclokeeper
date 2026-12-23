package maintenance

import (
	"math"
	"testing"
	"time"
)

func p(v float64) *float64 { return &v }

func day(s string) time.Time {
	t, err := time.Parse(DateLayout, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestEvaluate(t *testing.T) {
	wax := Job{Bike: "Road", Name: "wax", EveryKm: 300}
	fork := Job{Bike: "MTB", Name: "fork", EveryHours: 50}
	sealant := Job{Bike: "MTB", Name: "sealant", EveryDays: 90}
	either := Job{Bike: "Road", Name: "check", EveryKm: 1000, EveryDays: 30}
	bottle := Job{Bike: "Road", Name: "wax", EveryKm: 300, TopUpKm: 100}
	fromNew := Job{Bike: "MTB", Name: "fork", EveryHours: 50, StartOn: d("2024-01-01")}
	at1000 := &Service{DoneOn: day("2026-01-01"), OdometerKm: p(1000)}

	tests := []struct {
		name    string
		job     Job
		last    *Service
		reading Reading
		today   string
		want    Status
		missing int
	}{
		{"never logged", wax, nil, Reading{OdometerKm: p(1000)}, "2026-01-02", NeverLogged, 1},
		{"km ok", wax, at1000, Reading{OdometerKm: p(1269)}, "2026-01-02", OK, 0},
		{"km soon at 90%", wax, at1000, Reading{OdometerKm: p(1270)}, "2026-01-02", Soon, 0},
		{"km due at limit", wax, at1000, Reading{OdometerKm: p(1300)}, "2026-01-02", Due, 0},
		{"km unknown", wax, at1000, Reading{}, "2026-01-02", NeedsReading, 1},
		{"odometer went backwards", wax, at1000, Reading{OdometerKm: p(900)}, "2026-01-02", NeedsReading, 1},
		{"no odometer at last service", wax, &Service{DoneOn: day("2026-01-01")}, Reading{OdometerKm: p(1300)}, "2026-01-02", NeedsReading, 1},
		{"hours due", fork, at1000, Reading{Hours: p(50)}, "2026-01-02", Due, 0},
		{"hours unknown", fork, at1000, Reading{OdometerKm: p(1300)}, "2026-01-02", NeedsReading, 1},
		{"days ok", sealant, at1000, Reading{}, "2026-03-24", OK, 0},
		{"days soon in last week", sealant, at1000, Reading{}, "2026-03-25", Soon, 0},
		{"days due across clock change", sealant, at1000, Reading{}, "2026-04-01", Due, 0},
		{"whichever first: days", either, at1000, Reading{OdometerKm: p(1001)}, "2026-01-31", Due, 0},
		{"whichever first: km", either, at1000, Reading{OdometerKm: p(2000)}, "2026-01-02", Due, 0},
		{"due wins over a missing reading", either, at1000, Reading{}, "2026-01-31", Due, 1},
		{"early top-up changes nothing", bottle, at1000, Reading{OdometerKm: p(1300), TopUpKm: p(1100)}, "2026-01-02", Due, 0},
		{"top-up buys km", bottle, at1000, Reading{OdometerKm: p(1340), TopUpKm: p(1290)}, "2026-01-02", OK, 0},
		{"top-up runs out", bottle, at1000, Reading{OdometerKm: p(1390), TopUpKm: p(1290)}, "2026-01-02", Due, 0},
		{"top-ups cannot go on for ever", bottle, at1000, Reading{OdometerKm: p(1600), TopUpKm: p(1590)}, "2026-01-02", Due, 0},
		{"never logged but counted from new", fromNew, nil, Reading{Hours: p(60)}, "2026-01-02", Due, 0},
		{"counted from new, hours unknown", fromNew, nil, Reading{}, "2026-01-02", NeedsReading, 1},
		{"daily job is not soon at once", Job{Name: "x", EveryDays: 3}, at1000, Reading{}, "2026-01-01", OK, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Evaluate(tt.job, tt.last, tt.reading, day(tt.today))
			if got.Status != tt.want {
				t.Errorf("status = %s, want %s (%+v)", got.Status, tt.want, got)
			}
			if len(got.Missing) != tt.missing {
				t.Errorf("missing = %q, want %d entries", got.Missing, tt.missing)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	bad := []Job{
		{Name: "no interval"},
		{Name: " ", EveryKm: 1},
		{Name: "negative", EveryKm: -1, EveryDays: 3},
		{Name: "nan", EveryHours: math.NaN()},
		{Name: "top-up without km", EveryDays: 30, TopUpKm: 100},
		{Name: "top-up longer than the job", EveryKm: 300, TopUpKm: 400},
		{Name: "start without date", EveryKm: 300, StartKm: p(0)},
		{Name: "start without km", EveryKm: 300, StartOn: d("2026-01-01")},
		{Name: "start on a part job", EveryKm: 300, PartType: "Chain", StartOn: d("2026-01-01"), StartKm: p(0)},
	}
	for _, j := range bad {
		if j.Validate() == nil {
			t.Errorf("%q: want an error", j.Name)
		}
	}
	if err := (Job{Name: "wax", EveryKm: 300}).Validate(); err != nil {
		t.Error(err)
	}
}
