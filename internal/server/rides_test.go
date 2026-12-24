package server

import "testing"

func TestWetRidesBringTheWaxForward(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain", "wet_factor": 2}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Check bolts", "every_km": 300, "start_date": "2026-01-01", "start_km": 1000}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 1000, "date": "2026-01-01"}, nil)
	check := func(km float64, wax, bolts string) {
		t.Helper()
		var out listDueOut
		c.must("list_due", obj{"odometers": []obj{{"bike": "Road", "km": km}}}, &out)
		for _, j := range out.Jobs {
			if want := map[string]string{"Wax chain": wax, "Check bolts": bolts}[j.Job]; j.Usage[0] != want {
				t.Errorf("%s at %v km: %v, want %q", j.Job, km, j.Usage, want)
			}
		}
	}
	ride := obj{"bike": "Road", "date": "2026-01-03", "km": 100, "wet": true, "ride_id": "77", "note": "soaked, puddles everywhere",
		"weather": obj{"condition": "Cloudy", "temperature_c": 7.8, "humidity": 92, "wind_ms": 1.3}}
	c.must("save_rides", obj{"rides": []obj{ride}}, nil)
	c.must("save_rides", obj{"rides": []obj{ride}}, nil) // the same ride counts once
	check(1160, "260 of 300 km (160 ridden, 100 of them wet)", "160 of 300 km")

	var got listRidesOut
	c.must("list_rides", obj{"bike": "Road"}, &got)
	if len(got.Rides) != 1 || got.Rides[0].Weather.Condition != "Cloudy" || *got.Rides[0].Weather.Humidity != 92 || got.Rides[0].Note != "soaked, puddles everywhere" || !got.Rides[0].Wet {
		t.Errorf("rides = %+v", got)
	}
	if c.call("list_rides", obj{"bike": "Rod"}, nil) {
		t.Error("unknown bike accepted")
	}
	var parts listPartsOut
	c.must("list_parts", obj{"odometers": []obj{{"bike": "Road", "km": 1160}}}, &parts)
	if *parts.Parts[0].TotalKm != 160 {
		t.Errorf("real km changed: %v", *parts.Parts[0].TotalKm)
	}
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "odometer_km": 1160, "date": "2026-01-05"}, nil)
	check(1200, "40 of 300 km", "200 of 300 km")
}
