package maintenance

import "testing"

func TestVisitCheck(t *testing.T) {
	wax := []Work{{Job: "wax"}}
	for name, v := range map[string]Visit{
		"nothing done":      {},
		"no job or title":   {Work: []Work{{Note: "hm"}}},
		"both":              {Work: []Work{{Job: "wax", Title: "wax"}}},
		"one-off top-up":    {Work: []Work{{Title: "wax", TopUp: true}}},
		"unnamed reading":   {Work: []Work{{Job: "wax", Measurements: []Measurement{{Value: 1}}}}},
		"negative cost":     {Work: wax, Cost: p(-1)},
		"cost does not add": {Work: wax, Cost: p(50), LabourCost: p(20), PartsCost: p(10)},
		"negative parts":    {Work: wax, PartsCost: p(-1)},
		"negative odometer": {Work: wax, OdometerKm: p(-1)},
	} {
		if v.Check() == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	v := Visit{Work: wax, LabourCost: p(20), PartsCost: p(10.5)}
	if err := v.Check(); err != nil || *v.Cost != 30.5 {
		t.Errorf("cost = %v, %v; want 30.5", v.Cost, err)
	}
}

func TestRepeats(t *testing.T) {
	id := func(n int64) *int64 { return &n }
	first := Visit{ID: 1, Bike: "Road", DoneOn: day("2026-01-01"), Work: []Work{{Job: "Wax", PartID: id(3), Part: "Chain #3"}, {Title: "True wheel"}}}
	for name, tt := range map[string]struct {
		again Visit
		want  int
	}{
		"same job and part": {Visit{ID: 2, Bike: "Road", DoneOn: day("2026-01-01"), Work: []Work{{Job: "Wax", PartID: id(3)}}}, 1},
		"same title":        {Visit{ID: 2, Bike: "Road", DoneOn: day("2026-01-01"), Work: []Work{{Title: "true wheel "}}}, 1},
		"another chain":     {Visit{ID: 2, Bike: "Road", DoneOn: day("2026-01-01"), Work: []Work{{Job: "Wax", PartID: id(4)}}}, 0},
		"a top-up":          {Visit{ID: 2, Bike: "Road", DoneOn: day("2026-01-01"), Work: []Work{{Job: "Wax", PartID: id(3), TopUp: true}}}, 0},
		"another day":       {Visit{ID: 2, Bike: "Road", DoneOn: day("2026-01-02"), Work: []Work{{Job: "Wax", PartID: id(3)}}}, 0},
		"another bike":      {Visit{ID: 2, Bike: "Gravel", DoneOn: day("2026-01-01"), Work: []Work{{Job: "Wax", PartID: id(3)}}}, 0},
		"itself":            {first, 0},
	} {
		if got := tt.again.Repeats([]Visit{first, tt.again}); len(got) != tt.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
