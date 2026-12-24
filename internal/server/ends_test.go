package server

import (
	"strings"
	"testing"
)

func TestTyresMoveBetweenFrontAndRear(t *testing.T) {
	srv, _ := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Front Tire", "odometer_km": 0, "date": "2026-01-01"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Rear Tire", "odometer_km": 0, "date": "2026-01-01"}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Rear sealant", "every_days": 90, "part_type": "Rear Tire"}, nil)
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 1000}}}, nil)

	var out fitPartOut
	c.must("fit_part", obj{"bike": "Road", "part_id": 1, "type": "Rear Tire", "odometer_km": 1000, "keep_previous": true}, &out)
	if out.Fitted.Type != "Rear Tire" || out.Fitted.Uses[0].As != "Front Tire" || out.Fitted.Uses[1].As != "" || out.Replaced.ID != 2 {
		t.Errorf("fitted = %+v", out)
	}
	var due listDueOut
	c.must("list_due", obj{}, &due)
	if j := jobNamed(t, due.Jobs, "Rear sealant"); !strings.HasPrefix(j.Part, "Rear Tire #1") || len(j.Spares) != 1 {
		t.Errorf("due = %+v", j)
	}
	c.must("fit_part", obj{"bike": "Road", "part_id": 2, "type": "Front Tire", "odometer_km": 1000}, nil)
	var h historyOut
	c.must("get_history", obj{"job": "tyres"}, &h)
	var got []string
	for _, p := range h.PartChanges {
		got = append(got, p.Type+" "+p.Part)
	}
	if text := strings.Join(got, ", "); len(got) != 4 || strings.Count(text, "Front Tire Front Tire #1") != 1 || strings.Count(text, "Rear Tire Rear Tire #1") != 1 {
		t.Errorf("history = %v", got)
	}
	h = historyOut{}
	c.must("get_history", obj{"job": "front tyre"}, &h)
	if len(h.PartChanges) != 2 || h.PartChanges[0].PartID != 2 || h.PartChanges[1].PartID != 1 || h.PartChanges[1].Type != "Front Tire" {
		t.Errorf("what was in front = %+v", h.PartChanges)
	}
	c.must("correct_use", obj{"part_id": 1, "use_id": 1, "type": "Rear Tire"}, nil)
}
