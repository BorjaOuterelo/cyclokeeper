package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

const selectRides = `SELECT r.id, b.name, r.ridden_on, r.km, r.wet, r.note, r.source_id, r.condition, r.temperature_c, r.humidity, r.wind_ms
	FROM rides r JOIN bikes b ON b.id = r.bike_id `

func scanRide(r *sql.Rows) (x maintenance.Ride, err error) {
	var on string
	w := &x.Weather
	if err = r.Scan(&x.ID, &x.Bike, &on, &x.Km, &x.Wet, &x.Note, &x.SourceID, &w.Condition, &w.TemperatureC, &w.Humidity, &w.WindMs); err != nil {
		return
	}
	x.On, err = time.Parse(maintenance.DateLayout, on)
	return
}

// SaveRide notes the conditions of a ride, or corrects them if the ride is
// already there, by id or by its id in the ride source. A note or weather left
// empty then keeps its value.
func (s *Store) SaveRide(ctx context.Context, id int64, ride maintenance.Ride) (out maintenance.Ride, err error) {
	ride.Note, ride.SourceID = strings.TrimSpace(ride.Note), strings.TrimSpace(ride.SourceID)
	ride.Weather.Condition = strings.TrimSpace(ride.Weather.Condition)
	if err := ride.Validate(); err != nil {
		return out, err
	}
	err = s.inTx(ctx, fmt.Sprintf("save ride of %s on %s", ride.On.Format(maintenance.DateLayout), ride.Bike), func(tx *sql.Tx) error {
		bikeID, bike, err := findBike(ctx, tx, ride.Bike)
		if err != nil {
			return err
		}
		ride.Bike = bike
		found, err := collect(ctx, tx, scanRide, selectRides+"WHERE r.id = ? OR (r.source_id <> '' AND r.source_id = ?)", id, ride.SourceID)
		if err != nil {
			return err
		}
		if len(found) > 1 {
			return errors.New("that ride id belongs to another saved ride")
		}
		var key any
		if len(found) == 1 {
			old := found[0]
			key = old.ID
			ride.Note, ride.SourceID = cmp.Or(ride.Note, old.Note), cmp.Or(ride.SourceID, old.SourceID)
			w := &ride.Weather
			w.Condition = cmp.Or(w.Condition, old.Weather.Condition)
			w.TemperatureC = cmp.Or(w.TemperatureC, old.Weather.TemperatureC)
			w.Humidity = cmp.Or(w.Humidity, old.Weather.Humidity)
			w.WindMs = cmp.Or(w.WindMs, old.Weather.WindMs)
		} else if id != 0 {
			return fmt.Errorf("ride %d: %w", id, ErrNotFound)
		}
		w := ride.Weather
		out = ride
		return tx.QueryRowContext(ctx, `
			INSERT INTO rides (id, bike_id, ridden_on, km, wet, note, source_id, condition, temperature_c, humidity, wind_ms)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET bike_id = excluded.bike_id, ridden_on = excluded.ridden_on, km = excluded.km,
				wet = excluded.wet, note = excluded.note, source_id = excluded.source_id, condition = excluded.condition,
				temperature_c = excluded.temperature_c, humidity = excluded.humidity, wind_ms = excluded.wind_ms
			RETURNING id`,
			key, bikeID, ride.On.Format(maintenance.DateLayout), ride.Km, ride.Wet, ride.Note, ride.SourceID,
			w.Condition, w.TemperatureC, w.Humidity, w.WindMs).Scan(&out.ID)
	})
	return out, err
}

// Rides lists the noted rides, newest first. An empty bike means all of them.
func (s *Store) Rides(ctx context.Context, bike string, since *time.Time) ([]maintenance.Ride, error) {
	bike = strings.TrimSpace(bike)
	return collect(ctx, s.db, scanRide, selectRides+`WHERE (? = '' OR b.name = ?) AND (? IS NULL OR r.ridden_on >= ?)
		ORDER BY r.ridden_on DESC, r.id DESC`, bike, bike, dateOrNil(since), dateOrNil(since))
}
