package maintenance

import (
	"strings"
	"testing"
)

func TestTodoStatus(t *testing.T) {
	today := day("2026-05-01")
	for name, tt := range map[string]struct {
		todo Todo
		km   *float64
		want Status
	}{
		"some day":          {Todo{}, nil, OK},
		"day reached":       {Todo{DueOn: d("2026-05-01")}, nil, Due},
		"next week":         {Todo{DueOn: d("2026-05-08")}, nil, Soon},
		"next month":        {Todo{DueOn: d("2026-06-01")}, nil, OK},
		"km reached":        {Todo{Bike: "Road", DueKm: p(1000)}, p(1000), Due},
		"nearly":            {Todo{Bike: "Road", DueKm: p(1000)}, p(950), Soon},
		"far":               {Todo{Bike: "Road", DueKm: p(1000)}, p(500), OK},
		"km unknown":        {Todo{Bike: "Road", DueKm: p(1000)}, nil, NeedsReading},
		"whichever first":   {Todo{Bike: "Road", DueKm: p(1000), DueOn: d("2026-04-01")}, p(500), Due},
		"due, and no km":    {Todo{Bike: "Road", DueKm: p(1000), DueOn: d("2026-04-01")}, nil, Due},
		"soon, and far off": {Todo{Bike: "Road", DueKm: p(1000), DueOn: d("2026-05-03")}, p(500), Soon},
	} {
		if got := tt.todo.Evaluate(tt.km, today); got.Status != tt.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for name, bad := range map[string]Todo{
		"nothing to do": {Bike: "Road", What: " "}, "km of which bike": {What: "x", DueKm: p(5)}, "below zero": {Bike: "Road", What: "x", DueKm: p(-5)},
	} {
		if bad.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := (Todo{What: "New helmet", Buy: true}).Validate(); err != nil {
		t.Error(err)
	}
}

func TestTodosDoneBy(t *testing.T) {
	five := int64(5)
	todos := []Todo{
		{ID: 1, Bike: "Road", What: "Replace the cassette with the next chain"}, {ID: 2, Bike: "Road", What: "Buy brake pads", Buy: true},
		{ID: 3, Bike: "MTB", What: "New cassette"}, {ID: 4, What: "Bleed the brakes"}, {ID: 5, Bike: "Road", What: "Look at this one", PartID: &five},
		{ID: 6, Bike: "Road", What: "True the rear wheel", DoneOn: d("2026-01-01")},
	}
	for _, tt := range []struct {
		done string
		part int64
		want string
	}{{"Cassette", 0, "1"}, {"Rear Brake Pads", 0, "2"}, {"Bleed rear brake", 0, "4"}, {"Wash", 5, "5"}, {"True rear wheel", 0, ""}, {"Wax chain", 0, ""}} {
		var got []string
		for _, x := range TodosDoneBy(todos, "Road", tt.part, tt.done) {
			got = append(got, string(rune('0'+x.ID)))
		}
		if strings.Join(got, "") != tt.want {
			t.Errorf("%s: %v, want %s", tt.done, got, tt.want)
		}
	}
}

func TestEntries(t *testing.T) {
	entries := []Entry{
		{ID: 1, Bike: "Road", On: day("2026-02-01"), Kind: "crash", What: "Slid on ice", OdometerKm: p(500)},
		{ID: 2, On: day("2026-03-01"), Kind: "purchase", What: "Helmet", Cost: p(80)},
	}
	got := Diary("Road", nil, nil, nil, entries, nil)
	if len(got) != 1 || got[0].Kind != "crash" || got[0].Text != "Slid on ice" || *got[0].Km != 500 || got[0].EntryID != 1 {
		t.Errorf("diary = %+v", got)
	}
	if k := Known(nil, nil, nil, nil, entries); len(k) != 1 || k[0].Record != "diary entry 1" {
		t.Errorf("odometers = %+v", k)
	}
	if y := Spending(Expenses(nil, nil, nil, entries)); len(y) != 1 || y[0].Other != 80 || y[0].Total() != 80 {
		t.Errorf("spending = %+v", y)
	}
	price := []Part{{ID: 7, Type: "Chain", Price: p(30)}}
	seven := int64(7)
	if (Entry{Kind: "purchase", What: "Receipt", PartID: &seven, Cost: p(30)}).Doubt(price) == "" || (Entry{PartID: &seven}).Doubt(price) != "" {
		t.Error("the price of the chain counts twice")
	}
	for name, bad := range map[string]Entry{
		"empty": {Kind: "note"}, "kind": {Kind: "party", What: "x"}, "whose km": {Kind: "note", What: "x", OdometerKm: p(5)},
		"negative": {Kind: "note", What: "x", Cost: p(-5)},
	} {
		if bad.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
