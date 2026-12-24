package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// MeasureChange is what was measured or set on one day, apart from a service.
type MeasureChange struct {
	Bike     string // may be empty if a part is given
	PartID   int64
	PartType string // instead of PartID: the part of this type now on the bike
	On       time.Time
	List     []maintenance.Measurement
	Remove   bool // take out the measurements of that day with these names
}

// A measurement taken in a service has the bike, part and day of that service,
// so that they cannot differ when the service is corrected.
const selectMeasured = `SELECT m.id, m.what, m.value, m.unit, coalesce(b.name, ''), p.id, p.type, p.name, p.brand, p.model, coalesce(m.measured_on, v.done_on), coalesce(v.id, 0)
	FROM measurements m LEFT JOIN work w ON w.id = m.work_id LEFT JOIN visits v ON v.id = w.visit_id
	LEFT JOIN bikes b ON b.id = coalesce(m.bike_id, v.bike_id) LEFT JOIN parts p ON p.id = coalesce(m.part_id, w.part_id) `

func scanMeasured(r *sql.Rows) (m maintenance.Measured, err error) {
	var on string
	var kind, name, brand, model sql.NullString
	if err = r.Scan(&m.ID, &m.What, &m.Value, &m.Unit, &m.Bike, &m.PartID, &kind, &name, &brand, &model, &on, &m.ServiceID); err != nil {
		return
	}
	if m.PartID != nil {
		m.Part = maintenance.Part{ID: *m.PartID, Type: kind.String, Name: name.String, Brand: brand.String, Model: model.String}.Label()
	}
	m.On, err = time.Parse(maintenance.DateLayout, on)
	return
}

// Measurements lists everything that was measured or set, oldest first.
func (s *Store) Measurements(ctx context.Context) ([]maintenance.Measured, error) {
	return collect(ctx, s.db, scanMeasured, selectMeasured+"ORDER BY coalesce(m.measured_on, v.done_on), m.id")
}

// SaveMeasurements saves what was measured on one day. There is one value a day
// for each name on a bike or part: saving it again corrects it.
func (s *Store) SaveMeasurements(ctx context.Context, c MeasureChange) (out []maintenance.Measured, err error) {
	c.Bike = strings.TrimSpace(c.Bike)
	switch {
	case len(c.List) == 0:
		return nil, errors.New("give at least one measurement")
	case c.Bike == "" && c.PartID == 0:
		return nil, errors.New("say which bike or part was measured")
	case c.PartID != 0 && c.PartType != "":
		return nil, errors.New("give the number of the part or its type, not both")
	}
	what := "save measurements of " + c.Bike
	if c.Remove {
		what = "remove measurements of " + c.Bike
	}
	if c.Bike == "" {
		what += fmt.Sprintf("part #%d", c.PartID)
	}
	err = s.inTx(ctx, what, func(tx *sql.Tx) error {
		var given *int64
		if c.PartID != 0 {
			given = &c.PartID
		}
		bikeID, err := aboutWhat(ctx, tx, c.Bike, given)
		if err != nil {
			return err
		}
		if c.PartType != "" {
			kind, err := maintenance.ParsePartType(c.PartType)
			if err != nil {
				return err
			}
			on, err := loadParts(ctx, tx, `WHERE p.type = ? AND p.id IN (
				SELECT u.part_id FROM part_uses u JOIN bikes b ON b.id = u.bike_id WHERE u.distance_km IS NULL AND b.name = ?)`, kind, c.Bike) // lent ones too
			if err != nil {
				return err
			}
			if len(on) != 1 {
				return fmt.Errorf("%d parts of type %s are on %s now; give part_id", len(on), kind, c.Bike)
			}
			given = &on[0].ID
		}
		for _, m := range c.List {
			m.What, m.Unit = strings.TrimSpace(m.What), strings.TrimSpace(m.Unit)
			if err := m.Validate(); err != nil {
				return err
			}
			part := given
			if part == nil {
				if part, err = measuredPart(ctx, tx, c.Bike, m.What, c.On); err != nil {
					return err
				}
			}
			saved, err := saveMeasured(ctx, tx, bikeID, part, c.On, m, c.Remove)
			if err != nil {
				return err
			}
			out = append(out, saved)
		}
		return nil
	})
	return out, err
}

func saveMeasured(ctx context.Context, tx *sql.Tx, bikeID any, partID *int64, on time.Time, m maintenance.Measurement, remove bool) (maintenance.Measured, error) {
	day := on.Format(maintenance.DateLayout)
	old, err := collect(ctx, tx, scanMeasured, selectMeasured+`WHERE m.work_id IS NULL AND m.measured_on = ? AND m.what = ? AND m.part_id IS ?
		AND (m.bike_id IS ? OR m.part_id IS NOT NULL)`, day, m.What, partID, bikeID)
	if err != nil {
		return maintenance.Measured{}, err
	}
	if remove {
		if len(old) == 0 {
			return maintenance.Measured{}, fmt.Errorf("%s on %s: %w; if it was saved with a service, use update_service", m.What, day, ErrNotFound)
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM measurements WHERE id = ?", old[0].ID)
		return old[0], err
	}
	var id any
	if len(old) > 0 {
		id = old[0].ID
	}
	var saved int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO measurements (id, bike_id, part_id, measured_on, what, value, unit) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET what = excluded.what, value = excluded.value, unit = excluded.unit RETURNING id`,
		id, bikeID, partID, day, m.What, m.Value, m.Unit).Scan(&saved); err != nil {
		return maintenance.Measured{}, err
	}
	found, err := collect(ctx, tx, scanMeasured, selectMeasured+"WHERE m.id = ?", saved)
	if err != nil || len(found) == 0 {
		return maintenance.Measured{}, err
	}
	return found[0], nil
}

// measuredPart finds the part that a measurement is about, if it was on the bike
// by then: the one that a job with a limit on it follows, or the one whose wear
// its name says it is.
func measuredPart(ctx context.Context, tx *sql.Tx, bike, what string, on time.Time) (*int64, error) {
	jobs, err := collect(ctx, tx, scanJob, selectJobs+"WHERE b.name = ? AND j.measure = ? AND j.part_type <> ''", bike, what)
	if err != nil {
		return nil, err
	}
	var kinds []string
	for _, j := range jobs {
		kinds = append(kinds, j.PartType)
	}
	if worn := maintenance.WornType(what); worn != "" {
		kinds = append(kinds, worn)
	}
	for _, kind := range kinds {
		p, err := fittedPart(ctx, tx, bike, maintenance.Slot{Type: kind})
		if err != nil {
			return nil, err
		}
		if p == nil {
			continue
		}
		if u, _ := p.Fitted(); u.FittedOn == nil || !on.Before(*u.FittedOn) {
			return &p.ID, nil
		}
	}
	return nil, nil
}
