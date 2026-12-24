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

// RideChange describes a new ride, or what is new about one already saved. Fields
// left empty keep their value.
type RideChange struct {
	ID       int64 // to change a saved ride
	Bike     string
	On       *time.Time
	Km       *float64
	Hours    float64
	Title    string
	Wet      *bool // the rider's answer; nil if nobody has said
	Note     string
	SourceID string
	Weather  maintenance.Weather
}

func (c RideChange) apply(r *maintenance.Ride) error {
	for dst, v := range map[*string]string{&r.Bike: c.Bike, &r.Title: c.Title, &r.Note: c.Note, &r.SourceID: c.SourceID, &r.Weather.Condition: c.Weather.Condition} {
		*dst = cmp.Or(strings.TrimSpace(v), *dst)
	}
	switch {
	case r.Bike == "":
		return errors.New("say on which bike")
	case c.On == nil && r.On.IsZero():
		return errors.New("say on which day")
	}
	set(&r.On, c.On)
	set(&r.Km, c.Km)
	r.Hours = cmp.Or(c.Hours, r.Hours)
	if c.Wet != nil {
		r.Wet, r.WetKnown = *c.Wet, true
	}
	w := &r.Weather
	give(&w.TemperatureC, c.Weather.TemperatureC)
	give(&w.Humidity, c.Weather.Humidity)
	give(&w.WindMs, c.Weather.WindMs)
	return r.Validate()
}

// SaveRides adds rides from any ride log, and what the rider says about them. One
// that is already there is brought up to date: by its number, by its id in the
// source or, without those, by bike, day and km. Either all are saved or none.
func (s *Store) SaveRides(ctx context.Context, list []RideChange) (out []maintenance.Ride, added int, err error) {
	what := fmt.Sprintf("save %d rides", len(list))
	if len(list) == 1 {
		what = "save a ride"
	}
	err = s.inTx(ctx, what, func(tx *sql.Tx) error {
		done := map[int64]bool{}
		for i, c := range list {
			r, err := savedRide(ctx, tx, c, done)
			isNew := r.ID == 0
			if err == nil {
				err = c.apply(&r)
			}
			if err == nil {
				r, err = writeRide(ctx, tx, r)
			}
			if err != nil {
				if len(list) > 1 {
					err = fmt.Errorf("ride %d of the list, nothing was saved: %w", i+1, err)
				}
				return err
			}
			if isNew {
				added++
			}
			done[r.ID] = true
			out = append(out, r)
		}
		return nil
	})
	return out, added, err
}

// savedRide finds the ride that a change is about, or gives an empty one. Two
// rides of the same length on one day, such as there and back, are two: one that
// this list has already used is not taken again.
func savedRide(ctx context.Context, tx *sql.Tx, c RideChange, used map[int64]bool) (r maintenance.Ride, err error) {
	source := strings.TrimSpace(c.SourceID)
	found, err := collect(ctx, tx, scanRide, selectRides+"WHERE r.id = ? OR (r.source_id <> '' AND r.source_id = ?)", c.ID, source)
	switch {
	case err != nil:
		return r, err
	case len(found) > 1:
		return r, errors.New("that ride id belongs to another saved ride")
	case len(found) == 1 && (c.ID == 0 || found[0].ID == c.ID):
		return found[0], nil
	case c.ID != 0:
		return r, fmt.Errorf("ride %d: %w", c.ID, ErrNotFound)
	case c.On == nil || c.Km == nil:
		return r, nil
	}
	found, err = collect(ctx, tx, scanRide, selectRides+`WHERE b.name = ? AND r.ridden_on = ? AND abs(r.km - ?) < 0.05
		AND (r.source_id = '' OR ? = '') ORDER BY r.id`, strings.TrimSpace(c.Bike), dateOrNil(c.On), *c.Km, source)
	for _, f := range found {
		if !used[f.ID] {
			return f, err
		}
	}
	return r, err
}

func writeRide(ctx context.Context, tx *sql.Tx, r maintenance.Ride) (maintenance.Ride, error) {
	bikeID, bike, err := findBike(ctx, tx, r.Bike)
	if err != nil {
		return r, err
	}
	r.Bike = bike
	var id any
	if r.ID != 0 {
		id = r.ID
	}
	w := r.Weather
	err = tx.QueryRowContext(ctx, `
		INSERT INTO rides (id, bike_id, ridden_on, km, hours, title, wet, wet_known, note, source_id, condition, temperature_c, humidity, wind_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET bike_id = excluded.bike_id, ridden_on = excluded.ridden_on, km = excluded.km, hours = excluded.hours,
			title = excluded.title, wet = excluded.wet, wet_known = excluded.wet_known, note = excluded.note, source_id = excluded.source_id,
			condition = excluded.condition, temperature_c = excluded.temperature_c, humidity = excluded.humidity, wind_ms = excluded.wind_ms
		RETURNING id`,
		id, bikeID, r.On.Format(maintenance.DateLayout), r.Km, r.Hours, r.Title, r.Wet, r.WetKnown, r.Note, r.SourceID,
		w.Condition, w.TemperatureC, w.Humidity, w.WindMs).Scan(&r.ID)
	return r, err
}

// Rides lists the logged rides, newest first. An empty bike means all of them.
func (s *Store) Rides(ctx context.Context, bike string, since *time.Time) ([]maintenance.Ride, error) {
	bike = strings.TrimSpace(bike)
	return collect(ctx, s.db, scanRide, selectRides+`WHERE (? = '' OR b.name = ?) AND (? IS NULL OR r.ridden_on >= ?)
		ORDER BY r.ridden_on DESC, r.id DESC`, bike, bike, dateOrNil(since), dateOrNil(since))
}
