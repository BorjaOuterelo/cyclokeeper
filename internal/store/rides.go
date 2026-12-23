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

const selectRides = `SELECT r.id, b.name, r.ridden_on, r.km, r.hours, r.title, r.wet, r.wet_known, r.note, r.source_id, r.condition, r.temperature_c, r.humidity, r.wind_ms
	FROM rides r JOIN bikes b ON b.id = r.bike_id `

func scanRide(r *sql.Rows) (x maintenance.Ride, err error) {
	var on string
	w := &x.Weather
	if err = r.Scan(&x.ID, &x.Bike, &on, &x.Km, &x.Hours, &x.Title, &x.Wet, &x.WetKnown, &x.Note, &x.SourceID, &w.Condition, &w.TemperatureC, &w.Humidity, &w.WindMs); err != nil {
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
			ride.Hours, ride.Title = old.Hours, old.Title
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
		ride.WetKnown = true
		out = ride
		return tx.QueryRowContext(ctx, `
			INSERT INTO rides (id, bike_id, ridden_on, km, wet, note, source_id, condition, temperature_c, humidity, wind_ms)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET bike_id = excluded.bike_id, ridden_on = excluded.ridden_on, km = excluded.km,
				wet = excluded.wet, wet_known = 1, note = excluded.note, source_id = excluded.source_id, condition = excluded.condition,
				temperature_c = excluded.temperature_c, humidity = excluded.humidity, wind_ms = excluded.wind_ms
			RETURNING id`,
			key, bikeID, ride.On.Format(maintenance.DateLayout), ride.Km, ride.Wet, ride.Note, ride.SourceID,
			w.Condition, w.TemperatureC, w.Humidity, w.WindMs).Scan(&out.ID)
	})
	return out, err
}

// ImportRides adds rides from any ride log. One that is already there, by its
// id in the source or by bike, day and km, is brought up to date and keeps what
// the rider said about it. Either all are saved or none.
func (s *Store) ImportRides(ctx context.Context, rides []maintenance.Ride) (added, updated int, err error) {
	err = s.inTx(ctx, fmt.Sprintf("import %d rides", len(rides)), func(tx *sql.Tx) error {
		for _, r := range rides {
			on := r.On.Format(maintenance.DateLayout)
			if err := r.Validate(); err != nil {
				return fmt.Errorf("ride of %s on %s: %w", r.Bike, on, err)
			}
			bikeID, _, err := findBike(ctx, tx, r.Bike)
			if err != nil {
				return err
			}
			r.SourceID, r.Title = strings.TrimSpace(r.SourceID), strings.TrimSpace(r.Title)
			var id int64
			err = tx.QueryRowContext(ctx, `SELECT id FROM rides WHERE (source_id <> '' AND source_id = ?)
				OR (bike_id = ? AND ridden_on = ? AND abs(km - ?) < 0.05 AND (source_id = '' OR ? = '')) ORDER BY source_id = ? DESC LIMIT 1`,
				r.SourceID, bikeID, on, r.Km, r.SourceID, r.SourceID).Scan(&id)
			switch {
			case err == nil:
				updated++
				_, err = tx.ExecContext(ctx, `UPDATE rides SET bike_id = ?, ridden_on = ?, km = ?, hours = coalesce(nullif(?, 0), hours),
					title = coalesce(nullif(?, ''), title), source_id = coalesce(nullif(?, ''), source_id) WHERE id = ?`,
					bikeID, on, r.Km, r.Hours, r.Title, r.SourceID, id)
			case errors.Is(err, sql.ErrNoRows):
				added++
				_, err = tx.ExecContext(ctx, "INSERT INTO rides (bike_id, ridden_on, km, hours, title, source_id, wet, wet_known) VALUES (?, ?, ?, ?, ?, ?, 0, 0)",
					bikeID, on, r.Km, r.Hours, r.Title, r.SourceID)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	return added, updated, err
}

// Rides lists the logged rides, newest first. An empty bike means all of them.
func (s *Store) Rides(ctx context.Context, bike string, since *time.Time) ([]maintenance.Ride, error) {
	bike = strings.TrimSpace(bike)
	return collect(ctx, s.db, scanRide, selectRides+`WHERE (? = '' OR b.name = ?) AND (? IS NULL OR r.ridden_on >= ?)
		ORDER BY r.ridden_on DESC, r.id DESC`, bike, bike, dateOrNil(since), dateOrNil(since))
}
