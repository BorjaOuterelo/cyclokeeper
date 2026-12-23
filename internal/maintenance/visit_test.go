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
