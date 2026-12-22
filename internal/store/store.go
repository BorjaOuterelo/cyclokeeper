// Package store keeps bikes, jobs and services in a SQLite file.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go driver, so the binary needs no C library

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// ErrNotFound means the named bike, job or service does not exist.
var ErrNotFound = errors.New("not found")

// migrations run in order. Never edit one that has been released: append.
var migrations = []string{`
CREATE TABLE bikes (
	id      INTEGER PRIMARY KEY,
	name    TEXT NOT NULL UNIQUE COLLATE NOCASE
);
CREATE TABLE jobs (
	id          INTEGER PRIMARY KEY,
	bike_id     INTEGER NOT NULL REFERENCES bikes(id),
	name        TEXT NOT NULL COLLATE NOCASE,
	every_km    REAL NOT NULL DEFAULT 0,
	every_hours REAL NOT NULL DEFAULT 0,
	every_days  INTEGER NOT NULL DEFAULT 0,
	notes       TEXT NOT NULL DEFAULT '',
	paused      INTEGER NOT NULL DEFAULT 0,
	UNIQUE (bike_id, name)
);
CREATE TABLE services (
	id          INTEGER PRIMARY KEY,
	job_id      INTEGER NOT NULL REFERENCES jobs(id),
	done_on     TEXT NOT NULL,
	odometer_km REAL,
	cost        REAL,
	note        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX services_by_job ON services (job_id, done_on DESC, id DESC);
`}

// Store is safe for concurrent use.
type Store struct{ db *sql.DB }

// Open opens the database, creating or upgrading it as needed.
func Open(ctx context.Context, path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	// One connection serialises writes, which is plenty for one person.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("open %s: %w", path, err), db.Close())
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Ping checks that the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("database version %d is newer than this program supports (%d)", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		err := s.inTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1))
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	return nil
}

func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// AddBike adds a bike. Adding one that exists does nothing.
func (s *Store) AddBike(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("bike name is required")
	}
	_, err := s.db.ExecContext(ctx, "INSERT INTO bikes (name) VALUES (?) ON CONFLICT DO NOTHING", name)
	return err
}

// Bikes lists bike names.
func (s *Store) Bikes(ctx context.Context) ([]string, error) {
	return collect(ctx, s.db, func(r *sql.Rows) (n string, err error) {
		err = r.Scan(&n)
		return
	}, "SELECT name FROM bikes ORDER BY name")
}

// JobChange describes a new job or an edit. Nil fields keep their value.
type JobChange struct {
	Bike, Name string
	EveryKm    *float64
	EveryHours *float64
	EveryDays  *int
	Notes      *string
	Paused     *bool
}

// SaveJob creates the job, or changes it if the bike already has one by that name.
func (s *Store) SaveJob(ctx context.Context, c JobChange) (maintenance.Job, error) {
	c.Name = strings.TrimSpace(c.Name)
	var saved maintenance.Job
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var bikeID int64
		var bike string
		err := tx.QueryRowContext(ctx, "SELECT id, name FROM bikes WHERE name = ?", strings.TrimSpace(c.Bike)).Scan(&bikeID, &bike)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("bike %q: %w", c.Bike, ErrNotFound)
		} else if err != nil {
			return err
		}
		j, err := findJob(ctx, tx, bike, c.Name)
		if errors.Is(err, ErrNotFound) {
			j = maintenance.Job{Bike: bike, Name: c.Name}
		} else if err != nil {
			return err
		}
		set(&j.EveryKm, c.EveryKm)
		set(&j.EveryHours, c.EveryHours)
		set(&j.EveryDays, c.EveryDays)
		set(&j.Notes, c.Notes)
		set(&j.Paused, c.Paused)
		if err := j.Validate(); err != nil {
			return err
		}
		saved = j
		return tx.QueryRowContext(ctx, `
			INSERT INTO jobs (bike_id, name, every_km, every_hours, every_days, notes, paused)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (bike_id, name) DO UPDATE SET
				every_km = excluded.every_km, every_hours = excluded.every_hours,
				every_days = excluded.every_days, notes = excluded.notes, paused = excluded.paused
			RETURNING id`,
			bikeID, j.Name, j.EveryKm, j.EveryHours, j.EveryDays, j.Notes, j.Paused).Scan(&saved.ID)
	})
	return saved, err
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

const selectJobs = `SELECT j.id, b.name, j.name, j.every_km, j.every_hours, j.every_days, j.notes, j.paused
	FROM jobs j JOIN bikes b ON b.id = j.bike_id `

func scanJob(r *sql.Rows) (j maintenance.Job, err error) {
	err = r.Scan(&j.ID, &j.Bike, &j.Name, &j.EveryKm, &j.EveryHours, &j.EveryDays, &j.Notes, &j.Paused)
	return
}

func findJob(ctx context.Context, q querier, bike, name string) (maintenance.Job, error) {
	jobs, err := collect(ctx, q, scanJob, selectJobs+"WHERE b.name = ? AND j.name = ?", strings.TrimSpace(bike), strings.TrimSpace(name))
	if err != nil {
		return maintenance.Job{}, err
	}
	if len(jobs) == 0 {
		return maintenance.Job{}, fmt.Errorf("job %q on bike %q: %w", name, bike, ErrNotFound)
	}
	return jobs[0], nil
}

// Jobs lists every job, paused ones included.
func (s *Store) Jobs(ctx context.Context) ([]maintenance.Job, error) {
	return collect(ctx, s.db, scanJob, selectJobs+"ORDER BY b.name, j.name")
}

// LogService records that a job was done.
func (s *Store) LogService(ctx context.Context, v maintenance.Service) (maintenance.Service, maintenance.Job, error) {
	var job maintenance.Job
	err := s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if job, err = findJob(ctx, tx, v.Bike, v.Job); err != nil {
			return err
		}
		if job.EveryKm > 0 && v.OdometerKm == nil {
			return fmt.Errorf("%q counts km, so the odometer of %s when it was done is required", job.Name, job.Bike)
		}
		if v.OdometerKm != nil && *v.OdometerKm < 0 {
			return errors.New("odometer cannot be negative")
		}
		v.Bike, v.Job = job.Bike, job.Name
		return tx.QueryRowContext(ctx, `INSERT INTO services (job_id, done_on, odometer_km, cost, note)
			VALUES (?, ?, ?, ?, ?) RETURNING id`,
			job.ID, v.DoneOn.Format(maintenance.DateLayout), v.OdometerKm, v.Cost, v.Note).Scan(&v.ID)
	})
	return v, job, err
}

const selectServices = `SELECT s.id, b.name, j.name, s.done_on, s.odometer_km, s.cost, s.note
	FROM services s JOIN jobs j ON j.id = s.job_id JOIN bikes b ON b.id = j.bike_id `

func scanService(r *sql.Rows) (v maintenance.Service, err error) {
	var doneOn string
	if err = r.Scan(&v.ID, &v.Bike, &v.Job, &doneOn, &v.OdometerKm, &v.Cost, &v.Note); err != nil {
		return
	}
	v.DoneOn, err = time.Parse(maintenance.DateLayout, doneOn)
	return
}

// LastServices returns the latest service of each job, by job ID.
func (s *Store) LastServices(ctx context.Context) (map[int64]maintenance.Service, error) {
	type row struct {
		jobID int64
		v     maintenance.Service
	}
	rows, err := collect(ctx, s.db, func(r *sql.Rows) (x row, err error) {
		var doneOn string
		if err = r.Scan(&x.jobID, &x.v.ID, &doneOn, &x.v.OdometerKm); err != nil {
			return
		}
		x.v.DoneOn, err = time.Parse(maintenance.DateLayout, doneOn)
		return
	}, `SELECT job_id, id, done_on, odometer_km FROM services s
		WHERE id = (SELECT id FROM services WHERE job_id = s.job_id ORDER BY done_on DESC, id DESC LIMIT 1)`)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]maintenance.Service, len(rows))
	for _, x := range rows {
		out[x.jobID] = x.v
	}
	return out, nil
}

// History lists services, newest first. Empty bike or job matches all.
func (s *Store) History(ctx context.Context, bike, job string, limit int) ([]maintenance.Service, error) {
	bike, job = strings.TrimSpace(bike), strings.TrimSpace(job)
	return collect(ctx, s.db, scanService, selectServices+`
		WHERE (? = '' OR b.name = ?) AND (? = '' OR j.name = ?)
		ORDER BY s.done_on DESC, s.id DESC LIMIT ?`, bike, bike, job, job, limit)
}

// DeleteService removes one logged service and returns what it was.
func (s *Store) DeleteService(ctx context.Context, id int64) (maintenance.Service, error) {
	var gone maintenance.Service
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		found, err := collect(ctx, tx, scanService, selectServices+"WHERE s.id = ?", id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return fmt.Errorf("service %d: %w", id, ErrNotFound)
		}
		gone = found[0]
		_, err = tx.ExecContext(ctx, "DELETE FROM services WHERE id = ?", id)
		return err
	})
	return gone, err
}

type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func collect[T any](ctx context.Context, q querier, scan func(*sql.Rows) (T, error), query string, args ...any) (out []T, err error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
