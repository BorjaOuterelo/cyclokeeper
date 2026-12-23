package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// OdometerChange saves what an odometer showed on a day, or removes it.
type OdometerChange struct {
	Bike   string
	On     time.Time
	Km     float64
	Source string
	Remove bool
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
// replaces it. Either all are saved or none. They are routine and easy to put
// right, so they stay out of undo, where a daily reading would push out the
// changes a rider wants to take back.
func (s *Store) SaveOdometers(ctx context.Context, changes []OdometerChange) error {
	return s.inPlainTx(ctx, func(tx *sql.Tx) error {
		touched := map[int64]bool{}
		for _, c := range changes {
			id, bike, err := findBike(ctx, tx, c.Bike)
			if err != nil {
				return err
			}
			touched[id] = true
			on := c.On.Format(maintenance.DateLayout)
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
			if err := (maintenance.Logged{Km: c.Km}).Validate(); err != nil {
				return fmt.Errorf("%s: %w", bike, err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO odometers (bike_id, read_on, km, source) VALUES (?, ?, ?, ?)
				ON CONFLICT (bike_id, read_on) DO UPDATE SET km = excluded.km, source = excluded.source`,
				id, on, c.Km, strings.TrimSpace(c.Source)); err != nil {
				return err
			}
		}
		for id := range touched {
			all, err := collect(ctx, tx, scanOdometer, selectOdometers+"WHERE o.bike_id = ? ORDER BY o.read_on", id)
			if err != nil {
				return err
			}
			if err := maintenance.CheckOrder(all); err != nil {
				return err
			}
		}
		return nil
	})
}

// Odometers lists the saved readings, oldest first. An empty bike means all.
func (s *Store) Odometers(ctx context.Context, bike string, since *time.Time) ([]maintenance.Logged, error) {
	bike = strings.TrimSpace(bike)
	return collect(ctx, s.db, scanOdometer, selectOdometers+"WHERE (? = '' OR b.name = ?) AND (? IS NULL OR o.read_on >= ?) ORDER BY b.name, o.read_on",
		bike, bike, dateOrNil(since), dateOrNil(since))
}
