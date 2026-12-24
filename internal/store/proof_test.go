package store

import (
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

func TestProofOfABikeAndItsParts(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	jan, dec := on("2026-01-01"), on("2027-12-31")
	if err := s.UpdateBike(ctx, "Road", BikeChange{Serial: p(" WX123 "), Registry: p("R-9"), WarrantyUntil: &dec}); err != nil {
		t.Fatal(err)
	}
	b := func() Bike {
		t.Helper()
		all, err := s.Bikes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return all[0]
	}
	if got := b(); got.Serial != "WX123" || got.Registry != "R-9" || !got.WarrantyUntil.Equal(dec) {
		t.Errorf("bike = %+v", got)
	}
	if err := s.UpdateBike(ctx, "Road", BikeChange{SoldPrice: p(100.0)}); err == nil {
		t.Error("sold, but when?")
	}
	if err := s.UpdateBike(ctx, "Road", BikeChange{SoldOn: &jan, SoldPrice: p(100.0)}); err != nil || !b().Retired {
		t.Errorf("a sold bike is retired: %+v, %v", b(), err)
	}
	if err := s.UpdateBike(ctx, "Road", BikeChange{Retired: p(false)}); err == nil {
		t.Error("a sold bike came back")
	}
	if err := s.UpdateBike(ctx, "Road", BikeChange{Clear: []string{"sold_on", "sold_price", "warranty_until"}, Retired: p(false)}); err != nil || b().SoldOn != nil || b().WarrantyUntil != nil {
		t.Errorf("not sold after all: %+v, %v", b(), err)
	}

	bill := logged(t, s, visit("2026-01-01", p(100.0), maintenance.Work{Title: "New chain"}))
	c, _ := fit(t, s, Fit{Part: PartRef{Type: "Chain", PartChange: PartChange{Serial: p("C1"), BoughtOn: &jan, WarrantyUntil: &dec, Price: p(30.0), BilledIn: &bill.ID}}, Bike: "Road", On: &jan, OdometerKm: 100})
	if c.Serial != "C1" || !c.BoughtOn.Equal(jan) || !c.WarrantyUntil.Equal(dec) || *c.BilledIn != bill.ID {
		t.Errorf("part = %+v", c)
	}
	_, err := s.UpdatePart(ctx, c.ID, PartChange{BilledIn: p(int64(99))})
	wantError(t, "no such bill", err, "service 99")
	if _, err := s.DeleteVisit(ctx, bill.ID); err != nil {
		t.Fatal(err)
	}
	part := func() maintenance.Part {
		t.Helper()
		all, err := s.Parts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return all[0]
	}
	if part().BilledIn != nil {
		t.Error("billed in a service that is gone")
	}
	if _, _, err := s.UndoLast(ctx); err != nil || part().BilledIn == nil || *part().BilledIn != bill.ID {
		t.Errorf("undone: %+v, %v", part(), err)
	}
	if got, err := s.UpdatePart(ctx, c.ID, PartChange{Clear: []string{"bought_on", "warranty_until", "billed_in"}}); err != nil || got.BoughtOn != nil || got.WarrantyUntil != nil || got.BilledIn != nil {
		t.Errorf("cleared = %+v, %v", got, err)
	}
}

func TestRideHours(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	save := func(since, until string, hours float64) error {
		return s.SaveOdometers(ctx, []OdometerChange{{Bike: "road", On: on(until), Hours: &hours, HoursSince: p(on(since))}})
	}
	if err := save("2026-01-01", "2026-01-31", 12); err != nil {
		t.Fatal(err)
	}
	if err := save("2026-01-01", "2026-01-31", 13.5); err != nil { // corrects it
		t.Fatal(err)
	}
	got, err := s.RideHours(ctx)
	if err != nil || len(got) != 1 || got[0].Bike != "Road" || got[0].Hours != 13.5 || !got[0].Until.Equal(on("2026-01-31")) {
		t.Errorf("hours = %+v, %v", got, err)
	}
	if odometers, _ := s.Odometers(ctx, "", nil); len(odometers) != 0 {
		t.Errorf("hours alone are no odometer: %+v", odometers)
	}
	for name, err := range map[string]error{
		"backwards": save("2026-02-01", "2026-01-31", 1), "too many": save("2026-01-01", "2026-01-02", 60), "negative": save("2026-01-01", "2026-01-02", -1),
		"nothing":     s.SaveOdometers(ctx, []OdometerChange{{Bike: "Road", On: on("2026-01-01")}}),
		"since when?": s.SaveOdometers(ctx, []OdometerChange{{Bike: "Road", On: on("2026-01-01"), Hours: p(2.0)}}),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := s.SaveOdometers(ctx, []OdometerChange{{Bike: "Road", On: on("2026-01-31"), HoursSince: p(on("2026-01-01")), Remove: true}}); err != nil {
		t.Error(err)
	}
	if got, _ := s.RideHours(ctx); len(got) != 0 {
		t.Errorf("still there: %+v", got)
	}
}

func TestUpgradeAddsProof(t *testing.T) {
	s := oldDatabase(t, 7, `
		INSERT INTO bikes (id, name, price) VALUES (1, 'Road', 1000);
		INSERT INTO parts (id, type, price) VALUES (1, 'Chain', 30);
		INSERT INTO odometers (bike_id, read_on, km) VALUES (1, '2026-01-01', 100);`)
	bikes, err := s.Bikes(t.Context())
	if err != nil || bikes[0].Serial != "" || bikes[0].SoldOn != nil || *bikes[0].Price != 1000 {
		t.Errorf("bikes = %+v, %v", bikes, err)
	}
	parts, err := s.Parts(t.Context())
	if err != nil || parts[0].BilledIn != nil || parts[0].BoughtOn != nil || *parts[0].Price != 30 {
		t.Errorf("parts = %+v, %v", parts, err)
	}
}
