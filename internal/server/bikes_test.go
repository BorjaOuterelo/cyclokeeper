package server

import (
	"slices"
	"testing"
)

func TestShowBike(t *testing.T) {
	srv, now := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_bike", obj{"bike": "Turbo", "new": true}, nil)
	c.must("save_bike", obj{"bike": "road", "kind": "road", "brand": "Acme", "model": "One", "year": 2024, "size": "54", "weight_kg": 8.2, "bought_on": "2024-05-01", "price": 1500, "seller": "Shop", "notes": "blue"}, nil)
	c.must("save_bike", obj{"bike": "Road", "weight_kg": 8}, nil) // keeps the rest
	if c.call("save_bike", obj{"bike": "Road", "weight_kg": 8000}, nil) {
		t.Error("a weight in grams is accepted")
	}
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300, "part_type": "Chain"}, nil)
	c.must("save_job", obj{"bike": "Turbo", "job": "Wipe", "every_days": 30}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 1000, "date": "2026-04-01"}, nil)
	c.must("fit_part", obj{"bike": "Road", "type": "Saddle", "odometer_km": 1000, "date": "2026-04-01"}, nil)
	c.must("share_parts", obj{"bike": "Road", "with": "Turbo", "types": []string{"Chain"}, "with_odometer_km": 500, "date": "2026-04-01"}, nil)
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "odometer_km": 1100, "date": "2026-04-10", "cost": 5, "other_odometers": []obj{{"bike": "Turbo", "km": 500}}, "advice": "new cassette soon"}, nil)
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 1500}, {"bike": "Turbo", "km": 550}}}, nil)

	var got showBikeOut
	c.must("show_bike", obj{"bike": "ROAD"}, &got)
	price := 1500.0
	b := got.Bike
	if b.Price == nil || *b.Price != price {
		t.Errorf("price = %v", b.Price)
	}
	b.Price = nil
	if b != (bikeOut{Name: "Road", Kind: "road", Brand: "Acme", Model: "One", Year: 2024, Size: "54", WeightKg: 8, BoughtOn: "2024-05-01", Seller: "Shop", Notes: "blue"}) {
		t.Errorf("bike = %+v", b)
	}
	if got.OdometerKm == nil || *got.OdometerKm != 1500 || got.OdometerDate != "2026-05-01" {
		t.Errorf("odometer %v on %s", got.OdometerKm, got.OdometerDate)
	}
	if len(got.Parts) != 2 || got.Parts[0].Type != "Chain" || *got.Parts[0].Km != 550 || !slices.Equal(got.Parts[0].Shared, []string{"Turbo"}) || *got.Parts[1].Km != 500 || got.Parts[1].Shared != nil {
		t.Errorf("parts = %+v", got.Parts)
	}
	if len(got.Jobs) != 1 || got.Jobs[0].Status != "due" || len(got.Todos) != 1 || got.Todos[0].ServiceID == 0 {
		t.Errorf("jobs = %+v, todos = %+v", got.Jobs, got.Todos)
	}
	if len(got.Years) != 1 || *got.Years[0].Km != 500 || got.Years[0].KmFrom != "2026-04-01" || got.Years[0].Cost != 5 {
		t.Errorf("years = %+v", got.Years)
	}
	if len(got.Diary) != 2 || got.Diary[0].Kind != "service" || got.Diary[0].ServiceID == 0 || got.Diary[1].Kind != "parts" || got.More != 0 {
		t.Errorf("diary = %+v", got.Diary)
	}

	*now = now.AddDate(0, 0, 3)
	var later showBikeOut
	c.must("show_bike", obj{"bike": "Road", "limit": 1}, &later)
	if len(later.Diary) != 1 || later.More != 1 || later.Parts[0].AsOf != "2026-05-01" || later.OdometerDate != "2026-05-01" {
		t.Errorf("three days later: %+v", later)
	}
	var trainer showBikeOut
	c.must("show_bike", obj{"bike": "Turbo"}, &trainer)
	if len(trainer.Parts) != 1 || !slices.Equal(trainer.Parts[0].Shared, []string{"Road"}) || len(trainer.Jobs) != 1 || len(trainer.Diary) != 0 {
		t.Errorf("trainer = %+v", trainer)
	}
	if c.call("show_bike", obj{"bike": "Raod"}, nil) {
		t.Error("a misspelt bike is accepted")
	}
}
