package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// MergeParts joins parts that were always one, such as a chain entered anew at
// each waxing. The first keeps its number and gets the uses and services of the
// others. If job is given, each part was entered because that job had just been
// done, so it is logged on the day each was fitted.
func (s *Store) MergeParts(ctx context.Context, into int64, others []int64, job string) (out maintenance.Part, err error) {
	if len(others) == 0 {
		return out, errors.New("give at least two parts to merge")
	}
	err = s.inTx(ctx, fmt.Sprintf("merge %d parts into part #%d", len(others), into), func(tx *sql.Tx) error {
		var parts []maintenance.Part
		seen := map[int64]bool{}
		for _, id := range append([]int64{into}, others...) {
			if seen[id] {
				return fmt.Errorf("part %d is given twice", id)
			}
			seen[id] = true
			p, err := onePart(ctx, tx, id)
			if err != nil {
				return err
			}
			parts = append(parts, *p)
		}
		merged, err := combine(parts)
		if err != nil {
			return err
		}
		if err := moveHistory(ctx, tx, parts, merged); err != nil {
			return err
		}
		if strings.TrimSpace(job) != "" {
			if err := logFittings(ctx, tx, parts, merged, job); err != nil {
				return err
			}
		}
		for _, p := range parts[1:] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM parts WHERE id = ?", p.ID); err != nil {
				return err
			}
		}
		if _, err := upsertPart(ctx, tx, PartRef{ID: into, PartChange: PartChange{
			Brand: &merged.Brand, Model: &merged.Model, Notes: &merged.Notes, Set: &merged.Set, Seller: &merged.Seller,
			WeightKg: &merged.WeightKg, ReplaceKm: &merged.ReplaceKm, Price: merged.Price, Retired: &merged.Retired,
			Serial: &merged.Serial, BoughtOn: merged.BoughtOn, WarrantyUntil: merged.WarrantyUntil, BilledIn: merged.BilledIn,
		}}); err != nil {
			return err
		}
		if err := settleType(ctx, tx, into); err != nil {
			return err
		}
		p, err := onePart(ctx, tx, into)
		if err == nil {
			out = *p
		}
		return err
	})
	return out, err
}

// combine works out the merged part, or why the parts cannot be one.
func combine(parts []maintenance.Part) (maintenance.Part, error) {
	m := parts[0]
	m.Uses = nil
	onBike := 0
	for i, p := range parts {
		if !maintenance.SameKind(p.Type, m.Type) {
			return m, fmt.Errorf("%s is a %s and %s is a %s", m.Label(), strings.ToLower(m.Type), p.Label(), strings.ToLower(p.Type))
		}
		if slices.ContainsFunc(p.Uses, func(u maintenance.Use) bool { return u.DistanceKm == nil }) {
			onBike++
		}
		m.Uses = append(m.Uses, p.Uses...)
		m.Retired = m.Retired && p.Retired
		if i == 0 {
			continue
		}
		// Details of the first part win.
		for dst, v := range map[*string]string{&m.Brand: p.Brand, &m.Model: p.Model, &m.Set: p.Set, &m.Seller: p.Seller, &m.Serial: p.Serial} {
			if *dst == "" {
				*dst = v
			}
		}
		if p.Notes != "" && !strings.Contains(m.Notes, p.Notes) {
			m.Notes = strings.TrimSpace(m.Notes + "\n" + p.Notes)
		}
		if m.WeightKg == 0 {
			m.WeightKg = p.WeightKg
		}
		if m.ReplaceKm == 0 {
			m.ReplaceKm = p.ReplaceKm
		}
		if m.Price == nil { // the bill goes with the price
			m.Price, m.BilledIn = p.Price, p.BilledIn
		}
		m.BoughtOn = cmp.Or(m.BoughtOn, p.BoughtOn)
		m.WarrantyUntil = cmp.Or(m.WarrantyUntil, p.WarrantyUntil)
	}
	if onBike > 1 {
		return m, errors.New("two of these parts are on a bike now, so they cannot be the same one")
	}
	same := slices.Clone(parts)
	for i := range same {
		same[i].Name = m.Name // two entries of one part may be called differently
	}
	if found := maintenance.Overlaps(same); m.Type == maintenance.Other && len(found) > 0 {
		return m, fmt.Errorf("%s; correct the dates and km with correct_use first", found[0])
	}
	if found := maintenance.Overlaps(parts); len(found) > 0 {
		return m, fmt.Errorf("%s; correct the dates and km with correct_use first", found[0])
	}
	slices.SortFunc(m.Uses, compareUses)
	return m, nil
}

// moveHistory gives the first part the uses and work of the others. Work keeps
// its place in its stretch, whose start may now come after other stretches.
func moveHistory(ctx context.Context, tx *sql.Tx, parts []maintenance.Part, merged maintenance.Part) error {
	for _, p := range parts {
		type row struct {
			id     int64
			doneOn string
			km     float64
		}
		work, err := collect(ctx, tx, func(r *sql.Rows) (x row, err error) {
			err = r.Scan(&x.id, &x.doneOn, &x.km)
			return
		}, "SELECT w.id, v.done_on, w.part_km FROM work w JOIN visits v ON v.id = w.visit_id WHERE w.part_id = ? AND w.part_km IS NOT NULL", p.ID)
		if err != nil {
			return err
		}
		for _, w := range work {
			doneOn, err := time.Parse(maintenance.DateLayout, w.doneOn)
			if err != nil {
				return err
			}
			if u, ok := useAt(p, w.km, doneOn); ok {
				km := max(0, w.km-kmBefore(p, u)+kmBefore(merged, u))
				if _, err := tx.ExecContext(ctx, "UPDATE work SET part_km = ? WHERE id = ?", km, w.id); err != nil {
					return err
				}
			}
		}
	}
	for _, p := range parts[1:] {
		for _, query := range []string{"UPDATE work SET part_id = ? WHERE part_id = ?", "UPDATE part_uses SET part_id = ? WHERE part_id = ?",
			"UPDATE todos SET part_id = ? WHERE part_id = ?", "UPDATE entries SET part_id = ? WHERE part_id = ?",
			"UPDATE measurements SET part_id = ? WHERE part_id = ?"} {
			if _, err := tx.ExecContext(ctx, query, merged.ID, p.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// logFittings logs a job at the start of each part that does not have it yet.
func logFittings(ctx context.Context, tx *sql.Tx, parts []maintenance.Part, merged maintenance.Part, job string) error {
	for _, p := range parts {
		if len(p.Uses) == 0 {
			continue
		}
		first := p.Uses[0]
		if first.FittedOn == nil {
			return fmt.Errorf("the day %s was fitted is not known, so %q cannot be logged; set it with correct_use", p.Label(), job)
		}
		day := first.FittedOn.Format(maintenance.DateLayout)
		done, err := collect(ctx, tx, func(r *sql.Rows) (id int64, err error) { err = r.Scan(&id); return },
			`SELECT w.id FROM work w JOIN visits v ON v.id = w.visit_id JOIN jobs j ON j.id = w.job_id
				WHERE w.part_id = ? AND v.done_on = ? AND j.name = ? AND NOT w.top_up`, merged.ID, day, strings.TrimSpace(job))
		if err != nil {
			return err
		}
		if len(done) > 0 {
			continue
		}
		km := kmBefore(merged, first)
		if _, err := addVisit(ctx, tx, maintenance.Visit{Bike: first.Bike, DoneOn: *first.FittedOn, OdometerKm: first.FittedKm,
			Work: []maintenance.Work{{Job: job, PartID: &merged.ID, PartKm: &km, WaxID: new(int64)}}}, nil); err != nil {
			return err
		}
	}
	return nil
}

// useAt finds the stretch in which a part had done km on a day. Between two
// stretches both fit, and the day tells whether the later one had begun.
func useAt(p maintenance.Part, km float64, day time.Time) (maintenance.Use, bool) {
	for i := len(p.Uses) - 1; i >= 0; i-- {
		u := p.Uses[i]
		if km > kmBefore(p, u)-0.05 && (u.FittedOn == nil || !day.Before(*u.FittedOn)) {
			return u, true
		}
	}
	if len(p.Uses) == 0 {
		return maintenance.Use{}, false
	}
	return p.Uses[0], true
}

// kmBefore is what the part had done when a stretch began.
func kmBefore(p maintenance.Part, u maintenance.Use) float64 {
	var km float64
	for _, past := range p.Uses {
		if past.ID == u.ID {
			break
		}
		if past.DistanceKm != nil {
			km += *past.DistanceKm
		}
	}
	return km
}

// compareUses sorts like loadParts: open uses last, unknown dates first.
func compareUses(a, b maintenance.Use) int {
	if open := a.DistanceKm == nil; open != (b.DistanceKm == nil) {
		if open {
			return 1
		}
		return -1
	}
	return cmp.Or(compareDates(a.FittedOn, b.FittedOn), compareDates(a.RemovedOn, b.RemovedOn), cmp.Compare(a.ID, b.ID))
}

func compareDates(a, b *time.Time) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return a.Compare(*b)
}
