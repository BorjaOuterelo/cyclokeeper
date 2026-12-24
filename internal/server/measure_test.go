package server

import (
	"strings"
	"testing"
)

func TestMeasurementMakesAJobDue(t *testing.T) {
	srv, now := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 0, "date": "2026-01-01"}, nil)
	var job savedJobOut
	c.must("save_job", obj{"bike": "Road", "job": "Check chain wear", "every_km": 5000, "part_type": "Chain", "measure": "chain wear", "at_most": 0.5, "limit_unit": "%", "figures_from": "Acme"}, &job)
	if job.Measure != "chain wear" || *job.AtMost != 0.5 || job.FiguresFrom != "Acme" {
		t.Errorf("job = %+v", job)
	}
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 1000}}}, nil)

	var saved saveMeasurementsOut
	c.must("save_measurements", obj{"bike": "Road", "date": "2026-04-30", "measurements": []obj{{"what": "chain wear", "value": 0.3, "unit": "%"}}}, &saved)
	if len(saved.Saved) != 1 || saved.Saved[0].Part != "Chain #1" || len(saved.Due) != 1 || saved.Due[0].Status != "ok" {
		t.Errorf("saved = %+v", saved)
	}
	saved = saveMeasurementsOut{}
	c.must("save_measurements", obj{"bike": "Road", "measurements": []obj{{"what": "chain wear", "value": 0.6, "unit": "%"}, {"what": "wear", "value": 0.6}}}, &saved)
	if d := saved.Due[0]; d.Status != "due" || !strings.Contains(strings.Join(d.Usage, "; "), "0.6 %") || d.Next != "" || len(saved.Similar) != 1 || saved.Similar[0] != "chain wear" {
		t.Errorf("worn = %+v", saved)
	}
	var h historyOut
	c.must("get_history", obj{"job": "chain wear"}, &h)
	if len(h.Measurements) != 2 || h.Measurements[0].Value != 0.6 || h.Measurements[1].Value != 0.3 {
		t.Errorf("history = %+v", h)
	}
	var bike showBikeOut
	c.must("show_bike", obj{"bike": "Road"}, &bike)
	if len(bike.Measurements) != 2 || bike.Measurements[0].Date != "2026-05-01" || bike.Diary[0].Kind != "measured" {
		t.Errorf("bike = %+v, %+v", bike.Measurements, bike.Diary)
	}

	// A new chain is not worn, and the old one is no spare.
	*now = now.AddDate(0, 0, 1)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 1000, "keep_previous": true}, nil)
	var due listDueOut
	c.must("list_due", obj{"odometers": []obj{{"bike": "Road", "km": 1000}}}, &due)
	if j := jobNamed(t, due.Jobs, "Check chain wear"); j.Status != "ok" || len(j.Spares) != 1 || !strings.Contains(j.Spares[0], "not ready: chain wear 0.6 %") {
		t.Errorf("after the swap = %+v", j)
	}

	c.must("save_measurements", obj{"part_id": 1, "date": "2026-05-01", "measurements": []obj{{"what": "chain wear"}}, "remove": true}, nil)
	c.refused("save_measurements", obj{"bike": "Road", "measurements": []obj{{"what": "sag"}}}, "value")
	c.refused("save_job", obj{"bike": "Road", "job": "x", "measure": "sag", "at_most": 30}, "interval")
	c.refused("save_job", obj{"bike": "Road", "job": "x", "every_days": 30, "at_most": 30}, "measure")
}
