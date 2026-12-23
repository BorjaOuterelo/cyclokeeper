package store

import (
	"math"
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

var wetRide = maintenance.Ride{Bike: "road", On: on("2026-02-02"), Km: 60.5, Wet: true, Note: " it's muddy ", SourceID: "r1",
	Weather: maintenance.Weather{Condition: "Cloudy", TemperatureC: p(7.5), Humidity: p(92.0), WindMs: p(1.2)}}

func TestSaveRideOnceAndCorrect(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	addBikes(t, s, "Gravel")
	if _, err := s.SaveRide(ctx, 0, wetRide); err != nil {
		t.Fatal(err)
	}
	again := maintenance.Ride{Bike: "Gravel", On: wetRide.On, Km: 61, SourceID: "r1"}
	got, err := s.SaveRide(ctx, 0, again)
	if err != nil || got.ID != 1 || got.Wet || got.Bike != "Gravel" || got.Note != "it's muddy" || *got.Weather.Humidity != 92 {
		t.Errorf("corrected = %+v, %v", got, err)
	}
	for range 2 { // without a source id, each is a ride of its own
		if _, err := s.SaveRide(ctx, 0, maintenance.Ride{Bike: "Road", On: on("2026-03-01"), Km: 5}); err != nil {
			t.Fatal(err)
		}
	}
	if all, err := s.Rides(ctx, "", nil); err != nil || len(all) != 3 || all[2].Weather.Condition != "Cloudy" {
		t.Errorf("all = %+v, %v", all, err)
	}
	if some, err := s.Rides(ctx, "road", p(on("2026-03-01"))); err != nil || len(some) != 2 {
		t.Errorf("some = %+v, %v", some, err)
	}
	for name, try := range map[string]struct {
		id   int64
		ride maintenance.Ride
	}{
		"unknown bike":   {0, maintenance.Ride{Bike: "Rod", On: wetRide.On, Km: 1}},
		"unknown id":     {9, maintenance.Ride{Bike: "Road", On: wetRide.On, Km: 1}},
		"id of another":  {2, again},
		"no distance":    {0, maintenance.Ride{Bike: "Road", On: wetRide.On}},
		"not a distance": {0, maintenance.Ride{Bike: "Road", On: wetRide.On, Km: math.NaN()}},
		"metres":         {0, maintenance.Ride{Bike: "Road", On: wetRide.On, Km: 60500}},
	} {
		if _, err := s.SaveRide(ctx, try.id, try.ride); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
