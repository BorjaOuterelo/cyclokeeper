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

// Share says that a bike's part of one type is also used on another bike, such
// as the chain on an indoor trainer or one pair of pedals on two bikes. Whichever
// part of that type the bike has then counts the km of both.
type Share struct {
	Bike, With, PartType string
}

// Many different things are Other, so nothing can go by that type alone.
var errNotOther = errors.New("this goes by the type of part, and Other parts have nothing in common; use a type of its own, or count the km of the bike")

// Shares lists what is shared.
func (s *Store) Shares(ctx context.Context) ([]Share, error) {
	return listShares(ctx, s.db)
}

func listShares(ctx context.Context, q querier) ([]Share, error) {
	return collect(ctx, q, func(r *sql.Rows) (s Share, err error) {
		err = r.Scan(&s.Bike, &s.With, &s.PartType)
		return
	}, `SELECT b.name, w.name, s.part_type FROM shares s JOIN bikes b ON b.id = s.bike_id JOIN bikes w ON w.id = s.with_id
		ORDER BY b.name, w.name, s.part_type`)
}

// ShareParts makes the parts of these types on bike count the km of with too,
// from a day on. Types already shared between the two stay as they are.
func (s *Store) ShareParts(ctx context.Context, bike, with string, types []string, on time.Time, withKm float64) error {
	if !(withKm >= 0) {
		return errors.New("odometer cannot be negative")
	}
	if len(types) == 0 {
		return errors.New("say which types of part are shared")
	}
	return s.inOdometerTx(ctx, fmt.Sprintf("share parts of %s with %s", bike, with), func(tx *sql.Tx) error {
		bikeID, bike, err := findBike(ctx, tx, bike)
		if err != nil {
			return err
		}
		withID, with, err := findBike(ctx, tx, with)
		if err != nil {
			return err
		}
		if bikeID == withID {
			return errors.New("a bike cannot share parts with itself")
		}
		for _, kind := range types {
			if kind, err = maintenance.ParsePartType(kind); err != nil {
				return err
			}
			if kind == maintenance.Other {
				return errNotOther
			}
			shares, err := listShares(ctx, tx)
			if err != nil {
				return err
			}
			known := false
			for _, sh := range shares {
				switch {
				case sh.PartType != kind:
				case sh.With == with && sh.Bike == bike:
					known = true
				case sh.With == with:
					return fmt.Errorf("%s already uses the %s of %s; stop that first", with, strings.ToLower(kind), sh.Bike)
				case sh.With == bike:
					return fmt.Errorf("%s uses the %s of %s, so share it from %s", bike, strings.ToLower(kind), sh.Bike, sh.Bike)
				case sh.Bike == with:
					return fmt.Errorf("%s shares its own %s with %s; stop that first", with, strings.ToLower(kind), sh.With)
				}
			}
			if known {
				continue
			}
			if own, err := fittedPart(ctx, tx, with, maintenance.Slot{Type: kind}); err != nil {
				return err
			} else if own != nil {
				return fmt.Errorf("%s has its own %s, %s; remove it first", with, strings.ToLower(kind), own.Label())
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO shares (part_type, bike_id, with_id) VALUES (?, ?, ?)", kind, bikeID, withID); err != nil {
				return err
			}
			part, err := fittedPart(ctx, tx, bike, maintenance.Slot{Type: kind})
			if err != nil {
				return err
			}
			if part == nil {
				continue
			}
			if u, _ := part.Fitted(); u.FittedOn != nil && on.Before(*u.FittedOn) {
				return fmt.Errorf("%s was only fitted to %s on %s; use that day or later", part.Label(), bike, u.FittedOn.Format(maintenance.DateLayout))
			}
			if err := openBorrowed(ctx, tx, *part, with, &on, withKm); err != nil {
				return err
			}
		}
		return nil
	})
}

// StopSharing ends it for these types, or for all if there are none given.
func (s *Store) StopSharing(ctx context.Context, bike, with string, types []string, on time.Time, withKm float64) error {
	return s.inOdometerTx(ctx, fmt.Sprintf("stop sharing parts of %s with %s", bike, with), func(tx *sql.Tx) error {
		_, bike, err := findBike(ctx, tx, bike)
		if err != nil {
			return err
		}
		withID, with, err := findBike(ctx, tx, with)
		if err != nil {
			return err
		}
		shares, err := listShares(ctx, tx)
		if err != nil {
			return err
		}
		shared := map[string]bool{}
		for _, sh := range shares {
			if sh.Bike == bike && sh.With == with {
				shared[sh.PartType] = true
			}
		}
		if len(types) == 0 {
			for kind := range shared {
				types = append(types, kind)
			}
		}
		if len(types) == 0 {
			return fmt.Errorf("%s shares nothing with %s", bike, with)
		}
		for _, kind := range types {
			if kind, err = maintenance.ParsePartType(kind); err != nil {
				return err
			}
			if !shared[kind] {
				return fmt.Errorf("%s does not share its %s with %s", bike, strings.ToLower(kind), with)
			}
			part, err := fittedPart(ctx, tx, bike, maintenance.Slot{Type: kind})
			if err != nil {
				return err
			}
			if part != nil {
				for _, u := range part.Uses {
					if u.Borrowed && u.DistanceKm == nil && u.Bike == with {
						if err := closeUse(ctx, tx, *part, u, on, withKm, ""); err != nil {
							return err
						}
					}
				}
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM shares WHERE part_type = ? AND with_id = ?", kind, withID); err != nil {
				return err
			}
		}
		return nil
	})
}

// lend opens a second use of a part on every bike that shares its type.
func lend(ctx context.Context, tx *sql.Tx, p maintenance.Part, bike string, on *time.Time, others maintenance.Odometers) error {
	shares, err := listShares(ctx, tx)
	if err != nil {
		return err
	}
	for _, sh := range shares {
		if sh.Bike != bike || sh.PartType != p.Type {
			continue
		}
		km := others.Get(sh.With)
		if km == nil {
			return fmt.Errorf("%s shares its %s with %s, so give the odometer of %s at that moment in other_odometers", bike, strings.ToLower(p.Type), sh.With, sh.With)
		}
		if !(*km >= 0) {
			return errors.New("odometer cannot be negative")
		}
		if err := openBorrowed(ctx, tx, p, sh.With, on, *km); err != nil {
			return err
		}
	}
	return nil
}

func openBorrowed(ctx context.Context, tx *sql.Tx, p maintenance.Part, bike string, on *time.Time, km float64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO part_uses (part_id, type, bike_id, fitted_on, fitted_km, borrowed)
		SELECT ?, ?, id, ?, ?, 1 FROM bikes WHERE name = ?`, p.ID, p.Type, dateOrNil(on), km, bike)
	return err
}

// refuseBorrowed stops a bike from getting its own copy of a part, or a job on a
// part, that belongs to the bike it borrows from.
func refuseBorrowed(ctx context.Context, tx *sql.Tx, bike, partType string) error {
	shares, err := listShares(ctx, tx)
	if err != nil {
		return err
	}
	for _, sh := range shares {
		if sh.With == bike && sh.PartType == partType {
			return fmt.Errorf("%s uses the %s of %s; use %s instead", bike, strings.ToLower(partType), sh.Bike, sh.Bike)
		}
	}
	return nil
}
