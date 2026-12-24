package store

import (
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

func measure(t *testing.T, s *Store) []maintenance.Measured {
	t.Helper()
	got, err := s.Measurements(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestMeasurements(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	c, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 100})
	v := logged(t, s, visit("2026-02-01", p(500.0), maintenance.Work{Title: "Look", PartID: &c.ID, PartKm: p(400.0),
		Measurements: []maintenance.Measurement{{What: "chain wear", Value: 0.2, Unit: "%"}, {What: "note", Value: 1}}}))
	if len(v.Work[0].Measurements) != 2 || v.Work[0].Measurements[0].Unit != "%" {
		t.Fatalf("with a service: %+v", v.Work)
	}
	if _, err := s.UpdateVisit(ctx, v.ID, VisitChange{DoneOn: p(on("2026-02-03"))}); err != nil {
		t.Fatal(err)
	}
	if got := measure(t, s); len(got) != 2 || got[0].Bike != "Road" || got[0].Part != c.Label() || !got[0].On.Equal(on("2026-02-03")) || got[0].ServiceID != v.ID {
		t.Errorf("they move along with the service: %+v", got)
	}

	if _, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Check chain", EveryKm: p(500.0), PartType: p("Chain"),
		Measure: p("Chain wear"), AtMost: p(0.5), LimitUnit: p("%"), FiguresFrom: p("Acme")}); err != nil {
		t.Fatal(err)
	}
	jobs, _ := s.Jobs(ctx)
	if j := jobs[0]; j.Measure != "Chain wear" || *j.AtMost != 0.5 || j.AtLeast != nil || j.LimitUnit != "%" || j.FiguresFrom != "Acme" {
		t.Errorf("job = %+v", j)
	}
	set := func(c MeasureChange) []maintenance.Measured {
		t.Helper()
		out, err := s.SaveMeasurements(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	mar := on("2026-03-01")
	wear := []maintenance.Measurement{{What: "chain wear", Value: 0.4, Unit: "%"}, {What: "sag", Value: 25, Unit: "%"}}
	got := set(MeasureChange{Bike: "road", On: mar, List: wear})
	if len(got) != 2 || got[0].PartID == nil || *got[0].PartID != c.ID || got[1].PartID != nil || got[1].Bike != "Road" {
		t.Errorf("a job says which part it is about: %+v", got)
	}
	wear[0].Value = 0.5
	set(MeasureChange{Bike: "Road", On: mar, List: wear[:1]})
	if all := measure(t, s); len(all) != 4 || all[2].Value != 0.5 {
		t.Errorf("saving that day again corrects it: %+v", all)
	}
	set(MeasureChange{Bike: "Road", On: mar, List: wear[:1], Remove: true})
	if all := measure(t, s); len(all) != 3 {
		t.Errorf("removed: %+v", all)
	}
	if got := set(MeasureChange{Bike: "Road", PartType: "chain", On: mar, List: []maintenance.Measurement{{What: "length", Value: 110}}}); *got[0].PartID != c.ID {
		t.Errorf("by type: %+v", got)
	}
	if err := s.AddBike(ctx, "Turbo"); err != nil {
		t.Fatal(err)
	}
	if err := s.ShareParts(ctx, "Road", "Turbo", []string{"Chain"}, mar, 5); err != nil {
		t.Fatal(err)
	}
	if got := set(MeasureChange{Bike: "Turbo", PartType: "Chain", On: mar, List: []maintenance.Measurement{{What: "stretch", Value: 1}}}); *got[0].PartID != c.ID {
		t.Errorf("a part that the trainer borrows: %+v", got)
	}
	for name, bad := range map[string]MeasureChange{
		"nothing":      {Bike: "Road", On: mar},
		"on what":      {On: mar, List: wear},
		"unknown bike": {Bike: "Raod", On: mar, List: wear},
		"unknown part": {PartID: 99, On: mar, List: wear},
		"no such part": {Bike: "Road", PartType: "Cassette", On: mar, List: wear},
		"no name":      {Bike: "Road", On: mar, List: []maintenance.Measurement{{Value: 1}}},
		"not there":    {Bike: "Road", On: on("2026-04-01"), List: wear, Remove: true},
	} {
		if _, err := s.SaveMeasurements(ctx, bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Check chain", Measure: p("")}); err != nil {
		t.Fatal(err)
	}
	if jobs, _ = s.Jobs(ctx); jobs[0].AtMost != nil || jobs[0].LimitUnit != "" {
		t.Errorf("no limit any more: %+v", jobs[0])
	}
}

func TestUpgradeTakesMeasurementsOutOfTheWork(t *testing.T) {
	s := oldDatabase(t, 9, `
		INSERT INTO bikes (id, name) VALUES (1, 'Road');
		INSERT INTO visits (id, bike_id, done_on) VALUES (1, 1, '2026-01-01'), (2, 1, '2026-01-02');
		INSERT INTO work (visit_id, title, measurements) VALUES (1, 'a', '[{"what":"rear pad","value":1.2,"unit":"mm"},{"what":"clicks","value":8}]'), (2, 'b', '[]');`)
	got := measure(t, s)
	if len(got) != 2 || got[0].What != "rear pad" || got[0].Value != 1.2 || got[0].Unit != "mm" || got[1].Unit != "" || !got[0].On.Equal(on("2026-01-01")) {
		t.Errorf("measurements = %+v", got)
	}
}
