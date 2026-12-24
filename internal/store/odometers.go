package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// OdometerChange saves what an odometer showed on a day, the riding hours since
// an earlier day, or both. Remove takes the reading of that day out: the hours
// since HoursSince if given, and otherwise the km.
type OdometerChange struct {
	Bike       string
	On         time.Time
	Km         *float64
	Hours      *float64
	HoursSince *time.Time
	Source     string
	Remove     bool
}

const selectOdometers = "SELECT b.name, o.read_on, o.km, o.source FROM odometers o JOIN bikes b ON b.id = o.bike_id "

func scanOdometer(r *sql.Rows) (l maintenance.Logged, err error) {
	var on string
	if err = r.Scan(&l.Bike, &on, &l.Km, &l.Source); err != nil {
		return
	}
	day, err := time.Parse(maintenance.DateLayout, on)
	l.On = &day
	return
}

// SaveOdometers keeps one reading per bike and day; a new one for the same day
// replaces it. Either all are saved or none. They are easy to put right, so
// they stay out of undo.
func (s *Store) SaveOdometers(ctx context.Context, changes []OdometerChange) error {
	return s.inPlainTx(ctx, func(tx *sql.Tx) error {
		before, err := collect(ctx, tx, scanOdometer, selectOdometers)
		if err != nil {
			return err
		}
		for _, c := range changes {
			id, bike, err := findBike(ctx, tx, c.Bike)
			if err != nil {
				return err
			}
			on := c.On.Format(maintenance.DateLayout)
			if c.HoursSince != nil || c.Hours != nil {
				if err := saveHours(ctx, tx, id, bike, c); err != nil {
					return err
				}
				if c.Remove || c.Km == nil {
					continue
				}
			}
			if c.Remove {
				res, err := tx.ExecContext(ctx, "DELETE FROM odometers WHERE bike_id = ? AND read_on = ?", id, on)
				if err != nil {
					return err
				}
				if n, err := res.RowsAffected(); err != nil || n == 0 {
					return fmt.Errorf("odometer of %s on %s: %w", bike, on, ErrNotFound)
				}
				continue
			}
			if c.Km == nil {
				return fmt.Errorf("the reading of %s needs km, or hours", bike)
			}
			if err := (maintenance.Logged{Km: *c.Km}).Validate(); err != nil {
				return fmt.Errorf("%s: %w", bike, err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO odometers (bike_id, read_on, km, source) VALUES (?, ?, ?, ?)
				ON CONFLICT (bike_id, read_on) DO UPDATE SET km = excluded.km, source = excluded.source`,
				id, on, *c.Km, strings.TrimSpace(c.Source)); err != nil {
				return err
			}
		}
		// Only beside other readings: often nobody watches as these are saved, and
		// one service with a wrong odometer must not stop them for good.
		after, err := collect(ctx, tx, scanOdometer, selectOdometers)
		if err != nil {
			return err
		}
		return maintenance.NewClash(before, after)
	})
}

func saveHours(ctx context.Context, tx *sql.Tx, bikeID int64, bike string, c OdometerChange) error {
	if c.HoursSince == nil {
		return fmt.Errorf("say since which day the hours of %s are, in hours_since", bike)
	}
	since, until := dateOrNil(c.HoursSince), dateOrNil(&c.On)
	if c.Remove {
		res, err := tx.ExecContext(ctx, "DELETE FROM ride_hours WHERE bike_id = ? AND since = ? AND until = ?", bikeID, since, until)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return fmt.Errorf("riding hours of %s from %s to %s: %w", bike, since, until, ErrNotFound)
		}
		return nil
	}
	if c.Hours == nil {
		return fmt.Errorf("the reading of %s has hours_since but no hours", bike)
	}
	if err := (maintenance.RideHours{Bike: bike, Since: *c.HoursSince, Until: c.On, Hours: *c.Hours}).Validate(); err != nil {
		return fmt.Errorf("%s: %w", bike, err)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO ride_hours (bike_id, since, until, hours, source) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (bike_id, since, until) DO UPDATE SET hours = excluded.hours, source = excluded.source`,
		bikeID, since, until, *c.Hours, strings.TrimSpace(c.Source))
	return err
}

// RideHours lists the saved riding hours of every bike, oldest first.
func (s *Store) RideHours(ctx context.Context) ([]maintenance.RideHours, error) {
	return collect(ctx, s.db, func(r *sql.Rows) (h maintenance.RideHours, err error) {
		var since, until string
		if err = r.Scan(&h.Bike, &since, &until, &h.Hours); err != nil {
			return
		}
		if h.Since, err = time.Parse(maintenance.DateLayout, since); err != nil {
			return
		}
		h.Until, err = time.Parse(maintenance.DateLayout, until)
		return
	}, "SELECT b.name, h.since, h.until, h.hours FROM ride_hours h JOIN bikes b ON b.id = h.bike_id ORDER BY b.name, h.since, h.until")
}

// KnownOdometers lists every odometer in the log: the saved readings, and those
// that came with a service, a part, the start of a job or a diary entry.
func (s *Store) KnownOdometers(ctx context.Context) ([]maintenance.Logged, error) {
	return knownOdometers(ctx, s.db)
}

func knownOdometers(ctx context.Context, q querier) ([]maintenance.Logged, error) {
	readings, err := collect(ctx, q, scanOdometer, selectOdometers+"ORDER BY b.name, o.read_on")
	if err != nil {
		return nil, err
	}
	visits, err := loadVisits(ctx, q, "ORDER BY v.id")
	if err != nil {
		return nil, err
	}
	parts, err := loadParts(ctx, q, "")
	if err != nil {
		return nil, err
	}
	jobs, err := collect(ctx, q, scanJob, selectJobs)
	if err != nil {
		return nil, err
	}
	entries, err := collect(ctx, q, scanEntry, selectEntries)
	return maintenance.Known(readings, visits, parts, jobs, entries), err
}

// inOdometerTx is inTx for a change that brings in an odometer. It refuses one
// that cannot be right beside the others known of that bike.
func (s *Store) inOdometerTx(ctx context.Context, what string, fn func(*sql.Tx) error) error {
	return s.inTx(ctx, what, func(tx *sql.Tx) error {
		before, err := knownOdometers(ctx, tx)
		if err != nil {
			return err
		}
		if err := fn(tx); err != nil {
			return err
		}
		after, err := knownOdometers(ctx, tx)
		if err != nil {
			return err
		}
		return maintenance.NewClash(before, after)
	})
}

// Odometers lists the saved readings, oldest first. An empty bike means all.
func (s *Store) Odometers(ctx context.Context, bike string, since *time.Time) ([]maintenance.Logged, error) {
	bike = strings.TrimSpace(bike)
	return collect(ctx, s.db, scanOdometer, selectOdometers+"WHERE (? = '' OR b.name = ?) AND (? IS NULL OR o.read_on >= ?) ORDER BY b.name, o.read_on",
		bike, bike, dateOrNil(since), dateOrNil(since))
}
