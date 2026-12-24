package maintenance

import (
	"slices"
	"strings"
	"testing"
)

func TestPartTypeNames(t *testing.T) {
	for in, want := range map[string]string{
		"chain": "Chain", "rear tyre": "Rear Tire", "Front Shock": "Fork", "suspension fork": "Fork", "Dropper post": "Seatpost",
		"mudguards": "Fenders", "handlebar tape": "Bar Tape", "Head unit": "Bike Computer", "pulley wheels": "Jockey Wheels",
		"rear brake disc": "Rear Brake Rotor", "rear mech": "Rear Derailleur", "other": "Other", "front disc": "Front Brake Rotor",
	} {
		if got, err := ParsePartType(in); err != nil || got != want {
			t.Errorf("%s: %q, %v; want %s", in, got, err, want)
		}
	}
	if _, err := ParsePartType("Bell"); err == nil || !strings.Contains(err.Error(), "Other") {
		t.Errorf("a way out: %v", err)
	}
	if !slices.IsSorted(PartTypes[:len(PartTypes)-1]) {
		t.Error("the list is shown to people, so keep it sorted, with Other last")
	}
}

func TestOtherPartsAreToldApartByName(t *testing.T) {
	bell, light := Part{ID: 1, Type: Other, Name: "Bell"}, Part{ID: 2, Type: Other, Name: "Child seat"}
	if bell.Slot() == light.Slot() || bell.Slot() != (Part{Type: Other, Name: " bell"}).Slot() {
		t.Error("the name says what it is")
	}
	if (Part{Type: "Chain", Name: "A"}).Slot() != (Part{Type: "Chain", Name: "B"}).Slot() {
		t.Error("a bike has one chain, whatever its name")
	}
	if (Part{Type: Other}).Validate() == nil || bell.Validate() != nil {
		t.Error("it needs a name")
	}
	on := []Use{{Bike: "Road", FittedOn: d("2026-01-01"), FittedKm: p(1)}}
	bell.Uses, light.Uses = on, on
	if got := Overlaps([]Part{bell, light}); len(got) != 0 {
		t.Errorf("a bell and a child seat overlap: %+v", got)
	}
}

func TestPartsLike(t *testing.T) {
	parts := []Part{{ID: 1, Type: "Front Tire"}, {ID: 2, Type: "Chain"}, {ID: 3, Type: Other, Name: "Child seat"}, {ID: 4, Type: "Rear Tire"}}
	for in, want := range map[string]int{"tyres": 2, "chain": 1, "child seats": 1, "cassette": 0} {
		if got, err := PartsLike(parts, in); err != nil || len(got) != want {
			t.Errorf("%s: %+v, %v", in, got, err)
		}
	}
	if _, err := PartsLike(parts, "wings"); err == nil {
		t.Error("nothing is called wings")
	}
}

func TestNewSpare(t *testing.T) {
	today := day("2026-05-01")
	c := Part{ID: 5, Type: "Chain"}
	if got := Spare(Job{Name: "Wax", EveryKm: 300}, c, nil, today); got != `Chain #5 is on the shelf, new; "Wax" was never logged on it` {
		t.Errorf("new chain: %q", got)
	}
	if got := Spare(Job{Name: "Wax", EveryKm: 300}, c, &PartService{DoneOn: day("2026-04-01")}, today); got != "Chain #5 is on the shelf, ready to fit" {
		t.Errorf("waxed: %q", got)
	}
	used := Part{ID: 6, Type: "Chain", Uses: []Use{{Bike: "Road", DistanceKm: p(1200)}}}
	for want, part := range map[string]Part{"Chain #5 is on the shelf, new": c, "Chain #6 is on the shelf, with 1200 km": used} {
		if got := part.OnShelf(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	for name, tt := range map[string]struct {
		p    Part
		want bool
	}{
		"used here":         {used, true},
		"used elsewhere":    {Part{Uses: []Use{{Bike: "Gravel", DistanceKm: p(1)}}}, false},
		"new, for any bike": {c, true},
		"new, for this one": {Part{ForBike: "Road"}, true},
		"new, for another":  {Part{ForBike: "Gravel"}, false},
		"retired":           {Part{ForBike: "Road", Retired: true}, false},
		"on the bike":       {Part{Uses: []Use{{Bike: "Road", FittedKm: p(1)}}}, false},
	} {
		if got := tt.p.SpareFor("Road"); got != tt.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
