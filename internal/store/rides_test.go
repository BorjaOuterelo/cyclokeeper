package store

import (
	"math"
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

var wetRide = RideChange{Bike: "road", On: p(on("2026-02-02")), Km: p(60.5), Wet: p(true), Note: " it's muddy ", SourceID: "r1",
	Weather: maintenance.Weather{Condition: "Cloudy", TemperatureC: p(7.5), Humidity: p(92.0), WindMs: p(1.2)}}

func TestSaveRides(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	addBikes(t, s, "Gravel")
	save := func(rides ...RideChange) ([]maintenance.Ride, int) {
		t.Helper()
		out, added, err := s.SaveRides(ctx, rides)
		if err != nil || len(out) != len(rides) {
			t.Fatalf("%d saved, %v", len(out), err)
		}
		return out, added
	}
	first, added := save(wetRide)
	if r := first[0]; added != 1 || r.Bike != "Road" || !r.Wet || !r.WetKnown || r.Note != "it's muddy" {
		t.Errorf("first = %+v", r)
	}
	// Another source's words about the same ride leave the rider's alone.
	again, added := save(RideChange{Bike: "Gravel", On: wetRide.On, Km: p(61.0), Hours: 2, Title: "Mud", SourceID: "r1"})
	if r := again[0]; added != 0 || r.ID != first[0].ID || !r.Wet || !r.WetKnown || r.Bike != "Gravel" || r.Note != "it's muddy" || r.Hours != 2 || *r.Weather.Humidity != 92 {
		t.Errorf("again = %+v", r)
	}
	// The answer to "was it wet?" needs no more than the number of the ride.
	if r, _ := save(RideChange{ID: first[0].ID, Wet: p(false)}); r[0].Wet || !r[0].WetKnown || r[0].Km != 61 || r[0].Title != "Mud" {
		t.Errorf("answered = %+v", r[0])
	}
	// There and back on one day are two rides, however often the list comes in.
	commute := RideChange{Bike: "Road", On: p(on("2026-03-01")), Km: p(5.0)}
	if out, added := save(commute, commute); added != 2 || out[0].WetKnown {
		t.Errorf("commute: %d added, %+v", added, out)
	}
	if _, added := save(commute, commute); added != 0 {
		t.Errorf("commute again: %d added", added)
	}
	if all, err := s.Rides(ctx, "", nil); err != nil || len(all) != 3 || all[2].Weather.Condition != "Cloudy" {
		t.Errorf("all = %+v, %v", all, err)
	}
	if some, err := s.Rides(ctx, "road", p(on("2026-03-01"))); err != nil || len(some) != 2 {
		t.Errorf("some = %+v, %v", some, err)
	}
	for name, bad := range map[string]RideChange{
		"unknown bike":   {Bike: "Rod", On: wetRide.On, Km: p(1.0)},
		"unknown id":     {ID: 9, Wet: p(true)},
		"id of another":  {ID: 2, SourceID: "r1"},
		"no distance":    {Bike: "Road", On: wetRide.On},
		"no day":         {Bike: "Road", Km: p(1.0)},
		"no bike":        {On: wetRide.On, Km: p(1.0)},
		"not a distance": {Bike: "Road", On: wetRide.On, Km: p(math.NaN())},
		"metres":         {Bike: "Road", On: wetRide.On, Km: p(60500.0)},
	} {
		if _, _, err := s.SaveRides(ctx, []RideChange{commute, commute, commute, bad}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if all, _ := s.Rides(ctx, "", nil); len(all) != 3 {
		t.Errorf("part of a bad list was saved: %d", len(all))
	}
}
