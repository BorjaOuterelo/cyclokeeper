package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// PartChange edits a part's own details. Nil fields keep their value.
type PartChange struct {
	Name, Brand, Model, Notes *string
	WeightKg, ReplaceKm       *float64
	Retired                   *bool
}

func (c PartChange) apply(p *maintenance.Part) {
	for dst, v := range map[*string]*string{&p.Name: c.Name, &p.Brand: c.Brand, &p.Model: c.Model, &p.Notes: c.Notes} {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&p.WeightKg, c.WeightKg)
	set(&p.ReplaceKm, c.ReplaceKm)
	set(&p.Retired, c.Retired)
}

// PartRef names an existing part by ID, or describes a new one by type.
type PartRef struct {
	ID   int64
	Type string
	PartChange
}

// Fit puts a part on a bike.
type Fit struct {
	Part       PartRef
	Bike       string
	On         *time.Time // nil if unknown, such as parts the bike came with
	OdometerKm float64
	TrainerKm  *float64 // odometer of the bike's trainer, required if it has one and the part wears there
	// KeepPrevious shelves the part it replaces, to be used again. Otherwise
	// that part is retired.
	KeepPrevious bool
}

// FitPart puts a part on a bike and takes off the one of the same type, if any.
func (s *Store) FitPart(ctx context.Context, f Fit) (fitted maintenance.Part, replaced *maintenance.Part, err error) {
	if !(f.OdometerKm >= 0) {
		return fitted, nil, errors.New("odometer cannot be negative")
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		bikeID, bike, err := findBike(ctx, tx, f.Bike)
		if err != nil {
			return err
		}
		retired := false
		f.Part.Retired = &retired
		part, err := upsertPart(ctx, tx, f.Part)
		if err != nil {
			return err
		}
		if u, ok := part.Fitted(); ok {
			return fmt.Errorf("%s is already on %s; remove it first", part.Label(), u.Bike)
		}
		if err := refuseOnTrainer(ctx, tx, bike, part.Type); err != nil {
			return err
		}
		old, err := fittedPart(ctx, tx, bike, part.Type)
		if err != nil {
			return err
		}
		if old != nil {
			if f.On == nil {
				return fmt.Errorf("%s already has a %s, so the date of the change is required", bike, strings.ToLower(part.Type))
			}
			if err := closeUses(ctx, tx, *old, *f.On, f.OdometerKm, f.TrainerKm, !f.KeepPrevious); err != nil {
				return fmt.Errorf("%w; for a part used in the past, use add_past_part", err)
			}
			if replaced, err = onePart(ctx, tx, old.ID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO part_uses (part_id, bike_id, fitted_on, fitted_km) VALUES (?, ?, ?, ?)",
			part.ID, bikeID, dateOrNil(f.On), f.OdometerKm); err != nil {
			return err
		}
		if err := lendToTrainer(ctx, tx, part, bike, f.On, f.TrainerKm); err != nil {
			return err
		}
		p, err := onePart(ctx, tx, part.ID)
		if err == nil {
			fitted = *p
		}
		return err
	})
	return fitted, replaced, err
}

// RemovePart takes a part off its bike.
func (s *Store) RemovePart(ctx context.Context, id int64, on time.Time, odometerKm float64, trainerKm *float64, retire bool) (maintenance.Part, error) {
	return s.changePart(ctx, id, func(tx *sql.Tx, p maintenance.Part) error {
		return closeUses(ctx, tx, p, on, odometerKm, trainerKm, retire)
	})
}

// PastUse is a finished stretch of a part on a bike.
type PastUse struct {
	Part       PartRef
	Bike       string
	FittedOn   *time.Time
	RemovedOn  *time.Time
	DistanceKm float64
}

// AddPastUse records a finished use, creating the part if needed.
func (s *Store) AddPastUse(ctx context.Context, u PastUse) (out maintenance.Part, err error) {
	if !(u.DistanceKm >= 0) {
		return out, errors.New("distance cannot be negative")
	}
	if u.FittedOn != nil && u.RemovedOn != nil && u.RemovedOn.Before(*u.FittedOn) {
		return out, errors.New("the part cannot be removed before it was fitted")
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		bikeID, _, err := findBike(ctx, tx, u.Bike)
		if err != nil {
			return err
		}
		part, err := upsertPart(ctx, tx, u.Part)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO part_uses (part_id, bike_id, fitted_on, removed_on, distance_km)
			VALUES (?, ?, ?, ?, ?)`, part.ID, bikeID, dateOrNil(u.FittedOn), dateOrNil(u.RemovedOn), u.DistanceKm); err != nil {
			return err
		}
		p, err := onePart(ctx, tx, part.ID)
		if err == nil {
			out = *p
		}
		return err
	})
	return out, err
}

// UpdatePart edits a part's details.
func (s *Store) UpdatePart(ctx context.Context, id int64, c PartChange) (maintenance.Part, error) {
	return s.changePart(ctx, id, func(tx *sql.Tx, p maintenance.Part) error {
		if _, fitted := p.Fitted(); fitted && c.Retired != nil && *c.Retired {
			return fmt.Errorf("%s is still fitted; use remove_part", p.Label())
		}
		_, err := upsertPart(ctx, tx, PartRef{ID: id, PartChange: c})
		return err
	})
}

// DeletePart erases a part, its uses and the services logged on it.
func (s *Store) DeletePart(ctx context.Context, id int64) (gone maintenance.Part, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		p, err := onePart(ctx, tx, id)
		if err != nil {
			return err
		}
		gone = *p
		_, err = tx.ExecContext(ctx, "DELETE FROM parts WHERE id = ?", id)
		return err
	})
	return gone, err
}

// Parts lists every part with its uses.
func (s *Store) Parts(ctx context.Context) ([]maintenance.Part, error) {
	return loadParts(ctx, s.db, "")
}

// PartServices lists the services logged on parts, oldest first.
func (s *Store) PartServices(ctx context.Context) ([]maintenance.Service, error) {
	return collect(ctx, s.db, scanService, selectServices+"WHERE s.part_id IS NOT NULL ORDER BY s.done_on, s.id")
}

func (s *Store) changePart(ctx context.Context, id int64, fn func(*sql.Tx, maintenance.Part) error) (out maintenance.Part, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		p, err := onePart(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := fn(tx, *p); err != nil {
			return err
		}
		if p, err = onePart(ctx, tx, id); err == nil {
			out = *p
		}
		return err
	})
	return out, err
}

// upsertPart creates the part, or applies the change to an existing one.
func upsertPart(ctx context.Context, tx *sql.Tx, ref PartRef) (maintenance.Part, error) {
	var p maintenance.Part
	if ref.ID != 0 {
		found, err := onePart(ctx, tx, ref.ID)
		if err != nil {
			return p, err
		}
		p = *found
	} else {
		kind, err := maintenance.ParsePartType(ref.Type)
		if err != nil {
			return p, err
		}
		p.Type = kind
	}
	ref.apply(&p)
	if err := p.Validate(); err != nil {
		return p, err
	}
	var id any
	if p.ID != 0 {
		id = p.ID
	}
	err := tx.QueryRowContext(ctx, `
		INSERT INTO parts (id, type, name, brand, model, notes, weight_kg, replace_km, retired)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, brand = excluded.brand, model = excluded.model,
			notes = excluded.notes, weight_kg = excluded.weight_kg, replace_km = excluded.replace_km, retired = excluded.retired
		RETURNING id`,
		id, p.Type, p.Name, p.Brand, p.Model, p.Notes, p.WeightKg, p.ReplaceKm, p.Retired).Scan(&p.ID)
	return p, err
}

// closeUses takes a part off its bike, and off the trainer that bike is used on.
func closeUses(ctx context.Context, tx *sql.Tx, p maintenance.Part, on time.Time, odometerKm float64, trainerKm *float64, retire bool) error {
	if _, ok := p.Fitted(); !ok {
		return fmt.Errorf("%s is not on a bike", p.Label())
	}
	now, err := p.At(odometerKm, trainerKm)
	if err != nil {
		return err
	}
	for _, u := range p.Uses {
		if u.DistanceKm != nil {
			continue
		}
		if err := closeUse(ctx, tx, p, u, on, *now.Get(u.Bike)); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "UPDATE parts SET retired = ? WHERE id = ?", retire, p.ID)
	return err
}

func closeUse(ctx context.Context, tx *sql.Tx, p maintenance.Part, u maintenance.Use, on time.Time, odometerKm float64) error {
	if u.FittedOn != nil && on.Before(*u.FittedOn) {
		return fmt.Errorf("%s was only fitted to %s on %s", p.Label(), u.Bike, u.FittedOn.Format(maintenance.DateLayout))
	}
	if !(odometerKm >= *u.FittedKm) {
		return fmt.Errorf("%s was fitted to %s at %.1f km, so it cannot come off at %.1f km", p.Label(), u.Bike, *u.FittedKm, odometerKm)
	}
	_, err := tx.ExecContext(ctx, "UPDATE part_uses SET removed_on = ?, distance_km = ? WHERE id = ?",
		on.Format(maintenance.DateLayout), odometerKm-*u.FittedKm, u.ID)
	return err
}

// attachPart works out which part a service was done on, and its km then.
func attachPart(ctx context.Context, tx *sql.Tx, job maintenance.Job, v *maintenance.Service) error {
	var p *maintenance.Part
	var err error
	if v.PartID != nil {
		if p, err = onePart(ctx, tx, *v.PartID); err != nil {
			return err
		}
		if p.Type != job.PartType {
			return fmt.Errorf("%s is not a %s", p.Label(), strings.ToLower(job.PartType))
		}
	} else if p, err = fittedPart(ctx, tx, job.Bike, job.PartType); err != nil {
		return err
	} else if p == nil {
		return fmt.Errorf("no %s is fitted to %s; use fit_part first or give part_id", strings.ToLower(job.PartType), job.Bike)
	}
	v.PartID, v.Part = &p.ID, p.Label()
	if v.PartKm != nil {
		if !(*v.PartKm >= 0) {
			return errors.New("part_km cannot be negative")
		}
		return nil
	}

	// The part's km can be worked out only for its latest stretch.
	u, fitted := p.Fitted()
	since := u.FittedOn
	if !fitted && len(p.Uses) > 0 {
		since = p.Uses[len(p.Uses)-1].RemovedOn
	}
	if since != nil && v.DoneOn.Before(*since) {
		return fmt.Errorf("%s has been used since then, so give part_km: its total km on that day", p.Label())
	}
	if fitted && v.OdometerKm == nil {
		return fmt.Errorf("the odometer of %s when it was done is required", u.Bike)
	}
	var now maintenance.Odometers
	if fitted {
		if now, err = p.At(*v.OdometerKm, v.TrainerKm); err != nil {
			return err
		}
	}
	km, err := p.Km(now)
	v.PartKm = &km
	return err
}

func fittedPart(ctx context.Context, tx *sql.Tx, bike, kind string) (*maintenance.Part, error) {
	parts, err := loadParts(ctx, tx, `WHERE p.type = ? AND p.id IN (
		SELECT u.part_id FROM part_uses u JOIN bikes b ON b.id = u.bike_id WHERE u.distance_km IS NULL AND NOT u.borrowed AND b.name = ?)`, kind, bike)
	if err != nil || len(parts) == 0 {
		return nil, err
	}
	return &parts[0], nil
}

func onePart(ctx context.Context, q querier, id int64) (*maintenance.Part, error) {
	parts, err := loadParts(ctx, q, "WHERE p.id = ?", id)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("part %d: %w", id, ErrNotFound)
	}
	return &parts[0], nil
}

func loadParts(ctx context.Context, q querier, where string, args ...any) ([]maintenance.Part, error) {
	parts, err := collect(ctx, q, func(r *sql.Rows) (p maintenance.Part, err error) {
		err = r.Scan(&p.ID, &p.Type, &p.Name, &p.Brand, &p.Model, &p.Notes, &p.WeightKg, &p.ReplaceKm, &p.Retired)
		return
	}, `SELECT p.id, p.type, p.name, p.brand, p.model, p.notes, p.weight_kg, p.replace_km, p.retired
		FROM parts p `+where+` ORDER BY p.type, p.id`, args...)
	if err != nil {
		return nil, err
	}
	type use struct {
		partID int64
		maintenance.Use
	}
	// Uses without a date come first: those parts were there from the start.
	uses, err := collect(ctx, q, func(r *sql.Rows) (u use, err error) {
		var fitted, removed sql.NullString
		if err = r.Scan(&u.partID, &u.ID, &u.Bike, &fitted, &u.FittedKm, &removed, &u.DistanceKm, &u.Borrowed); err != nil {
			return
		}
		if u.FittedOn, err = parseDate(fitted); err != nil {
			return
		}
		u.RemovedOn, err = parseDate(removed)
		return
	}, `SELECT u.part_id, u.id, b.name, u.fitted_on, u.fitted_km, u.removed_on, u.distance_km, u.borrowed
		FROM part_uses u JOIN bikes b ON b.id = u.bike_id
		ORDER BY u.distance_km IS NULL, u.fitted_on, u.removed_on, u.id`)
	if err != nil {
		return nil, err
	}
	for _, u := range uses {
		if i := slices.IndexFunc(parts, func(p maintenance.Part) bool { return p.ID == u.partID }); i >= 0 {
			parts[i].Uses = append(parts[i].Uses, u.Use)
		}
	}
	return parts, nil
}

func dateOrNil(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Format(maintenance.DateLayout)
}

func parseDate(s sql.NullString) (*time.Time, error) {
	if !s.Valid {
		return nil, nil
	}
	t, err := time.Parse(maintenance.DateLayout, s.String)
	return &t, err
}
