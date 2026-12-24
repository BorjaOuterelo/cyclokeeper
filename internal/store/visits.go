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

// LogVisit records work done on a bike. others are the odometers, at that
// moment, of bikes that share its parts.
func (s *Store) LogVisit(ctx context.Context, v maintenance.Visit, others maintenance.Odometers) (out maintenance.Visit, err error) {
	if err := v.Check(); err != nil {
		return out, err
	}
	err = s.inOdometerTx(ctx, "log service on "+v.Bike, func(tx *sql.Tx) (err error) {
		out, err = addVisit(ctx, tx, v, others)
		return err
	})
	return out, err
}

func addVisit(ctx context.Context, tx *sql.Tx, v maintenance.Visit, others maintenance.Odometers) (out maintenance.Visit, err error) {
	bikeID, bike, err := findBike(ctx, tx, v.Bike)
	if err != nil {
		return out, err
	}
	v.Bike = bike
	if err := tx.QueryRowContext(ctx, `INSERT INTO visits (bike_id, done_on, odometer_km, done_by, cost, labour_cost, parts_cost, note, advice)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		bikeID, v.DoneOn.Format(maintenance.DateLayout), v.OdometerKm, v.DoneBy, v.Cost, v.LabourCost, v.PartsCost, v.Note, v.Advice).Scan(&v.ID); err != nil {
		return out, err
	}
	if err := saveWork(ctx, tx, v, others); err != nil {
		return out, err
	}
	if err := checkWaxDates(ctx, tx); err != nil {
		return out, err
	}
	if err := saveAdvice(ctx, tx, v, true); err != nil {
		return out, err
	}
	for _, id := range v.Closes {
		if _, err := changeTodo(ctx, tx, TodoChange{ID: id, DoneOn: &v.DoneOn}); err != nil {
			return out, err
		}
	}
	return oneVisit(ctx, tx, v.ID)
}

// VisitChange edits a visit. Nil fields keep their value, and Work replaces the
// whole list.
type VisitChange struct {
	DoneOn                      *time.Time
	OdometerKm                  *float64
	Cost, LabourCost, PartsCost *float64
	DoneBy, Note, Advice        *string
	AdviceDone                  *bool
	Work                        []maintenance.Work
	Others                      maintenance.Odometers
	Clear                       []string // fields to empty: odometer_km, cost, labour_cost, parts_cost
}

// UpdateVisit corrects a visit.
func (s *Store) UpdateVisit(ctx context.Context, id int64, c VisitChange) (out maintenance.Visit, err error) {
	err = s.inOdometerTx(ctx, fmt.Sprintf("update service %d", id), func(tx *sql.Tx) error {
		v, err := oneVisit(ctx, tx, id)
		if err != nil {
			return err
		}
		onPart := slices.ContainsFunc(v.Work, func(w maintenance.Work) bool { return w.PartID != nil })
		if c.OdometerKm != nil && c.Work == nil && onPart {
			if err := shiftPartKm(ctx, tx, v, *c.OdometerKm); err != nil {
				return err
			}
		}
		if slices.Contains(c.Clear, "odometer_km") && c.Work == nil {
			if err := odometerNotNeeded(ctx, tx, v); err != nil {
				return err
			}
		}
		// The total is added up again when one half of it changes.
		if err := clearFields(c.Clear, map[string]func(){
			"odometer_km": func() { v.OdometerKm = nil },
			"cost":        func() { v.Cost = nil },
			"labour_cost": func() { v.LabourCost, v.Cost = nil, nil },
			"parts_cost":  func() { v.PartsCost, v.Cost = nil, nil },
		}); err != nil {
			return err
		}
		if c.LabourCost != nil || c.PartsCost != nil {
			v.Cost = nil
		}
		set(&v.DoneOn, c.DoneOn)
		set(&v.DoneBy, c.DoneBy)
		set(&v.Note, c.Note)
		open := v.Advice == "" || !v.AdviceDone // new advice is open too
		set(&v.Advice, c.Advice)
		if c.AdviceDone != nil {
			open = !*c.AdviceDone
		}
		for dst, n := range map[**float64]*float64{&v.OdometerKm: c.OdometerKm, &v.Cost: c.Cost, &v.LabourCost: c.LabourCost, &v.PartsCost: c.PartsCost} {
			if n != nil {
				*dst = n
			}
		}
		if c.Work != nil {
			// The wax may have changed since, so the same wax keeps its factor.
			for i, w := range c.Work {
				for _, old := range v.Work {
					if w.WaxID != nil && old.WaxID != nil && *w.WaxID == *old.WaxID {
						c.Work[i].WaxFactor = old.WaxFactor
					}
				}
			}
			v.Work = c.Work
		}
		if err := v.Check(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE visits SET done_on = ?, odometer_km = ?, done_by = ?, cost = ?, labour_cost = ?, parts_cost = ?,
			note = ?, advice = ? WHERE id = ?`, v.DoneOn.Format(maintenance.DateLayout), v.OdometerKm, v.DoneBy,
			v.Cost, v.LabourCost, v.PartsCost, v.Note, v.Advice, id); err != nil {
			return err
		}
		if c.Advice != nil || c.AdviceDone != nil {
			if err := saveAdvice(ctx, tx, v, open); err != nil {
				return err
			}
		}
		if c.Work != nil {
			if _, err := tx.ExecContext(ctx, "DELETE FROM work WHERE visit_id = ?", id); err != nil {
				return err
			}
			if err := saveWork(ctx, tx, v, c.Others); err != nil {
				return err
			}
		}
		if err := checkWaxDates(ctx, tx); err != nil {
			return err
		}
		out, err = oneVisit(ctx, tx, id)
		return err
	})
	return out, err
}

// shiftPartKm corrects the km of the parts that a visit worked on by as much as
// its odometer changes. A part that was off the bike keeps the km it was given.
func shiftPartKm(ctx context.Context, tx *sql.Tx, v maintenance.Visit, odometer float64) error {
	var done []int64
	for _, w := range v.Work {
		if w.PartID == nil || slices.Contains(done, *w.PartID) {
			continue
		}
		done = append(done, *w.PartID)
		p, err := onePart(ctx, tx, *w.PartID)
		if err != nil {
			return err
		}
		u, was := p.WasOn(v.Bike, v.DoneOn)
		if !was {
			continue
		}
		if v.OdometerKm == nil {
			return fmt.Errorf("the km of %s were given without an odometer, so give the work again too", p.Label())
		}
		if u.FittedKm != nil {
			if _, ok := maintenance.Distance(*u.FittedKm, odometer); !ok {
				return fmt.Errorf("%s went on at %.1f km, so it cannot have been worked on at %.1f km; check both", p.Label(), *u.FittedKm, odometer)
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE work SET part_km = max(0, part_km + ?) WHERE visit_id = ? AND part_id = ?",
			odometer-*v.OdometerKm, v.ID, p.ID); err != nil {
			return err
		}
	}
	return nil
}

// saveAdvice keeps the to-do of a visit in step with its advice.
func saveAdvice(ctx context.Context, tx *sql.Tx, v maintenance.Visit, open bool) error {
	advice := strings.TrimSpace(v.Advice)
	if advice == "" || !open {
		// The advice stays with the visit; only the to-do goes.
		_, err := tx.ExecContext(ctx, "DELETE FROM todos WHERE visit_id = ?", v.ID)
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO todos (bike_id, visit_id, what, added_on) SELECT bike_id, id, ?, done_on FROM visits WHERE id = ?
		ON CONFLICT (visit_id) DO UPDATE SET done_on = NULL, what = excluded.what WHERE done_on IS NOT NULL OR what <> excluded.what`, advice, v.ID)
	return err
}

func odometerNotNeeded(ctx context.Context, tx *sql.Tx, v maintenance.Visit) error {
	for _, w := range v.Work {
		if w.PartID != nil {
			return fmt.Errorf("the km of %s were worked out from the odometer, so give the right one instead, with the work again", w.Part)
		}
		if w.Job == "" {
			continue
		}
		if j, err := findJob(ctx, tx, v.Bike, w.Job); err != nil {
			return err
		} else if j.EveryKm > 0 {
			return fmt.Errorf("%q counts km, so the odometer is needed; give the right one instead", j.Name)
		}
	}
	return nil
}

// DeleteVisit removes a visit and returns what it was.
func (s *Store) DeleteVisit(ctx context.Context, id int64) (gone maintenance.Visit, err error) {
	err = s.inTx(ctx, fmt.Sprintf("delete service %d", id), func(tx *sql.Tx) error {
		if gone, err = oneVisit(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM visits WHERE id = ?", id)
		return err
	})
	return gone, err
}

func saveWork(ctx context.Context, tx *sql.Tx, v maintenance.Visit, others maintenance.Odometers) error {
	for _, w := range v.Work {
		var jobID any
		var job maintenance.Job
		if w.Job != "" {
			var err error
			if job, err = findJob(ctx, tx, v.Bike, w.Job); err != nil {
				return err
			}
			jobID = job.ID
		}
		switch {
		case job.PartType != "" || w.PartID != nil:
			if w.Job != "" && job.PartType == "" {
				return fmt.Errorf("%q does not follow a part; set its part_type first", job.Name)
			}
			if err := attachPart(ctx, tx, job.PartType, v, &w, others); err != nil {
				return err
			}
		case w.PartKm != nil:
			return errors.New("part_km needs a part_id")
		case job.EveryKm > 0 && v.OdometerKm == nil:
			return fmt.Errorf("%q counts km, so the odometer of %s when it was done is required", job.Name, v.Bike)
		}
		if err := resolveWax(ctx, tx, v.DoneOn, &w); err != nil {
			return err
		}
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO work (visit_id, job_id, title, top_up, products, note, part_id, part_km, wax_id, wax_factor)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, v.ID, jobID, strings.TrimSpace(w.Title), w.TopUp, w.Products, w.Note,
			w.PartID, w.PartKm, w.WaxID, w.WaxFactor).Scan(&id); err != nil {
			return err
		}
		for _, m := range w.Measurements {
			if _, err := tx.ExecContext(ctx, "INSERT INTO measurements (work_id, what, value, unit) VALUES (?, ?, ?, ?)",
				id, strings.TrimSpace(m.What), m.Value, strings.TrimSpace(m.Unit)); err != nil {
				return err
			}
		}
	}
	return nil
}

// attachPart works out which part the work was done on, and its km then.
func attachPart(ctx context.Context, tx *sql.Tx, partType string, v maintenance.Visit, w *maintenance.Work, others maintenance.Odometers) error {
	var p *maintenance.Part
	var err error
	if w.PartID != nil {
		if p, err = onePart(ctx, tx, *w.PartID); err != nil {
			return err
		}
		if partType != "" && !maintenance.SameKind(p.Type, partType) { // it may have been at the other end then
			return fmt.Errorf("%s is not a %s", p.Label(), strings.ToLower(partType))
		}
	} else if p, err = fittedPart(ctx, tx, v.Bike, maintenance.Slot{Type: partType}); err != nil {
		return err
	} else if p == nil {
		return fmt.Errorf("no %s is fitted to %s; use fit_part first or give part_id", strings.ToLower(partType), v.Bike)
	}
	w.PartID = &p.ID
	if w.PartKm != nil {
		if !(*w.PartKm >= 0) {
			return errors.New("part_km cannot be negative")
		}
		return nil
	}

	// The part's km can be worked out only for its latest stretch.
	u, fitted := p.Fitted()
	since := u.FittedOn
	if !fitted {
		for _, past := range p.Uses {
			if past.RemovedOn != nil && (since == nil || past.RemovedOn.After(*since)) {
				since = past.RemovedOn
			}
		}
	}
	if since != nil && v.DoneOn.Before(*since) {
		return fmt.Errorf("%s has been used since then, so give part_km: its total km on that day", p.Label())
	}
	km, err := p.Km(withBike(others, v.Bike, v.OdometerKm))
	if err != nil {
		return fmt.Errorf("cannot work out the km of %s; give odometer_km, and other_odometers for other bikes: %w", p.Label(), err)
	}
	w.PartKm = &km
	return nil
}

// withBike adds the reading of one bike, if known, to a copy of the others.
func withBike(others maintenance.Odometers, bike string, km *float64) maintenance.Odometers {
	all := maintenance.Odometers{}
	for b, v := range others {
		all[b] = v
	}
	if km != nil {
		all.Set(bike, *km)
	}
	return all
}

// JobRecord is what a job needs to know about its past.
type JobRecord struct {
	Last  *maintenance.Service // nil if only topped up
	TopUp *maintenance.Service
}

// JobRecords returns the latest service and top-up of each job, by job ID.
func (s *Store) JobRecords(ctx context.Context) (map[int64]JobRecord, error) {
	type row struct {
		jobID int64
		topUp bool
		maintenance.Service
	}
	rows, err := collect(ctx, s.db, func(r *sql.Rows) (x row, err error) {
		var doneOn string
		if err = r.Scan(&x.jobID, &x.topUp, &doneOn, &x.OdometerKm, &x.Lasts); err != nil {
			return
		}
		x.DoneOn, err = time.Parse(maintenance.DateLayout, doneOn)
		return
	}, `SELECT w.job_id, w.top_up, v.done_on, v.odometer_km, w.wax_factor FROM work w JOIN visits v ON v.id = w.visit_id
		WHERE w.job_id IS NOT NULL ORDER BY v.done_on, v.id, w.id`)
	out := map[int64]JobRecord{}
	for _, x := range rows { // oldest first, so the latest stays
		rec := out[x.jobID]
		if x.topUp {
			rec.TopUp = &x.Service
		} else {
			rec.Last = &x.Service
		}
		out[x.jobID] = rec
	}
	return out, err
}

// PartWork is a recurring job done on a part.
type PartWork struct {
	PartID int64
	Job    string
	TopUp  bool
	maintenance.PartService
}

// PartWork lists the recurring jobs done on parts, oldest first.
func (s *Store) PartWork(ctx context.Context) ([]PartWork, error) {
	return collect(ctx, s.db, func(r *sql.Rows) (x PartWork, err error) {
		var doneOn string
		if err = r.Scan(&x.PartID, &x.Job, &x.TopUp, &doneOn, &x.PartKm, &x.Lasts); err != nil {
			return
		}
		x.DoneOn, err = time.Parse(maintenance.DateLayout, doneOn)
		return
	}, `SELECT w.part_id, j.name, w.top_up, v.done_on, w.part_km, w.wax_factor
		FROM work w JOIN visits v ON v.id = w.visit_id JOIN jobs j ON j.id = w.job_id
		WHERE w.part_id IS NOT NULL ORDER BY v.done_on, v.id, w.id`)
}

// VisitFilter narrows History. Zero fields match everything.
type VisitFilter struct {
	Bike, Job string
	PartID    int64
	Limit     int
}

// History lists visits, newest first. It fails on a name that does not exist: no
// answer would look as if the job was never done.
func (s *Store) History(ctx context.Context, f VisitFilter) (out []maintenance.Visit, err error) {
	err = s.inPlainTx(ctx, func(tx *sql.Tx) error {
		if f.Bike = strings.TrimSpace(f.Bike); f.Bike != "" {
			if _, _, err := findBike(ctx, tx, f.Bike); err != nil {
				return err
			}
		}
		if f.Job = strings.TrimSpace(f.Job); f.Job != "" {
			found, err := collect(ctx, tx, scanJob, selectJobs+"WHERE (? = '' OR b.name = ?) AND j.name = ?", f.Bike, f.Bike, f.Job)
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return unknownJob(ctx, tx, f.Bike, f.Job)
			}
		}
		if f.PartID != 0 {
			if _, err := onePart(ctx, tx, f.PartID); err != nil {
				return err
			}
		}
		out, err = history(ctx, tx, f)
		return err
	})
	return out, err
}

func history(ctx context.Context, q querier, f VisitFilter) ([]maintenance.Visit, error) {
	if f.Limit <= 0 {
		f.Limit = -1
	}
	return loadVisits(ctx, q, `WHERE (? = '' OR b.name = ?)
		AND (? = '' OR EXISTS (SELECT 1 FROM work w JOIN jobs j ON j.id = w.job_id WHERE w.visit_id = v.id AND j.name = ?))
		AND (? = 0 OR EXISTS (SELECT 1 FROM work w WHERE w.visit_id = v.id AND w.part_id = ?))
		ORDER BY v.done_on DESC, v.id DESC LIMIT ?`,
		f.Bike, f.Bike, f.Job, f.Job, f.PartID, f.PartID, f.Limit)
}

// Visit returns one visit by its number.
func (s *Store) Visit(ctx context.Context, id int64) (maintenance.Visit, error) {
	return oneVisit(ctx, s.db, id)
}

func oneVisit(ctx context.Context, q querier, id int64) (maintenance.Visit, error) {
	found, err := loadVisits(ctx, q, "WHERE v.id = ?", id)
	if err != nil {
		return maintenance.Visit{}, err
	}
	if len(found) == 0 {
		return maintenance.Visit{}, fmt.Errorf("service %d: %w", id, ErrNotFound)
	}
	return found[0], nil
}

func loadVisits(ctx context.Context, q querier, where string, args ...any) ([]maintenance.Visit, error) {
	visits, err := collect(ctx, q, func(r *sql.Rows) (v maintenance.Visit, err error) {
		var doneOn string
		if err = r.Scan(&v.ID, &v.Bike, &doneOn, &v.OdometerKm, &v.DoneBy, &v.Cost, &v.LabourCost, &v.PartsCost, &v.Note, &v.Advice, &v.AdviceDone); err != nil {
			return
		}
		v.DoneOn, err = time.Parse(maintenance.DateLayout, doneOn)
		return
	}, `SELECT v.id, b.name, v.done_on, v.odometer_km, v.done_by, v.cost, v.labour_cost, v.parts_cost, v.note, v.advice,
		v.advice <> '' AND NOT EXISTS (SELECT 1 FROM todos t WHERE t.visit_id = v.id AND t.done_on IS NULL)
		FROM visits v JOIN bikes b ON b.id = v.bike_id `+where, args...)
	if err != nil {
		return nil, err
	}
	index := make(map[int64]int, len(visits))
	for i, v := range visits {
		index[v.ID] = i
	}
	type measurement struct {
		workID int64
		maintenance.Measurement
	}
	measurements, err := collect(ctx, q, func(r *sql.Rows) (m measurement, err error) {
		err = r.Scan(&m.workID, &m.What, &m.Value, &m.Unit)
		return
	}, "SELECT work_id, what, value, unit FROM measurements WHERE work_id IS NOT NULL ORDER BY id")
	if err != nil {
		return nil, err
	}
	measured := map[int64][]maintenance.Measurement{}
	for _, m := range measurements {
		measured[m.workID] = append(measured[m.workID], m.Measurement)
	}
	type row struct {
		id, visitID int64
		maintenance.Work
	}
	work, err := collect(ctx, q, func(r *sql.Rows) (w row, err error) {
		var job, kind, name, brand, model, wax, product sql.NullString
		if err = r.Scan(&w.id, &w.visitID, &job, &w.Title, &w.TopUp, &w.Products, &w.Note, &w.PartID, &w.PartKm,
			&kind, &name, &brand, &model, &w.WaxID, &w.WaxFactor, &wax, &product); err != nil {
			return
		}
		w.Job = job.String
		if w.PartID != nil {
			w.Part = maintenance.Part{ID: *w.PartID, Type: kind.String, Name: name.String, Brand: brand.String, Model: model.String}.Label()
		}
		if w.WaxID != nil {
			w.Wax = maintenance.Wax{ID: *w.WaxID, Name: wax.String, Product: product.String}.Label()
		}
		w.Measurements = measured[w.id]
		return
	}, `SELECT w.id, w.visit_id, j.name, w.title, w.top_up, w.products, w.note, w.part_id, w.part_km, p.type, p.name, p.brand, p.model,
			w.wax_id, w.wax_factor, x.name, x.product
		FROM work w LEFT JOIN jobs j ON j.id = w.job_id LEFT JOIN parts p ON p.id = w.part_id LEFT JOIN waxes x ON x.id = w.wax_id ORDER BY w.id`)
	if err != nil {
		return nil, err
	}
	for _, w := range work {
		if i, ok := index[w.visitID]; ok {
			visits[i].Work = append(visits[i].Work, w.Work)
		}
	}
	return visits, nil
}
