package maintenance

import (
	"strings"
	"testing"
)

func TestSameKind(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"Front Tire", "Rear Tire", true}, {"Rear Brake Pads", "Front Brake Pads", true}, {"Front Tire", "Front Tire", true}, {"Chain", "Chain", true},
		{"Front Shifter Cable", "Rear Shifter Cable", true}, {"Front Brake", "Rear Brake Pads", false},
		{"Front Wheel", "Rear Wheel", false}, {"Front Derailleur", "Rear Derailleur", false}, {"Front Light", "Rear Light", false}, {"Other", "Chain", false},
	} {
		if got := SameKind(tt.a, tt.b); got != tt.want {
			t.Errorf("%s and %s: %v", tt.a, tt.b, got)
		}
	}
}

// moved is a tyre that went from the front to the rear on 1 March.
func moved() Part {
	return Part{ID: 1, Type: "Rear Tire", Uses: []Use{
		{Bike: "Road", Type: "Front Tire", FittedOn: d("2026-01-01"), RemovedOn: d("2026-03-01"), DistanceKm: p(2000), Reason: "swapped"},
		{Bike: "Road", Type: "Rear Tire", FittedOn: d("2026-03-01"), FittedKm: p(2000)},
	}}
}

func TestOverlapsGoByTheEndAtThatTime(t *testing.T) {
	front := Part{ID: 2, Type: "Front Tire", Uses: []Use{{Bike: "Road", FittedOn: d("2026-03-01"), FittedKm: p(2000)}}}
	if got := Overlaps([]Part{moved(), front}); len(got) != 0 {
		t.Errorf("one after the other: %v", got)
	}
	front.Uses[0].FittedOn = d("2026-02-01")
	if got := Overlaps([]Part{moved(), front}); len(got) != 1 {
		t.Errorf("both in front in February: %v", got)
	}
	both := moved()
	both.Uses[1].FittedOn = d("2026-02-01")
	if got := Overlaps([]Part{both}); len(got) != 1 {
		t.Errorf("at both ends in February: %v", got)
	}
}

func TestDiaryShowsAMoveToTheOtherEnd(t *testing.T) {
	got := Diary("Road", nil, []Part{moved()}, nil, nil, nil)
	if len(got) != 2 || got[0].Text != "Off: Front Tire #1 after 2000 km, swapped. On: Rear Tire #1" || !strings.Contains(got[1].Text, "On: Front Tire #1") {
		t.Errorf("diary = %+v", got)
	}
}

func TestLivesOfAPartThatWasAtBothEnds(t *testing.T) {
	worn := func(id int64, uses ...string) Part {
		out := Part{ID: id, Retired: true, Type: uses[len(uses)-1]}
		for _, u := range uses {
			out.Uses = append(out.Uses, Use{Bike: "Road", Type: u, DistanceKm: p(1000), Reason: "worn"})
		}
		return out
	}
	got := map[string]float64{}
	for _, l := range Lives([]Part{worn(1, "Front Tire"), worn(2, "Rear Tire"), worn(3, "Front Tire", "Rear Tire")}) {
		got[l.Type] = l.AverageKm
	}
	if len(got) != 3 || got["Front Tire"] != 1000 || got["Rear Tire"] != 1000 || got["Tire, at both ends"] != 2000 {
		t.Errorf("lives = %v", got)
	}
}
