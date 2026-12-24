package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// WaxChange describes a new filling of a pot or an edit. Nil fields keep their value.
type WaxChange struct {
	ID                   int64 // 0 for a new filling
	Replaces             int64 // for a new filling: the one it takes the place of
	Name, Product, Notes *string
	FilledOn, EmptiedOn  *time.Time // a new filling needs FilledOn
	MaxWaxings           *int
	MaxKm                *float64
	LastsFactor          *float64               // needed with Add; it then counts from now on, otherwise for the whole filling
	Additives            []maintenance.Additive // replaces the whole list
	Add                  []maintenance.Additive // goes on top of the list
	PastJob              string                 // links what was logged for this job while the wax was in the pot
}

const selectWaxes = "SELECT id, name, product, notes, filled_on, emptied_on, max_waxings, max_km, lasts_factor, additives FROM waxes "

func scanWax(r *sql.Rows) (w maintenance.Wax, err error) {
	var filled, additives string
	var emptied sql.NullString
	if err = r.Scan(&w.ID, &w.Name, &w.Product, &w.Notes, &filled, &emptied, &w.MaxWaxings, &w.MaxKm, &w.LastsFactor, &additives); err != nil {
		return
	}
	if w.FilledOn, err = time.Parse(maintenance.DateLayout, filled); err != nil {
		return
	}
	if w.EmptiedOn, err = parseDate(emptied); err != nil {
		return
	}
	err = json.Unmarshal([]byte(additives), &w.Additives)
	return
}

func oneWax(ctx context.Context, q querier, id int64) (maintenance.Wax, error) {
	found, err := collect(ctx, q, scanWax, selectWaxes+"WHERE id = ?", id)
	if err != nil {
		return maintenance.Wax{}, err
	}
	if len(found) == 0 {
		return maintenance.Wax{}, fmt.Errorf("wax %d: %w", id, ErrNotFound)
	}
	return found[0], nil
}

// Waxes lists every filling with its waxings, the ones in use first.
func (s *Store) Waxes(ctx context.Context) ([]maintenance.Wax, error) {
	return loadWaxes(ctx, s.db)
}

func loadWaxes(ctx context.Context, q querier) ([]maintenance.Wax, error) {
	waxes, err := collect(ctx, q, scanWax, selectWaxes+"ORDER BY emptied_on IS NOT NULL, filled_on DESC, id DESC")
	if err != nil {
		return nil, err
	}
	work, err := collect(ctx, q, func(r *sql.Rows) (w maintenance.WaxWork, err error) {
		var doneOn string
		p := maintenance.Part{}
		if err = r.Scan(&w.WaxID, &w.Job, &w.Bike, &p.ID, &p.Type, &p.Name, &p.Brand, &p.Model, &doneOn, &w.Km); err != nil {
			return
		}
		if p.ID != 0 {
			w.PartID, w.Part = p.ID, p.Label()
		}
		w.DoneOn, err = time.Parse(maintenance.DateLayout, doneOn)
		return
	}, `SELECT coalesce(w.wax_id, 0), j.name, b.name, coalesce(p.id, 0), coalesce(p.type, ''), coalesce(p.name, ''),
			coalesce(p.brand, ''), coalesce(p.model, ''), v.done_on, CASE WHEN p.id IS NULL THEN v.odometer_km ELSE w.part_km END
		FROM work w JOIN visits v ON v.id = w.visit_id JOIN bikes b ON b.id = v.bike_id JOIN jobs j ON j.id = w.job_id
			LEFT JOIN parts p ON p.id = w.part_id
		WHERE NOT w.top_up ORDER BY v.done_on, v.id, w.id`)
	if err != nil {
		return nil, err
	}
	waxings := maintenance.Waxings(work)
	for i := range waxes {
		waxes[i].Waxings = waxings[waxes[i].ID]
	}
	return waxes, nil
}

// SaveWax records a new filling of a pot, or changes one. A filling that
// replaces another empties it that day, and is the same wax unless told otherwise.
func (s *Store) SaveWax(ctx context.Context, c WaxChange) (out maintenance.Wax, err error) {
	what := "fill a pot with wax"
	if c.ID != 0 {
		what = fmt.Sprintf("update wax #%d", c.ID)
	}
	err = s.inTx(ctx, what, func(tx *sql.Tx) error {
		var w maintenance.Wax
		var key any
		switch {
		case c.ID != 0:
			if c.Replaces != 0 {
				return errors.New("only a new filling can replace another")
			}
			if w, err = oneWax(ctx, tx, c.ID); err != nil {
				return err
			}
			key = w.ID
		case c.FilledOn == nil:
			return errors.New("say when the pot was filled")
		case c.Replaces != 0:
			old, err := oneWax(ctx, tx, c.Replaces)
			if err != nil {
				return err
			}
			if old.EmptiedOn != nil {
				return fmt.Errorf("%s was already emptied", old.Label())
			}
			if c.FilledOn.Before(old.FilledOn) {
				return fmt.Errorf("%s was filled later than that", old.Label())
			}
			if _, err := tx.ExecContext(ctx, "UPDATE waxes SET emptied_on = ? WHERE id = ?", dateOrNil(c.FilledOn), old.ID); err != nil {
				return err
			}
			w = maintenance.Wax{Name: old.Name, Product: old.Product, Notes: old.Notes, MaxWaxings: old.MaxWaxings, MaxKm: old.MaxKm}
		}
		set(&w.Name, c.Name)
		set(&w.Product, c.Product)
		set(&w.Notes, c.Notes)
		set(&w.FilledOn, c.FilledOn)
		set(&w.MaxWaxings, c.MaxWaxings)
		set(&w.MaxKm, c.MaxKm)
		set(&w.LastsFactor, c.LastsFactor)
		if len(c.Add) > 0 && c.LastsFactor == nil {
			return fmt.Errorf("say how long a waxing lasts now: give lasts_factor, 1 if like plain wax; it was %g", cmp.Or(w.LastsFactor, 1))
		}
		if c.EmptiedOn != nil {
			w.EmptiedOn = c.EmptiedOn
		}
		if c.Additives != nil {
			w.Additives = c.Additives
		}
		w.Additives = slices.Concat([]maintenance.Additive{}, w.Additives, c.Add)
		w.Name, w.Product = strings.TrimSpace(w.Name), strings.TrimSpace(w.Product)
		if err := w.Validate(); err != nil {
			return err
		}
		if w.EmptiedOn == nil {
			same, err := collect(ctx, tx, scanWax, selectWaxes+"WHERE name = ? AND emptied_on IS NULL AND id <> ?", w.Name, w.ID)
			if err != nil {
				return err
			}
			if len(same) > 0 {
				return fmt.Errorf("%s is still in use; if this is new wax in that pot, give replaces", same[0].Label())
			}
		}
		additives, err := json.Marshal(w.Additives)
		if err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO waxes (id, name, product, notes, filled_on, emptied_on, max_waxings, max_km, lasts_factor, additives)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET name = excluded.name, product = excluded.product, notes = excluded.notes,
				filled_on = excluded.filled_on, emptied_on = excluded.emptied_on, max_waxings = excluded.max_waxings,
				max_km = excluded.max_km, lasts_factor = excluded.lasts_factor, additives = excluded.additives
			RETURNING id`, key, w.Name, w.Product, w.Notes, w.FilledOn.Format(maintenance.DateLayout), dateOrNil(w.EmptiedOn),
			w.MaxWaxings, w.MaxKm, w.LastsFactor, string(additives)).Scan(&w.ID); err != nil {
			return err
		}
		if c.LastsFactor != nil && len(c.Add) == 0 {
			if _, err := tx.ExecContext(ctx, "UPDATE work SET wax_factor = ? WHERE wax_id = ?", w.LastsFactor, w.ID); err != nil {
				return err
			}
		}
		if err := linkPastWaxings(ctx, tx, w, c.PastJob); err != nil {
			return err
		}
		if err := checkWaxDates(ctx, tx); err != nil {
			return err
		}
		all, err := loadWaxes(ctx, tx)
		for _, x := range all {
			if x.ID == w.ID {
				out = x
			}
		}
		return err
	})
	return out, err
}

// linkPastWaxings says that a job logged earlier, on any bike, used this wax.
func linkPastWaxings(ctx context.Context, tx *sql.Tx, w maintenance.Wax, job string) error {
	job = strings.TrimSpace(job)
	if job == "" {
		return nil
	}
	jobs, err := collect(ctx, tx, scanJob, selectJobs+"WHERE j.name = ?", job)
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		return fmt.Errorf("job %q: %w", job, ErrNotFound)
	}
	_, err = tx.ExecContext(ctx, `UPDATE work SET wax_id = ?, wax_factor = ? WHERE wax_id IS NULL AND NOT top_up
		AND job_id IN (SELECT id FROM jobs WHERE name = ?)
		AND visit_id IN (SELECT id FROM visits WHERE done_on >= ? AND (? IS NULL OR done_on <= ?))`,
		w.ID, w.LastsFactor, job, w.FilledOn.Format(maintenance.DateLayout), dateOrNil(w.EmptiedOn), dateOrNil(w.EmptiedOn))
	return err
}

// checkWaxDates refuses a waxing in wax that was not in the pot that day.
func checkWaxDates(ctx context.Context, tx *sql.Tx) error {
	wrong, err := collect(ctx, tx, scanString, `SELECT 'the service of ' || v.done_on || ' used ' || x.name || ' #' || x.id ||
			', which was filled on ' || x.filled_on || coalesce(' and emptied on ' || x.emptied_on, '')
		FROM work w JOIN visits v ON v.id = w.visit_id JOIN waxes x ON x.id = w.wax_id
		WHERE v.done_on < x.filled_on OR v.done_on > x.emptied_on LIMIT 1`)
	if err == nil && len(wrong) > 0 {
		err = errors.New(wrong[0])
	}
	return err
}

// usesWax says if a job is a waxing: by its name, or because it was logged with
// tracked wax before.
func usesWax(ctx context.Context, tx *sql.Tx, job string) (yes bool, err error) {
	if maintenance.IsWaxing(job) {
		return true, nil
	}
	err = tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM work w JOIN jobs j ON j.id = w.job_id WHERE j.name = ? AND w.wax_id IS NOT NULL)",
		strings.TrimSpace(job)).Scan(&yes)
	return yes, err
}

// resolveWax checks the wax given for a piece of work. If it is left out, the
// wax that was in use that day is assumed. With two of them that would be a
// guess, and a wrong one hides that a pot is due for a change, so it is refused.
// An id of 0 says that no tracked wax was used.
func resolveWax(ctx context.Context, tx *sql.Tx, doneOn time.Time, w *maintenance.Work) error {
	switch {
	case w.WaxID != nil && *w.WaxID == 0:
		w.WaxID = nil
		return nil
	case w.WaxID != nil && (w.Job == "" || w.TopUp):
		return errors.New("wax_id goes with a full waxing job, not with a top-up or one-off work")
	case w.WaxID != nil:
		x, err := oneWax(ctx, tx, *w.WaxID)
		w.WaxFactor = cmp.Or(w.WaxFactor, x.LastsFactor)
		return err
	case w.Job == "" || w.TopUp:
		return nil
	}
	day := doneOn.Format(maintenance.DateLayout)
	inUse, err := collect(ctx, tx, scanWax, selectWaxes+`WHERE filled_on <= ? AND (emptied_on IS NULL OR emptied_on >= ?) ORDER BY id`, day, day)
	if err != nil || len(inUse) == 0 {
		return err
	}
	if waxing, err := usesWax(ctx, tx, w.Job); err != nil || !waxing {
		return err
	}
	if len(inUse) == 1 {
		w.WaxID, w.WaxFactor = &inUse[0].ID, cmp.Or(w.WaxFactor, inUse[0].LastsFactor)
		return nil
	}
	var labels []string
	for _, x := range inUse {
		labels = append(labels, x.Label())
	}
	return fmt.Errorf("which wax was used? give wax_id: %s, or 0 for none of them", strings.Join(labels, ", "))
}
