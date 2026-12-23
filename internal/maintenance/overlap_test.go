package maintenance

import (
	"slices"
	"testing"
)

func TestOverlaps(t *testing.T) {
	one := Part{ID: 1, Type: "Chain", Uses: []Use{{Bike: "Road", FittedOn: d("2026-01-01"), RemovedOn: d("2026-02-06"), DistanceKm: p(500)}}}
	two := func(u Use) Part { return Part{ID: 2, Type: "Chain", Uses: []Use{u}} }
	for name, tt := range map[string]struct {
		b    Part
		want string
	}{
		"same day swap":  {two(Use{Bike: "Road", FittedOn: d("2026-02-06"), FittedKm: p(1)}), ""},
		"other bike":     {two(Use{Bike: "MTB", FittedOn: d("2026-02-01"), FittedKm: p(1)}), ""},
		"other type":     {Part{ID: 2, Type: "Cassette", Uses: []Use{{Bike: "Road", FittedOn: d("2026-01-01"), FittedKm: p(1)}}}, ""},
		"date not known": {two(Use{Bike: "Road", RemovedOn: d("2026-02-01"), DistanceKm: p(1)}), ""},
		"still on": {two(Use{Bike: "Road", FittedOn: d("2026-02-01"), FittedKm: p(1)}),
			"Chain #1 and Chain #2 were both on Road from 2026-02-01 to 2026-02-06, so those km are counted twice"},
		"inside": {two(Use{Bike: "Road", FittedOn: d("2026-01-10"), RemovedOn: d("2026-01-12"), DistanceKm: p(1)}),
			"Chain #1 and Chain #2 were both on Road from 2026-01-10 to 2026-01-12, so those km are counted twice"},
	} {
		for _, order := range [][]Part{{one, tt.b}, {tt.b, one}} {
			got := Overlaps(order)
			if (len(got) > 0) != (tt.want != "") {
				t.Errorf("%s: got %v", name, got)
			} else if len(got) > 0 && order[0].ID == 1 && got[0].String() != tt.want {
				t.Errorf("%s: got %q", name, got[0])
			}
		}
	}
	both := two(Use{Bike: "Road", FittedOn: d("2026-01-10"), FittedKm: p(1)})
	both.Uses = append(both.Uses, both.Uses[0])
	if got := Overlaps([]Part{both}); len(got) != 1 || got[0].String() != "Chain #2 is on Road twice from 2026-01-10 to now, so those km are counted twice" {
		t.Errorf("same part: %v", got)
	}
}

func TestLasted(t *testing.T) {
	at := func(km ...float64) (out []PartService) {
		for _, v := range km {
			out = append(out, PartService{PartKm: v})
		}
		return out
	}
	if got := Lasted(at(0, 310, 600)); !slices.Equal(got, []float64{310, 290}) {
		t.Errorf("got %v", got)
	}
	if got := Lasted(at(600, 0, 310)); !slices.Equal(got, []float64{310, 290}) {
		t.Errorf("out of order: %v", got)
	}
	if got := Lasted(at(5)); len(got) != 0 {
		t.Errorf("one service: %v", got)
	}
}

func TestReadingsMayDifferByRounding(t *testing.T) {
	c := chain() // refitted at 1000 km, with 200 km before
	if km, err := c.Km(Odometers{"road": 999.4}); err != nil || km != 200 {
		t.Errorf("km = %v, %v; want 200", km, err)
	}
	wax := Job{Bike: "Road", Name: "wax", EveryKm: 300}
	last := &Service{DoneOn: day("2026-01-01"), OdometerKm: p(3518.4)}
	if r := Evaluate(wax, last, Reading{OdometerKm: p(3518)}, day("2026-01-01")); r.Status != OK || r.Usage[0] != "0 of 300 km" {
		t.Errorf("rounded down: %+v", r)
	}
	if r := Evaluate(wax, last, Reading{OdometerKm: p(3517)}, day("2026-01-01")); r.Status != NeedsReading {
		t.Errorf("really lower: %+v", r)
	}
}
