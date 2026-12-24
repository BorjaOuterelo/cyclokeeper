package maintenance

import (
	"strings"
	"testing"
	"time"
)

func measured(what string, value float64, unit, on string) Measured {
	return Measured{Measurement: Measurement{What: what, Value: value, Unit: unit}, Bike: "Road", On: day(on)}
}

func TestLimitMakesAJobDue(t *testing.T) {
	wear := Job{Bike: "Road", Name: "Check chain wear", EveryDays: 90, Measure: "chain wear", AtMost: p(0.5), LimitUnit: "%", FiguresFrom: "Acme"}
	pads := Job{Bike: "Road", Name: "Pads", EveryDays: 90, Measure: "rear pad", AtLeast: p(1), LimitUnit: "mm"}
	tyre := Job{Bike: "Road", Name: "Pump", EveryDays: 90, Measure: "front pressure", AtLeast: p(4.5), AtMost: p(5.5), LimitUnit: "bar"}
	fine := Result{Status: OK}
	for name, tt := range map[string]struct {
		job  Job
		m    *Measured
		last string
		want Status
	}{
		"never measured":         {wear, nil, "2026-04-01", OK},
		"below":                  {wear, new(measured("chain wear", 0.3, "%", "2026-04-01")), "2026-04-01", OK},
		"nearly":                 {wear, new(measured("chain wear", 0.45, "%", "2026-04-01")), "2026-04-01", Soon},
		"at the limit":           {wear, new(measured("chain wear", 0.5, "%", "2026-04-01")), "2026-04-01", Due},
		"never logged, but worn": {wear, new(measured("chain wear", 0.6, "%", "2026-04-01")), "", Due},
		"done since":             {wear, new(measured("chain wear", 0.6, "%", "2026-04-01")), "2026-04-02", NeedsReading},
		"other unit":             {wear, new(measured("chain wear", 0.6, "mm", "2026-04-01")), "2026-04-01", NeedsReading},
		"thick pads":             {pads, new(measured("rear pad", 2, "MM ", "2026-04-01")), "2026-04-01", OK},
		"thin soon":              {pads, new(measured("rear pad", 1.1, "mm", "2026-04-01")), "2026-04-01", Soon},
		"too thin":               {pads, new(measured("rear pad", 0.9, "mm", "2026-04-01")), "2026-04-01", Due},
		"in the range":           {tyre, new(measured("front pressure", 5, "bar", "2026-04-01")), "2026-04-01", OK},
		"below the range":        {tyre, new(measured("front pressure", 4, "bar", "2026-04-01")), "2026-04-01", Due},
	} {
		var last *time.Time
		if tt.last != "" {
			last = d(tt.last)
		}
		if got := fine.WithLimit(tt.job, tt.m, last); got.Status != tt.want {
			t.Errorf("%s: %+v, want %s", name, got, tt.want)
		}
	}
	got := fine.WithLimit(wear, new(measured("chain wear", 0.6, "%", "2026-04-01")), nil)
	if want := "chain wear 0.6 % on 2026-04-01, limit at most 0.5 % (Acme)"; len(got.Usage) != 1 || got.Usage[0] != want {
		t.Errorf("usage = %q", got.Usage)
	}
	if got := (Result{Status: Due, Usage: []string{"100 of 90 days"}}).WithLimit(wear, new(measured("chain wear", 0.1, "%", "2026-04-01")), nil); got.Status != Due || len(got.Usage) != 2 {
		t.Errorf("the interval counts too: %+v", got)
	}
}

func TestLatestMeasurement(t *testing.T) {
	seven, eight := int64(7), int64(8)
	on := func(m Measured, part *int64) *Measured { m.PartID = part; return &m }
	all := []Measured{
		*on(measured("Chain wear", 0.6, "%", "2026-01-01"), &seven), *on(measured("chain wear", 0.2, "%", "2026-03-01"), &eight),
		measured("chain wear", 0.3, "%", "2026-04-01"), measured("chain wear", 0.1, "%", "2026-04-01"), measured("rear pad", 2, "mm", "2026-04-02"),
	}
	job := Job{Bike: "Road", Measure: "chain wear", AtMost: p(0.5), LimitUnit: "%"}
	new8 := Part{ID: 8, Uses: []Use{{Bike: "Road", FittedOn: d("2026-02-01"), FittedKm: p(1)}}}
	new9 := Part{ID: 9, Uses: []Use{{Bike: "Road", FittedOn: d("2026-04-15"), FittedKm: p(1)}}}
	old7 := Part{ID: 7}
	for name, tt := range map[string]struct {
		part *Part
		want float64
	}{"the bike, the worst of that day": {nil, 0.3}, "measured without naming the part": {&new8, 0.3}, "a part of its own": {&old7, 0.6}, "a part fitted since": {&new9, 0}} {
		got := 0.0
		if m := Latest(all, job, tt.part); m != nil {
			got = m.Value
		}
		if got != tt.want {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
	if job.Worn(&all[0]) == "" || job.Worn(&all[1]) != "" || job.Worn(nil) != "" {
		t.Error("worn or not")
	}
}

func TestLimitNeedsAMeasureAndAnInterval(t *testing.T) {
	ok := Job{Name: "x", EveryKm: 500, Measure: "wear", AtMost: p(1)}
	if err := ok.Validate(); err != nil {
		t.Error(err)
	}
	for name, change := range map[string]func(*Job){
		"no limit":    func(j *Job) { j.AtMost = nil },
		"no measure":  func(j *Job) { j.Measure = "" },
		"no interval": func(j *Job) { j.EveryKm = 0 },
		"empty range": func(j *Job) { j.AtLeast = p(1) },
	} {
		j := ok
		change(&j)
		if j.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMeasurementsInTheDiary(t *testing.T) {
	inService := measured("chain wear", 0.3, "%", "2026-04-01")
	inService.ServiceID = 4 // that service is in the diary already
	got := Diary("Road", nil, nil, nil, nil, []Measured{measured("sag", 25, "%", "2026-04-01"), measured("rebound", 8, "clicks", "2026-04-01"), inService})
	if len(got) != 1 || got[0].Kind != "measured" || !strings.Contains(got[0].Text, "sag 25 %; rebound 8 clicks") {
		t.Errorf("diary = %+v", got)
	}
}
