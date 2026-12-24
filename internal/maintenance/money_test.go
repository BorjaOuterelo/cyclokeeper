package maintenance

import (
	"strings"
	"testing"
)

func TestExpensesCountEachAmountOnce(t *testing.T) {
	bill := int64(1)
	bikes := []Bike{{Name: "Road", BoughtOn: d("2025-03-01"), Price: p(2000), SoldOn: d("2026-04-01"), SoldPrice: p(900)}}
	visits := []Visit{
		{ID: 1, Bike: "Road", DoneOn: day("2026-01-10"), Cost: p(85.5), DoneBy: "Shop", Work: []Work{{Title: "Bleed"}}},
		{ID: 2, Bike: "Road", DoneOn: day("2026-02-10"), Work: []Work{{Title: "Wash"}}},
	}
	use := func(on string) []Use {
		u := Use{Bike: "Road", FittedKm: p(1)}
		if on != "" {
			u.FittedOn = d(on)
		}
		return []Use{u}
	}
	parts := []Part{
		{ID: 1, Type: "Chain", Price: p(30.1), BoughtOn: d("2025-12-20"), Uses: use("2026-01-15")},
		{ID: 2, Type: "Cassette", Price: p(60.2), Uses: use("2026-01-15")},
		{ID: 3, Type: "Rear Brake Pads", Price: p(20), BilledIn: &bill, Uses: use("2026-01-10")}, // on the bill
		{ID: 4, Type: "Rear Tire", Uses: use("2026-01-20")},                                      // nobody said
		{ID: 5, Type: "Saddle", Uses: use("2025-03-01")},                                         // came with the bike
		{ID: 6, Type: "Stem", Uses: use("")},                                                     // the same
		{ID: 7, Type: "Pedals", Price: p(50), Uses: use("")},                                     // when?
		{ID: 8, Type: "Chain", Price: p(35), BoughtOn: d("2026-03-03"), ForBike: "Road"},         // on the shelf
	}
	got := Spending(Expenses(bikes, visits, parts, nil))
	if len(got) != 3 {
		t.Fatalf("years = %+v", got)
	}
	if y := got[0]; y.Year != 2026 || y.Services != 85.5 || y.Parts != 95.2 || y.Total() != 180.7 || y.Bikes != 0 || y.Sales != 900 || y.NoPrice != 1 {
		t.Errorf("2026 = %+v, total %v", y, y.Total())
	}
	if y := got[1]; y.Year != 2025 || y.Parts != 30.1 || y.Bikes != 2000 || y.NoPrice != 0 {
		t.Errorf("2025 = %+v", y)
	}
	if y := got[2]; y.Year != 0 || y.Parts != 50 {
		t.Errorf("undated = %+v", y)
	}
	for _, e := range Expenses(bikes, visits, parts, nil) {
		if e.Bike != "Road" {
			t.Errorf("whose? %+v", e)
		}
	}
}

func TestSharedPartIsPaidForItsOwnBike(t *testing.T) {
	uses := []Use{{Bike: "Trainer", Borrowed: true, FittedOn: d("2026-01-15"), FittedKm: p(0)}, {Bike: "Road", FittedOn: d("2026-01-15"), FittedKm: p(1)}}
	got := Expenses(nil, nil, []Part{{ID: 1, Type: "Chain", Price: p(30), Uses: uses}}, nil)
	if len(got) != 1 || got[0].Bike != "Road" {
		t.Errorf("expenses = %+v", got)
	}
}

func TestBillDoubts(t *testing.T) {
	one, two := int64(1), int64(2)
	visits := []Visit{
		{ID: 1, Bike: "Road", DoneOn: day("2026-01-10"), Cost: p(85), PartsCost: p(25)},
		{ID: 2, Bike: "Road", DoneOn: day("2026-01-11"), LabourCost: p(60), Cost: p(60)},
	}
	part := func(id int64, price float64, billed *int64, on string) Part {
		return Part{ID: id, Type: "Chain", Price: p(price), BilledIn: billed, Uses: []Use{{Bike: "Road", FittedOn: d(on), FittedKm: p(1)}}}
	}
	for name, tt := range map[string]struct {
		parts []Part
		want  string
	}{
		"fits the bill":           {[]Part{part(1, 25, &one, "2026-01-10")}, ""},
		"more than the bill":      {[]Part{part(1, 20, &one, "2026-01-10"), part(2, 20, &one, "2026-01-10")}, "service 1 has 25.00 for parts, but the parts billed in it cost 40.00"},
		"perhaps on it":           {[]Part{part(1, 20, nil, "2026-01-10")}, "if its price is on the bill of service 1"},
		"that one is only labour": {[]Part{part(1, 20, nil, "2026-01-11")}, ""},
		"labour only":             {[]Part{part(1, 20, &two, "2026-01-11")}, "service 2 has 0.00 for parts"},
		"another day":             {[]Part{part(1, 20, nil, "2026-01-12")}, ""},
	} {
		got := strings.Join(BillDoubts(tt.parts[len(tt.parts)-1], tt.parts, visits), "; ")
		if (got == "") != (tt.want == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestWarrantiesEnding(t *testing.T) {
	today := day("2026-05-01")
	bikes := []Bike{{Name: "Road", WarrantyUntil: d("2026-05-20")}, {Name: "Sold", Retired: true, WarrantyUntil: d("2026-05-20")}}
	parts := []Part{{ID: 1, Type: "Fork", WarrantyUntil: d("2026-05-01")}, {ID: 2, Type: "Chain", WarrantyUntil: d("2026-04-30")},
		{ID: 3, Type: "Stem", WarrantyUntil: d("2026-07-01")}, {ID: 4, Type: "Saddle", Retired: true, WarrantyUntil: d("2026-05-02")}}
	got := WarrantiesEnding(bikes, parts, today)
	if len(got) != 2 || got[0] != "Fork #1: its warranty ends on 2026-05-01" || got[1] != "Road: its warranty ends on 2026-05-20" {
		t.Errorf("got %q", got)
	}
}

func TestHoursSince(t *testing.T) {
	h := func(bike, since, until string, hours float64) RideHours {
		return RideHours{Bike: bike, Since: day(since), Until: day(until), Hours: hours}
	}
	all := []RideHours{h("MTB", "2026-04-10", "2026-04-20", 5), h("MTB", "2026-03-01", "2026-04-10", 32), h("Road", "2026-04-20", "2026-04-30", 9),
		h("MTB", "2026-04-20", "2026-04-22", 1), h("MTB", "2026-04-20", "2026-04-25", 4), h("MTB", "2026-04-27", "2026-04-30", 7)}
	for since, want := range map[string]struct {
		hours float64
		until string
	}{
		"2026-03-01": {41, "2026-04-25"},
		"2026-04-20": {4, "2026-04-25"},
		"2026-04-05": {0, "2026-04-05"}, // within a stretch, so nobody knows
		"2026-05-01": {0, "2026-05-01"},
	} {
		if hours, until := HoursSince(all, "mtb", day(since)); hours != want.hours || !until.Equal(day(want.until)) {
			t.Errorf("since %s: %v h until %s", since, hours, until.Format(DateLayout))
		}
	}
}

func TestHoursUpToADay(t *testing.T) {
	today := day("2026-05-01")
	j := Job{Bike: "MTB", Name: "Fork", EveryHours: 50}
	last := &Service{DoneOn: day("2026-03-01")}
	for name, tt := range map[string]struct {
		hours  float64
		upTo   string
		want   Status
		missed string
	}{
		"all of them":    {30, "2026-05-01", OK, ""},
		"yesterday":      {30, "2026-04-30", OK, ""},
		"older":          {30, "2026-04-20", NeedsReading, "riding hours on MTB since 2026-04-20"},
		"older but due":  {51, "2026-04-20", Due, ""},
		"older but soon": {46, "2026-04-20", Soon, "riding hours on MTB since 2026-04-20"},
	} {
		got := Evaluate(j, last, Reading{Hours: &tt.hours, HoursUpTo: d(tt.upTo)}, today)
		if got.Status != tt.want || strings.Join(got.Missing, ";") != tt.missed {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
