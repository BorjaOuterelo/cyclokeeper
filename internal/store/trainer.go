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

// Trainer is an indoor trainer, listed as a bike of its own, and the bike used on it.
type Trainer struct {
	Trainer, Bike string
}

// Trainers lists the trainers that have a bike.
func (s *Store) Trainers(ctx context.Context) ([]Trainer, error) {
	return listTrainers(ctx, s.db)
}

func listTrainers(ctx context.Context, q querier) ([]Trainer, error) {
	return collect(ctx, q, func(r *sql.Rows) (t Trainer, err error) {
		err = r.Scan(&t.Trainer, &t.Bike)
		return
	}, "SELECT t.name, b.name FROM bikes t JOIN bikes b ON b.id = t.trainer_for ORDER BY t.name")
}

// SetTrainer says which bike is used on a trainer from a day on. The parts of
// that bike that work indoors then also count the trainer's km. An empty bike
// ends it.
func (s *Store) SetTrainer(ctx context.Context, trainer, bike string, on time.Time, trainerKm float64) error {
	if !(trainerKm >= 0) {
		return errors.New("odometer cannot be negative")
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		trainerID, trainer, err := findBike(ctx, tx, trainer)
		if err != nil {
			return err
		}
		links, err := listTrainers(ctx, tx)
		if err != nil {
			return err
		}
		linked := false
		for _, l := range links {
			linked = linked || l.Trainer == trainer
		}
		if !linked && strings.TrimSpace(bike) == "" {
			return fmt.Errorf("no bike is set for %s", trainer)
		}
		if linked {
			if err := returnFromTrainer(ctx, tx, trainerID, trainer, on, trainerKm); err != nil {
				return err
			}
		}
		if strings.TrimSpace(bike) == "" {
			return nil
		}

		bikeID, bike, err := findBike(ctx, tx, bike)
		if err != nil {
			return err
		}
		if bikeID == trainerID {
			return errors.New("the trainer and the bike must be different")
		}
		for _, l := range links {
			switch {
			case l.Trainer == bike:
				return fmt.Errorf("%s is a trainer itself", bike)
			case l.Bike == trainer:
				return fmt.Errorf("%s is used on the trainer %s, so it cannot be a trainer", trainer, l.Trainer)
			case l.Bike == bike && l.Trainer != trainer:
				return fmt.Errorf("%s is already used on %s; end that first", bike, l.Trainer)
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE bikes SET trainer_for = ? WHERE id = ?", bikeID, trainerID); err != nil {
			return err
		}
		parts, err := loadParts(ctx, tx, "")
		if err != nil {
			return err
		}
		for _, p := range parts {
			u, fitted := p.Fitted()
			if !fitted || !maintenance.WornOnTrainer(p.Type) {
				continue
			}
			if u.Bike == trainer {
				return fmt.Errorf("%s has its own %s (part %d), but it would use the one on %s; remove it first", trainer, strings.ToLower(p.Type), p.ID, bike)
			}
			if u.Bike != bike {
				continue
			}
			if u.FittedOn != nil && on.Before(*u.FittedOn) {
				return fmt.Errorf("%s was only fitted to %s on %s; use that day or later", p.Label(), bike, u.FittedOn.Format(maintenance.DateLayout))
			}
			if err := lendToTrainer(ctx, tx, p, bike, &on, &trainerKm); err != nil {
				return err
			}
		}
		return nil
	})
}

// lendToTrainer opens a second use, on the trainer of the bike, for a part that
// works there. It does nothing for other parts and for bikes without a trainer.
func lendToTrainer(ctx context.Context, tx *sql.Tx, p maintenance.Part, bike string, on *time.Time, trainerKm *float64) error {
	if !maintenance.WornOnTrainer(p.Type) {
		return nil
	}
	links, err := listTrainers(ctx, tx)
	if err != nil {
		return err
	}
	for _, l := range links {
		if l.Bike != bike {
			continue
		}
		if trainerKm == nil {
			return fmt.Errorf("%s is also used on the trainer %s, so trainer_odometer_km is required: the total km of %s at that moment", bike, l.Trainer, l.Trainer)
		}
		if !(*trainerKm >= 0) {
			return errors.New("odometer cannot be negative")
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO part_uses (part_id, bike_id, fitted_on, fitted_km, borrowed)
			SELECT ?, id, ?, ?, 1 FROM bikes WHERE name = ?`, p.ID, dateOrNil(on), *trainerKm, l.Trainer)
		return err
	}
	return nil
}

func returnFromTrainer(ctx context.Context, tx *sql.Tx, trainerID int64, trainer string, on time.Time, trainerKm float64) error {
	parts, err := loadParts(ctx, tx, "")
	if err != nil {
		return err
	}
	for _, p := range parts {
		for _, u := range p.Uses {
			if u.Borrowed && u.DistanceKm == nil && u.Bike == trainer {
				if err := closeUse(ctx, tx, p, u, on, trainerKm); err != nil {
					return err
				}
			}
		}
	}
	_, err = tx.ExecContext(ctx, "UPDATE bikes SET trainer_for = NULL WHERE id = ?", trainerID)
	return err
}

// refuseOnTrainer stops a trainer from getting its own copy of a part, or a job
// on a part, that belongs to the bike used on it.
func refuseOnTrainer(ctx context.Context, tx *sql.Tx, bike, partType string) error {
	if !maintenance.WornOnTrainer(partType) {
		return nil
	}
	links, err := listTrainers(ctx, tx)
	if err != nil {
		return err
	}
	for _, l := range links {
		if l.Trainer == bike {
			return fmt.Errorf("%s is a trainer that uses the %s of %s; use %s instead", bike, strings.ToLower(partType), l.Bike, l.Bike)
		}
	}
	return nil
}
