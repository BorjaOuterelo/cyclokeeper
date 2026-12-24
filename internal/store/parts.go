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
	Name, Brand, Model, Notes, Set, Seller, Serial *string
	WeightKg, ReplaceKm, Price                     *float64
	Retired                                        *bool
	BoughtOn, WarrantyUntil                        *time.Time
	BilledIn                                       *int64   // the visit whose bill has the price
	Clear                                          []string // fields to empty: price, bought_on, warranty_until, billed_in
}

func (c PartChange) apply(p *maintenance.Part) error {
	if err := clearFields(c.Clear, map[string]func(){
		"price":          func() { p.Price = nil },
		"bought_on":      func() { p.BoughtOn = nil },
		"warranty_until": func() { p.WarrantyUntil = nil },
		"billed_in":      func() { p.BilledIn = nil },
	}); err != nil {
		return err
	}
	for dst, v := range map[*string]*string{&p.Name: c.Name, &p.Brand: c.Brand, &p.Model: c.Model, &p.Notes: c.Notes, &p.Set: c.Set, &p.Seller: c.Seller, &p.Serial: c.Serial} {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&p.WeightKg, c.WeightKg)
	set(&p.ReplaceKm, c.ReplaceKm)
	set(&p.Retired, c.Retired)
	give(&p.Price, c.Price)
	give(&p.BoughtOn, c.BoughtOn)
	give(&p.WarrantyUntil, c.WarrantyUntil)
	give(&p.BilledIn, c.BilledIn)
	return nil
}

// PartRef names an existing part by ID, or describes a new one by type or by
// another part just like it.
type PartRef struct {
	ID     int64
	Type   string
	SameAs int64
	PartChange
}

// Fit puts a part on a bike.
type Fit struct {
	Part       PartRef
	Bike       string
	On         *time.Time // nil if unknown, such as parts the bike came with
	OdometerKm float64
	// Others are the odometers at that moment of bikes that share the part, and
	// of the bike it comes from if it moves.
	Others maintenance.Odometers
	// KeepPrevious shelves the part it replaces, to be used again. Otherwise
	// that part is retired.
	KeepPrevious   bool
	PreviousReason string // why the part it replaces came off
}

// FitPart puts a part on a bike and takes off the one of the same type, if any.
func (s *Store) FitPart(ctx context.Context, f Fit) (fitted maintenance.Part, replaced *maintenance.Part, err error) {
	err = s.inOdometerTx(ctx, "fit part on "+f.Bike, func(tx *sql.Tx) (err error) {
		fitted, replaced, err = fitOne(ctx, tx, f)
		return err
	})
	return fitted, replaced, err
}

func fitOne(ctx context.Context, tx *sql.Tx, f Fit) (fitted maintenance.Part, replaced *maintenance.Part, err error) {
	if !(f.OdometerKm >= 0) {
		return fitted, nil, errors.New("odometer cannot be negative")
	}
	reason, err := maintenance.ParseReason(f.PreviousReason)
	if err != nil {
		return fitted, nil, err
	}
	if reason == "" && f.KeepPrevious {
		reason = "swapped"
	}
	bikeID, bike, err := findBike(ctx, tx, f.Bike)
	if err != nil {
		return fitted, nil, err
	}
	now := withBike(f.Others, bike, &f.OdometerKm)
	retired := false
	f.Part.Retired = &retired
	part, err := upsertPart(ctx, tx, f.Part)
	if err != nil {
		return fitted, nil, err
	}
	if err := refuseBorrowed(ctx, tx, bike, part.Type); err != nil {
		return fitted, nil, err
	}
	if u, ok := part.Fitted(); ok {
		if u.Bike == bike && part.As(u).Type == part.Type {
			return fitted, nil, fmt.Errorf("%s is already on %s", part.Label(), bike)
		}
		if f.On == nil || now.Get(u.Bike) == nil {
			return fitted, nil, fmt.Errorf("%s is on %s; to move it, give the date and the odometer of %s in other_odometers", part.Label(), u.Bike, u.Bike)
		}
		if err := closeUses(ctx, tx, part, *f.On, now, false, "swapped"); err != nil {
			return fitted, nil, err
		}
	}
	old, err := fittedPart(ctx, tx, bike, part.Slot())
	if err != nil {
		return fitted, nil, err
	}
	if old != nil {
		if f.On == nil {
			return fitted, nil, fmt.Errorf("%s already has a %s, so the date of the change is required", bike, strings.ToLower(part.Type))
		}
		if err := closeUses(ctx, tx, *old, *f.On, now, !f.KeepPrevious, reason); err != nil {
			return fitted, nil, fmt.Errorf("%w; for a part used in the past, use add_past_part", err)
		}
		if replaced, err = onePart(ctx, tx, old.ID); err != nil {
			return fitted, nil, err
		}
		// A new tyre on a winter wheel belongs to the winter wheels.
		if !f.KeepPrevious && old.Set != "" && part.Set == "" {
			if _, err := tx.ExecContext(ctx, "UPDATE parts SET set_name = ? WHERE id = ?", old.Set, part.ID); err != nil {
				return fitted, nil, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO part_uses (part_id, type, bike_id, fitted_on, fitted_km) VALUES (?, ?, ?, ?, ?)",
		part.ID, part.Type, bikeID, dateOrNil(f.On), f.OdometerKm); err != nil {
		return fitted, nil, err
	}
	if err := lend(ctx, tx, part, bike, f.On, f.Others); err != nil {
		return fitted, nil, err
	}
	p, err := onePart(ctx, tx, part.ID)
	if err != nil {
		return fitted, nil, err
	}
	return *p, replaced, nil
}

// SetFit puts a set of parts on a bike.
type SetFit struct {
	Set, Bike  string
	On         time.Time
	OdometerKm float64
	Others     maintenance.Odometers // as in Fit
	PartIDs    []int64               // parts to give the name of the set first
}

// FitSet puts every part of a set, such as winter wheels with their tyres and
// cassette, on a bike. What they replace goes to the shelf, along with the rest
// of the set that was on.
func (s *Store) FitSet(ctx context.Context, f SetFit) (fitted, removed []maintenance.Part, err error) {
	set, bike, on, odometerKm, others := strings.TrimSpace(f.Set), f.Bike, f.On, f.OdometerKm, f.Others
	if set == "" {
		return nil, nil, errors.New("give the set a name, such as Winter wheels")
	}
	err = s.inOdometerTx(ctx, fmt.Sprintf("fit set %q on %s", set, bike), func(tx *sql.Tx) error {
		_, bike, err := findBike(ctx, tx, bike)
		if err != nil {
			return err
		}
		for _, id := range f.PartIDs {
			p, err := onePart(ctx, tx, id)
			if err != nil {
				return err
			}
			if p.Set != "" && !strings.EqualFold(p.Set, set) {
				return fmt.Errorf("%s is in set %q; take it out with update_part first", p.Label(), p.Set)
			}
			if p.Retired {
				return fmt.Errorf("%s is retired; bring it back with update_part first", p.Label())
			}
			if _, err := tx.ExecContext(ctx, "UPDATE parts SET set_name = ? WHERE id = ?", set, id); err != nil {
				return err
			}
		}
		all, err := loadParts(ctx, tx, "WHERE NOT p.retired")
		if err != nil {
			return err
		}
		member := map[maintenance.Slot]maintenance.Part{}
		var known []string
		for _, p := range all {
			if p.Set != "" && !slices.Contains(known, p.Set) {
				known = append(known, p.Set)
			}
			if !strings.EqualFold(p.Set, set) {
				continue
			}
			if twin, ok := member[p.Slot()]; ok {
				return fmt.Errorf("set %q has two of the same type: %s and %s", set, twin.Label(), p.Label())
			}
			member[p.Slot()] = p
		}
		if len(member) == 0 {
			return fmt.Errorf("set %q: %w; known sets: %s", set, ErrNotFound, strings.Join(known, ", "))
		}
		onBike := func(p maintenance.Part) bool { u, ok := p.Fitted(); return ok && u.Bike == bike }
		leaving := map[string]bool{} // sets that come off
		for _, p := range all {
			if m, ok := member[p.Slot()]; ok && onBike(p) && m.ID != p.ID && p.Set != "" {
				leaving[strings.ToLower(p.Set)] = true
			}
		}
		now := withBike(others, bike, &odometerKm)
		for _, p := range all {
			m, replacedByMember := member[p.Slot()]
			comesOff := (replacedByMember && m.ID != p.ID) || leaving[strings.ToLower(p.Set)]
			if !onBike(p) || strings.EqualFold(p.Set, set) || !comesOff {
				continue
			}
			if err := closeUses(ctx, tx, p, on, now, false, "swapped"); err != nil {
				return err
			}
			off, err := onePart(ctx, tx, p.ID)
			if err != nil {
				return err
			}
			removed = append(removed, *off)
		}
		for _, p := range all {
			if member[p.Slot()].ID != p.ID || onBike(p) {
				continue
			}
			f, _, err := fitOne(ctx, tx, Fit{Part: PartRef{ID: p.ID}, Bike: bike, On: &on, OdometerKm: odometerKm, Others: others})
			if err != nil {
				return err
			}
			fitted = append(fitted, f)
		}
		if len(fitted) == 0 {
			return fmt.Errorf("set %q is already on %s", set, bike)
		}
		return nil
	})
	return fitted, removed, err
}

// RemovePart takes a part off its bike.
func (s *Store) RemovePart(ctx context.Context, id int64, on time.Time, odometerKm float64, others maintenance.Odometers, retire bool, reason string) (maintenance.Part, error) {
	reason, err := maintenance.ParseReason(reason)
	if err != nil {
		return maintenance.Part{}, err
	}
	return s.changePart(ctx, "remove", id, func(tx *sql.Tx, p maintenance.Part) error {
		u, _ := p.Fitted()
		return closeUses(ctx, tx, p, on, withBike(others, u.Bike, &odometerKm), retire, reason)
	})
}

// PastUse is a finished stretch of a part on a bike.
type PastUse struct {
	Part       PartRef
	Bike       string
	FittedOn   *time.Time
	RemovedOn  *time.Time
	DistanceKm float64
	Reason     string
}

// AddPastUse records a finished use, creating the part if needed.
func (s *Store) AddPastUse(ctx context.Context, u PastUse) (out maintenance.Part, err error) {
	err = s.inTx(ctx, "add past part on "+u.Bike, func(tx *sql.Tx) (err error) {
		out, err = addPast(ctx, tx, u)
		return err
	})
	return out, err
}

func addPast(ctx context.Context, tx *sql.Tx, u PastUse) (out maintenance.Part, err error) {
	if !(u.DistanceKm >= 0) {
		return out, errors.New("distance cannot be negative")
	}
	if u.FittedOn != nil && u.RemovedOn != nil && u.RemovedOn.Before(*u.FittedOn) {
		return out, errors.New("the part cannot be removed before it was fitted")
	}
	reason, err := maintenance.ParseReason(u.Reason)
	if err != nil {
		return out, err
	}
	bikeID, _, err := findBike(ctx, tx, u.Bike)
	if err != nil {
		return out, err
	}
	part, err := upsertPart(ctx, tx, u.Part)
	if err != nil {
		return out, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO part_uses (part_id, type, bike_id, fitted_on, removed_on, distance_km, reason)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, part.ID, part.Type, bikeID, dateOrNil(u.FittedOn), dateOrNil(u.RemovedOn), u.DistanceKm, reason); err != nil {
		return out, err
	}
	if err := settleType(ctx, tx, part.ID); err != nil {
		return out, err
	}
	p, err := onePart(ctx, tx, part.ID)
	if err != nil {
		return out, err
	}
	return *p, nil
}

// ImportedPart is one line of a parts list from elsewhere.
type ImportedPart struct {
	PastUse      // the bike is filled in by ImportParts
	Current bool // on the bike now, having done DistanceKm
	Spare   bool // new on the shelf, and never on a bike
}

// ImportParts brings in a whole list for one bike, or nothing if a line is wrong.
// The odometer at which a part went on is worked out from its km, which are
// rarely exact, so one that does not agree with the log is not refused.
func (s *Store) ImportParts(ctx context.Context, bike string, odometerKm float64, others maintenance.Odometers, list []ImportedPart) (out []maintenance.Part, err error) {
	if len(list) == 0 {
		return nil, errors.New("the list is empty")
	}
	err = s.inTx(ctx, fmt.Sprintf("import %d parts to %s", len(list), bike), func(tx *sql.Tx) error {
		for i, l := range list {
			l.Bike = bike
			p, err := importOne(ctx, tx, l, odometerKm, others)
			if err != nil {
				return fmt.Errorf("line %d (%s %s %s), nothing was imported: %w", i+1, l.Part.Type, deref(l.Part.Brand), deref(l.Part.Model), err)
			}
			out = append(out, p)
		}
		return nil
	})
	return out, err
}

func importOne(ctx context.Context, tx *sql.Tx, l ImportedPart, odometerKm float64, others maintenance.Odometers) (maintenance.Part, error) {
	if l.Spare {
		return addSpare(ctx, tx, l)
	}
	if !l.Current {
		return addPast(ctx, tx, l.PastUse)
	}
	if l.RemovedOn != nil || l.Reason != "" {
		return maintenance.Part{}, errors.New("a part that is on the bike now has no removal date or reason")
	}
	if !(l.DistanceKm >= 0 && l.DistanceKm <= odometerKm) {
		return maintenance.Part{}, fmt.Errorf("its distance must be between 0 and the bike's %.1f km", odometerKm)
	}
	kind, err := maintenance.ParsePartType(l.Part.Type)
	if err != nil {
		return maintenance.Part{}, err
	}
	place := maintenance.Part{Type: kind, Name: deref(l.Part.Name)}.Slot()
	if there, err := fittedPart(ctx, tx, l.Bike, place); err != nil {
		return maintenance.Part{}, err
	} else if there != nil {
		return *there, fmt.Errorf("%s is already on the bike", there.Label())
	}
	p, _, err := fitOne(ctx, tx, Fit{Part: l.Part, Bike: l.Bike, On: l.FittedOn, OdometerKm: odometerKm - l.DistanceKm, Others: others})
	return p, err
}

func addSpare(ctx context.Context, tx *sql.Tx, l ImportedPart) (out maintenance.Part, err error) {
	if l.Current || l.DistanceKm != 0 || l.FittedOn != nil || l.RemovedOn != nil || l.Reason != "" {
		return out, errors.New("a new spare was never on a bike, so it has no km, dates or reason")
	}
	bikeID, _, err := findBike(ctx, tx, l.Bike)
	if err != nil {
		return out, err
	}
	retired := false
	l.Part.Retired = &retired
	part, err := upsertPart(ctx, tx, l.Part)
	if err != nil {
		return out, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE parts SET for_bike_id = ? WHERE id = ?", bikeID, part.ID); err != nil {
		return out, err
	}
	p, err := onePart(ctx, tx, part.ID)
	if err != nil {
		return out, err
	}
	return *p, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// UseChange corrects one stretch of a part. Nil fields keep their value.
type UseChange struct {
	FittedOn, RemovedOn *time.Time
	FittedKm            *float64 // only while the part is on the bike
	DistanceKm          *float64 // only for a finished stretch
	Reason              *string
	Type                *string  // the other end of the bike, such as Rear Tire for a Front Tire
	Clear               []string // fields to empty: fitted_on, removed_on
}

// UpdateUse corrects a stretch entered wrong. Services logged on the part after
// it keep their distance to today, so nothing becomes due by accident.
func (s *Store) UpdateUse(ctx context.Context, partID, useID int64, c UseChange) (maintenance.Part, error) {
	return s.changePart(ctx, "correct use of", partID, func(tx *sql.Tx, p maintenance.Part) error {
		i := slices.IndexFunc(p.Uses, func(u maintenance.Use) bool { return u.ID == useID })
		if i < 0 {
			return fmt.Errorf("use %d of %s: %w", useID, p.Label(), ErrNotFound)
		}
		u := p.Uses[i]
		var before float64
		for _, past := range p.Uses[:i] {
			if past.DistanceKm != nil {
				before += *past.DistanceKm
			}
		}
		if u.DistanceKm == nil && slices.Contains(c.Clear, "removed_on") {
			return fmt.Errorf("%s is still on %s and has no removal date; use remove_part to take it off", p.Label(), u.Bike)
		}
		if err := clearFields(c.Clear, map[string]func(){
			"fitted_on":  func() { u.FittedOn = nil },
			"removed_on": func() { u.RemovedOn = nil },
		}); err != nil {
			return err
		}
		if c.FittedOn != nil {
			u.FittedOn = c.FittedOn
		}
		var shift float64
		// from is the part's km above which services move along. A service right
		// at the start of an open stretch was done before it.
		from := before + 0.05
		if u.DistanceKm == nil {
			if c.DistanceKm != nil || c.RemovedOn != nil || c.Reason != nil {
				return fmt.Errorf("%s is still on %s; use remove_part first", p.Label(), u.Bike)
			}
			if c.FittedKm != nil {
				shift = *u.FittedKm - *c.FittedKm
				u.FittedKm = c.FittedKm
			}
		} else {
			if c.FittedKm != nil {
				return errors.New("this stretch is finished, so correct its distance_km instead")
			}
			if c.RemovedOn != nil {
				u.RemovedOn = c.RemovedOn
			}
			if c.Reason != nil {
				reason, err := maintenance.ParseReason(*c.Reason)
				if err != nil {
					return err
				}
				u.Reason = reason
			}
			if c.DistanceKm != nil {
				from = before + *u.DistanceKm - 0.05
				shift = *c.DistanceKm - *u.DistanceKm
				u.DistanceKm = c.DistanceKm
			}
		}
		if (u.FittedKm != nil && !(*u.FittedKm >= 0)) || (u.DistanceKm != nil && !(*u.DistanceKm >= 0)) {
			return errors.New("km cannot be negative")
		}
		if u.FittedOn != nil && u.RemovedOn != nil && u.RemovedOn.Before(*u.FittedOn) {
			return errors.New("the part cannot be removed before it was fitted")
		}
		if shift != 0 {
			if _, err := tx.ExecContext(ctx, "UPDATE work SET part_km = max(0, part_km + ?) WHERE part_id = ? AND part_km >= ?", shift, partID, from); err != nil {
				return err
			}
		}
		if c.Type != nil {
			kind, err := otherEnd(ctx, tx, p, u, *c.Type)
			if err != nil {
				return err
			}
			u.Type = kind
		}
		if _, err := tx.ExecContext(ctx, "UPDATE part_uses SET type = ?, fitted_on = ?, fitted_km = ?, removed_on = ?, distance_km = ?, reason = ? WHERE id = ?",
			u.Type, dateOrNil(u.FittedOn), u.FittedKm, dateOrNil(u.RemovedOn), u.DistanceKm, u.Reason, useID); err != nil {
			return err
		}
		return settleType(ctx, tx, partID)
	})
}

// otherEnd checks that a use of a part can be corrected to another type.
func otherEnd(ctx context.Context, tx *sql.Tx, p maintenance.Part, u maintenance.Use, to string) (string, error) {
	kind, err := maintenance.ParsePartType(to)
	if err != nil || kind == u.Type {
		return kind, err
	}
	if !maintenance.SameKind(kind, p.Type) {
		return "", fmt.Errorf("%s is not a %s", p.Label(), strings.ToLower(kind))
	}
	if u.DistanceKm != nil && !u.Borrowed {
		return kind, nil
	}
	// It is on a bike now, where that place has to be free. What another bike
	// borrows goes by the place too.
	shares, err := listShares(ctx, tx)
	if err != nil {
		return "", err
	}
	for _, sh := range shares {
		if u.Borrowed || (sh.Bike == u.Bike && (sh.PartType == kind || sh.PartType == u.Type)) {
			return "", fmt.Errorf("the %s of %s is shared with %s; end that with share_parts first", strings.ToLower(sh.PartType), sh.Bike, sh.With)
		}
	}
	if err := refuseBorrowed(ctx, tx, u.Bike, kind); err != nil {
		return "", err
	}
	there, err := fittedPart(ctx, tx, u.Bike, maintenance.Slot{Type: kind})
	if err == nil && there != nil {
		err = fmt.Errorf("%s already has a %s, %s", u.Bike, strings.ToLower(kind), there.Label())
	}
	return kind, err
}

// settleType makes a part what it was in its latest use.
func settleType(ctx context.Context, tx *sql.Tx, id int64) error {
	p, err := onePart(ctx, tx, id)
	if err != nil || len(p.Uses) == 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE parts SET type = ? WHERE id = ?", p.Uses[len(p.Uses)-1].Type, id)
	return err
}

// UpdatePart edits a part's details.
func (s *Store) UpdatePart(ctx context.Context, id int64, c PartChange) (maintenance.Part, error) {
	return s.changePart(ctx, "update", id, func(tx *sql.Tx, p maintenance.Part) error {
		if _, fitted := p.Fitted(); fitted && c.Retired != nil && *c.Retired {
			return fmt.Errorf("%s is still fitted; use remove_part", p.Label())
		}
		_, err := upsertPart(ctx, tx, PartRef{ID: id, PartChange: c})
		return err
	})
}

// DeletePart erases a part, its uses and the services logged on it. A service
// with a bill, a note or advice says more than what was done to the part, so it
// stays, with that work as text.
func (s *Store) DeletePart(ctx context.Context, id int64) (gone maintenance.Part, err error) {
	err = s.inTx(ctx, fmt.Sprintf("delete part #%d", id), func(tx *sql.Tx) error {
		p, err := onePart(ctx, tx, id)
		if err != nil {
			return err
		}
		gone = *p
		if _, err := tx.ExecContext(ctx, `UPDATE work SET part_id = NULL, part_km = NULL, job_id = NULL, top_up = 0, wax_id = NULL, wax_factor = 0,
				title = coalesce((SELECT name FROM jobs WHERE id = job_id), title) || iif(top_up, ' (top-up)', '') || ' on ' || ?
			WHERE part_id = ? AND visit_id IN (SELECT id FROM visits WHERE cost IS NOT NULL OR note <> '' OR advice <> '')`, p.Label(), id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM parts WHERE id = ?", id); err != nil {
			return err
		}
		// Its work went with it; a visit without any says nothing.
		_, err = tx.ExecContext(ctx, "DELETE FROM visits WHERE NOT EXISTS (SELECT 1 FROM work WHERE visit_id = visits.id)")
		return err
	})
	return gone, err
}

// Parts lists every part with its uses.
func (s *Store) Parts(ctx context.Context) ([]maintenance.Part, error) {
	return loadParts(ctx, s.db, "")
}

func (s *Store) changePart(ctx context.Context, what string, id int64, fn func(*sql.Tx, maintenance.Part) error) (out maintenance.Part, err error) {
	err = s.inOdometerTx(ctx, fmt.Sprintf("%s part #%d", what, id), func(tx *sql.Tx) error {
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
	var label string // of the part that the id belongs to
	if ref.ID != 0 {
		found, err := onePart(ctx, tx, ref.ID)
		if err != nil {
			return p, err
		}
		p, label = *found, found.Label()
	} else if ref.SameAs != 0 {
		like, err := onePart(ctx, tx, ref.SameAs)
		if err != nil {
			return p, err
		}
		p = maintenance.Part{Type: like.Type, Brand: like.Brand, Model: like.Model, WeightKg: like.WeightKg, ReplaceKm: like.ReplaceKm}
		label = like.Label()
	} else {
		kind, err := maintenance.ParsePartType(ref.Type)
		if err != nil {
			return p, err
		}
		p.Type = kind
	}
	if ref.Type != "" {
		// Someone who says cassette and gives the number of a chain got one wrong.
		kind, err := maintenance.ParsePartType(ref.Type)
		if err != nil {
			return p, err
		}
		if !maintenance.SameKind(kind, p.Type) {
			return p, fmt.Errorf("%s is a %s, not a %s", label, strings.ToLower(p.Type), strings.ToLower(kind))
		}
		p.Type = kind // perhaps at the other end of the bike from now on
	}
	if err := ref.apply(&p); err != nil {
		return p, err
	}
	if err := p.Validate(); err != nil {
		return p, err
	}
	if ref.BilledIn != nil {
		if _, err := oneVisit(ctx, tx, *ref.BilledIn); err != nil {
			return p, err
		}
	}
	var id any
	if p.ID != 0 {
		id = p.ID
	}
	err := tx.QueryRowContext(ctx, `
		INSERT INTO parts (id, type, name, brand, model, notes, weight_kg, replace_km, retired, price, set_name, seller,
			serial, bought_on, warranty_until, billed_in)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET type = excluded.type, name = excluded.name, brand = excluded.brand, model = excluded.model,
			notes = excluded.notes, weight_kg = excluded.weight_kg, replace_km = excluded.replace_km, retired = excluded.retired,
			price = excluded.price, set_name = excluded.set_name, seller = excluded.seller,
			serial = excluded.serial, bought_on = excluded.bought_on, warranty_until = excluded.warranty_until, billed_in = excluded.billed_in
		RETURNING id`,
		id, p.Type, p.Name, p.Brand, p.Model, p.Notes, p.WeightKg, p.ReplaceKm, p.Retired, p.Price, p.Set, p.Seller,
		p.Serial, dateOrNil(p.BoughtOn), dateOrNil(p.WarrantyUntil), p.BilledIn).Scan(&p.ID)
	return p, err
}

// closeUses takes a part off its bike, and off the bikes that share it.
func closeUses(ctx context.Context, tx *sql.Tx, p maintenance.Part, on time.Time, now maintenance.Odometers, retire bool, reason string) error {
	if _, ok := p.Fitted(); !ok {
		return fmt.Errorf("%s is not on a bike", p.Label())
	}
	for _, u := range p.Uses {
		if u.DistanceKm != nil {
			continue
		}
		km := now.Get(u.Bike)
		if km == nil {
			return fmt.Errorf("%s is also used on %s, so give the odometer of %s at that moment in other_odometers", p.Label(), u.Bike, u.Bike)
		}
		if err := closeUse(ctx, tx, p, u, on, *km, reason); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "UPDATE parts SET retired = ? WHERE id = ?", retire, p.ID)
	return err
}

func closeUse(ctx context.Context, tx *sql.Tx, p maintenance.Part, u maintenance.Use, on time.Time, odometerKm float64, reason string) error {
	if u.FittedOn != nil && on.Before(*u.FittedOn) {
		return fmt.Errorf("%s was only fitted to %s on %s", p.Label(), u.Bike, u.FittedOn.Format(maintenance.DateLayout))
	}
	km, ok := maintenance.Distance(*u.FittedKm, odometerKm)
	if !ok {
		return fmt.Errorf("%s was fitted to %s at %.1f km, so it cannot come off at %.1f km", p.Label(), u.Bike, *u.FittedKm, odometerKm)
	}
	_, err := tx.ExecContext(ctx, "UPDATE part_uses SET removed_on = ?, distance_km = ?, reason = ? WHERE id = ?",
		on.Format(maintenance.DateLayout), km, reason, u.ID)
	return err
}

func fittedPart(ctx context.Context, tx *sql.Tx, bike string, slot maintenance.Slot) (*maintenance.Part, error) {
	parts, err := loadParts(ctx, tx, `WHERE p.type = ? AND p.id IN (
		SELECT u.part_id FROM part_uses u JOIN bikes b ON b.id = u.bike_id WHERE u.distance_km IS NULL AND NOT u.borrowed AND b.name = ?)`, slot.Type, bike)
	i := slices.IndexFunc(parts, func(p maintenance.Part) bool { return p.Slot() == slot })
	if err != nil || i < 0 {
		return nil, err
	}
	return &parts[i], nil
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
		var bought, warranty sql.NullString
		err = r.Scan(&p.ID, &p.Type, &p.Name, &p.Brand, &p.Model, &p.Notes, &p.WeightKg, &p.ReplaceKm, &p.Retired, &p.Price, &p.Set, &p.Seller, &p.ForBike,
			&p.Serial, &bought, &warranty, &p.BilledIn)
		if err == nil {
			err = parseDates(map[**time.Time]sql.NullString{&p.BoughtOn: bought, &p.WarrantyUntil: warranty})
		}
		return
	}, `SELECT p.id, p.type, p.name, p.brand, p.model, p.notes, p.weight_kg, p.replace_km, p.retired, p.price, p.set_name, p.seller,
			coalesce((SELECT name FROM bikes WHERE id = p.for_bike_id), ''), p.serial, p.bought_on, p.warranty_until, p.billed_in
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
		if err = r.Scan(&u.partID, &u.ID, &u.Type, &u.Bike, &fitted, &u.FittedKm, &removed, &u.DistanceKm, &u.Borrowed, &u.Reason); err != nil {
			return
		}
		if u.FittedOn, err = parseDate(fitted); err != nil {
			return
		}
		u.RemovedOn, err = parseDate(removed)
		return
	}, `SELECT u.part_id, u.id, u.type, b.name, u.fitted_on, u.fitted_km, u.removed_on, u.distance_km, u.borrowed, u.reason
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

func parseDates(in map[**time.Time]sql.NullString) error {
	for dst, s := range in {
		d, err := parseDate(s)
		if err != nil {
			return err
		}
		*dst = d
	}
	return nil
}

func parseDate(s sql.NullString) (*time.Time, error) {
	if !s.Valid {
		return nil, nil
	}
	t, err := time.Parse(maintenance.DateLayout, s.String)
	return &t, err
}
