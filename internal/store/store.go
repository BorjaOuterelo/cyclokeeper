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
`, `
CREATE TABLE parts (
	id         INTEGER PRIMARY KEY,
	type       TEXT NOT NULL,
	name       TEXT NOT NULL DEFAULT '',
	brand      TEXT NOT NULL DEFAULT '',
	model      TEXT NOT NULL DEFAULT '',
	notes      TEXT NOT NULL DEFAULT '',
	weight_kg  REAL NOT NULL DEFAULT 0,
	replace_km REAL NOT NULL DEFAULT 0,
	retired    INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE part_uses (
	id          INTEGER PRIMARY KEY,
	part_id     INTEGER NOT NULL REFERENCES parts(id) ON DELETE CASCADE,
	bike_id     INTEGER NOT NULL REFERENCES bikes(id),
	fitted_on   TEXT,
	fitted_km   REAL,
	removed_on  TEXT,
	distance_km REAL,
	CHECK (distance_km IS NOT NULL OR fitted_km IS NOT NULL)
);
CREATE UNIQUE INDEX one_open_use_per_part ON part_uses (part_id) WHERE distance_km IS NULL;
ALTER TABLE jobs ADD COLUMN part_type TEXT NOT NULL DEFAULT '';
ALTER TABLE services ADD COLUMN part_id INTEGER REFERENCES parts(id) ON DELETE CASCADE;
ALTER TABLE services ADD COLUMN part_km REAL;
CREATE INDEX services_by_part ON services (part_id) WHERE part_id IS NOT NULL;
`, `
ALTER TABLE bikes ADD COLUMN trainer_for INTEGER REFERENCES bikes(id);
CREATE UNIQUE INDEX one_trainer_per_bike ON bikes (trainer_for) WHERE trainer_for IS NOT NULL;
ALTER TABLE part_uses ADD COLUMN borrowed INTEGER NOT NULL DEFAULT 0;
DROP INDEX one_open_use_per_part;
CREATE UNIQUE INDEX one_open_use_per_part ON part_uses (part_id, borrowed) WHERE distance_km IS NULL;
`, `
-- Sharing by part type replaces the trainer link, whose types were fixed.
CREATE TABLE shares (
	id        INTEGER PRIMARY KEY,
	part_type TEXT NOT NULL,
	bike_id   INTEGER NOT NULL REFERENCES bikes(id),
	with_id   INTEGER NOT NULL REFERENCES bikes(id),
	UNIQUE (part_type, with_id),
	CHECK (bike_id <> with_id)
);
INSERT INTO shares (part_type, bike_id, with_id)
	SELECT t.column1, b.trainer_for, b.id FROM bikes b, (VALUES
		('Bottom Bracket'), ('Chain'), ('Chainrings'), ('Crankset'), ('Front Derailleur'), ('Front Shifter Cable'),
		('Pedals'), ('Rear Derailleur'), ('Rear Shifter Cable'), ('Saddle'), ('Shift Levers')) t
	WHERE b.trainer_for IS NOT NULL;
DROP INDEX one_trainer_per_bike;
ALTER TABLE bikes DROP COLUMN trainer_for;
ALTER TABLE bikes ADD COLUMN retired INTEGER NOT NULL DEFAULT 0;

DROP INDEX one_open_use_per_part;
CREATE UNIQUE INDEX one_own_use_per_part ON part_uses (part_id) WHERE distance_km IS NULL AND NOT borrowed;
CREATE UNIQUE INDEX one_open_use_per_bike ON part_uses (part_id, bike_id) WHERE distance_km IS NULL;
ALTER TABLE part_uses ADD COLUMN reason TEXT NOT NULL DEFAULT '';
ALTER TABLE parts ADD COLUMN price REAL;
ALTER TABLE parts ADD COLUMN seller TEXT NOT NULL DEFAULT '';
ALTER TABLE parts ADD COLUMN set_name TEXT NOT NULL DEFAULT '' COLLATE NOCASE;

ALTER TABLE jobs ADD COLUMN top_up_km REAL NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN wet_factor REAL NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN start_on TEXT;
ALTER TABLE jobs ADD COLUMN start_km REAL;

-- One filling of a pot of wax. Additives are a list, as measurements are.
CREATE TABLE waxes (
	id          INTEGER PRIMARY KEY,
	name        TEXT NOT NULL COLLATE NOCASE,
	product     TEXT NOT NULL DEFAULT '',
	notes       TEXT NOT NULL DEFAULT '',
	filled_on   TEXT NOT NULL,
	emptied_on  TEXT,
	max_waxings INTEGER NOT NULL DEFAULT 0,
	max_km      REAL NOT NULL DEFAULT 0,
	lasts_factor REAL NOT NULL DEFAULT 0,
	additives   TEXT NOT NULL DEFAULT '[]'
);

-- A visit holds one or more pieces of work. Each old service becomes a visit
-- with one, and keeps its number.
CREATE TABLE visits (
	id          INTEGER PRIMARY KEY,
	bike_id     INTEGER NOT NULL REFERENCES bikes(id),
	done_on     TEXT NOT NULL,
	odometer_km REAL,
	done_by     TEXT NOT NULL DEFAULT '',
	cost        REAL,
	labour_cost REAL,
	parts_cost  REAL,
	note        TEXT NOT NULL DEFAULT '',
	advice      TEXT NOT NULL DEFAULT '',
	advice_done INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE work (
	id           INTEGER PRIMARY KEY,
	visit_id     INTEGER NOT NULL REFERENCES visits(id) ON DELETE CASCADE,
	job_id       INTEGER REFERENCES jobs(id),
	title        TEXT NOT NULL DEFAULT '',
	top_up       INTEGER NOT NULL DEFAULT 0,
	products     TEXT NOT NULL DEFAULT '',
	note         TEXT NOT NULL DEFAULT '',
	measurements TEXT NOT NULL DEFAULT '[]',
	part_id      INTEGER REFERENCES parts(id) ON DELETE CASCADE,
	part_km      REAL,
	wax_id       INTEGER REFERENCES waxes(id),
	wax_factor   REAL NOT NULL DEFAULT 0,
	CHECK ((job_id IS NULL) = (title <> ''))
);
INSERT INTO visits (id, bike_id, done_on, odometer_km, cost, note)
	SELECT s.id, j.bike_id, s.done_on, s.odometer_km, s.cost, s.note FROM services s JOIN jobs j ON j.id = s.job_id;
INSERT INTO work (visit_id, job_id, part_id, part_km) SELECT id, job_id, part_id, part_km FROM services;
DROP TABLE services;
CREATE INDEX visits_by_date ON visits (done_on, id);
CREATE INDEX work_by_visit ON work (visit_id);
CREATE INDEX work_by_part ON work (part_id) WHERE part_id IS NOT NULL;

CREATE TABLE rides (
	id            INTEGER PRIMARY KEY,
	bike_id       INTEGER NOT NULL REFERENCES bikes(id),
	ridden_on     TEXT NOT NULL,
	km            REAL NOT NULL,
	wet           INTEGER NOT NULL,
	note          TEXT NOT NULL DEFAULT '',
	source_id     TEXT NOT NULL DEFAULT '',
	condition     TEXT NOT NULL DEFAULT '',
	temperature_c REAL,
	humidity      REAL,
	wind_ms       REAL
);
CREATE UNIQUE INDEX one_ride_per_source_id ON rides (source_id) WHERE source_id <> '';

CREATE TABLE changes (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	made_at TEXT NOT NULL,
	what    TEXT NOT NULL
);
CREATE TABLE undo_log (
	id        INTEGER PRIMARY KEY,
	change_id INTEGER NOT NULL REFERENCES changes(id) ON DELETE CASCADE,
	statement TEXT NOT NULL
);
CREATE INDEX undo_by_change ON undo_log (change_id);
`, `
CREATE TABLE odometers (
	id      INTEGER PRIMARY KEY,
	bike_id INTEGER NOT NULL REFERENCES bikes(id) ON DELETE CASCADE,
	read_on TEXT NOT NULL,
	km      REAL NOT NULL,
	source  TEXT NOT NULL DEFAULT '',
	UNIQUE (bike_id, read_on)
);
-- Any ride can be logged now, so whether it was wet may be unknown.
ALTER TABLE rides ADD COLUMN wet_known INTEGER NOT NULL DEFAULT 1;
ALTER TABLE rides ADD COLUMN hours REAL NOT NULL DEFAULT 0;
ALTER TABLE rides ADD COLUMN title TEXT NOT NULL DEFAULT '';
`}

// Store is safe for concurrent use.
type Store struct{ db *sql.DB }

// Open opens the database, creating or upgrading it as needed. Before an upgrade
// it leaves a copy in backupDir, unless that is empty.
func Open(ctx context.Context, path, backupDir string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	// One connection serialises writes, which is plenty for one person.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(ctx, backupDir); err != nil {
		return nil, errors.Join(fmt.Errorf("open %s: %w", path, err), db.Close())
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Ping checks that the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *Store) migrate(ctx context.Context, backupDir string) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("database version %d is newer than this program supports (%d)", version, len(migrations))
	}
	if version > 0 && version < len(migrations) && backupDir != "" {
		if err := s.copyTo(ctx, backupDir, fmt.Sprintf("before-upgrade-from-%d.db", version)); err != nil {
			return fmt.Errorf("back up before upgrading: %w", err)
		}
	}
	// The triggers name every column, so they are rebuilt around migrations.
	if err := s.dropUndoTriggers(ctx); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		err := s.inPlainTx(ctx, func(tx *sql.Tx) error {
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
	return s.createUndoTriggers(ctx)
}

func (s *Store) inPlainTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// Bike is a bike, or something listed as one, such as an indoor trainer.
type Bike struct {
	Name    string
	Retired bool
}

// AddBike adds a bike. Adding one that exists does nothing.
func (s *Store) AddBike(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("bike name is required")
	}
	return s.inTx(ctx, "add bike "+name, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO bikes (name) VALUES (?) ON CONFLICT DO NOTHING", name)
		return err
	})
}

// Bikes lists every bike, retired ones included.
func (s *Store) Bikes(ctx context.Context) ([]Bike, error) {
	return collect(ctx, s.db, func(r *sql.Rows) (b Bike, err error) {
		err = r.Scan(&b.Name, &b.Retired)
		return
	}, "SELECT name, retired FROM bikes ORDER BY name")
}

// UpdateBike renames a bike, or retires it and brings it back. Nil fields keep
// their value. A retired bike keeps its history and gets no reminders.
func (s *Store) UpdateBike(ctx context.Context, name string, newName *string, retired *bool) error {
	return s.inTx(ctx, "update bike "+name, func(tx *sql.Tx) error {
		id, name, err := findBike(ctx, tx, name)
		if err != nil {
			return err
		}
		if newName != nil {
			want := strings.TrimSpace(*newName)
			if want == "" {
				return errors.New("bike name is required")
			}
			if other, _, err := findBike(ctx, tx, want); err == nil && other != id {
				return fmt.Errorf("there is already a bike called %s", want)
			} else if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE bikes SET name = ? WHERE id = ?", want, id); err != nil {
				return err
			}
			name = want
		}
		if retired == nil {
			return nil
		}
		if *retired {
			shares, err := listShares(ctx, tx)
			if err != nil {
				return err
			}
			for _, sh := range shares {
				if sh.Bike == name || sh.With == name {
					return fmt.Errorf("%s shares parts with %s; stop that first", sh.Bike, sh.With)
				}
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE bikes SET retired = ? WHERE id = ?", *retired, id)
		return err
	})
}

// JobChange describes a new job or an edit. Nil fields keep their value.
type JobChange struct {
	Bike, Name string
	EveryKm    *float64
	EveryHours *float64
	EveryDays  *int
	Notes      *string
	Paused     *bool
	PartType   *string // "" stops following a part
	TopUpKm    *float64
	WetFactor  *float64
	StartOn    *time.Time
	StartKm    *float64
	NewName    *string
}

// SaveJob creates the job, or changes it if the bike already has one by that name.
func (s *Store) SaveJob(ctx context.Context, c JobChange) (maintenance.Job, error) {
	c.Name = strings.TrimSpace(c.Name)
	var saved maintenance.Job
	err := s.inTx(ctx, fmt.Sprintf("save job %q on %s", c.Name, c.Bike), func(tx *sql.Tx) error {
		bikeID, bike, err := findBike(ctx, tx, c.Bike)
		if err != nil {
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
		set(&j.PartType, c.PartType)
		set(&j.TopUpKm, c.TopUpKm)
		set(&j.WetFactor, c.WetFactor)
		if c.StartOn != nil {
			j.StartOn = c.StartOn
		}
		if c.StartKm != nil {
			j.StartKm = c.StartKm
		}
		if c.NewName != nil {
			j.Name = strings.TrimSpace(*c.NewName)
			if other, err := findJob(ctx, tx, bike, j.Name); err == nil && other.ID != j.ID {
				return fmt.Errorf("%s already has a job called %q", bike, other.Name)
			}
		}
		if j.PartType != "" {
			if j.PartType, err = maintenance.ParsePartType(j.PartType); err != nil {
				return err
			}
			if err := refuseBorrowed(ctx, tx, bike, j.PartType); err != nil {
				return err
			}
		}
		if err := j.Validate(); err != nil {
			return err
		}
		saved = j
		var id any
		if j.ID != 0 {
			id = j.ID
		}
		return tx.QueryRowContext(ctx, `
			INSERT INTO jobs (id, bike_id, name, every_km, every_hours, every_days, notes, paused, part_type, top_up_km, wet_factor, start_on, start_km)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET name = excluded.name,
				every_km = excluded.every_km, every_hours = excluded.every_hours,
				every_days = excluded.every_days, notes = excluded.notes, paused = excluded.paused,
				part_type = excluded.part_type, top_up_km = excluded.top_up_km, wet_factor = excluded.wet_factor,
				start_on = excluded.start_on, start_km = excluded.start_km
			RETURNING id`,
			id, bikeID, j.Name, j.EveryKm, j.EveryHours, j.EveryDays, j.Notes, j.Paused, j.PartType,
			j.TopUpKm, j.WetFactor, dateOrNil(j.StartOn), j.StartKm).Scan(&saved.ID)
	})
	return saved, err
}

func findBike(ctx context.Context, tx *sql.Tx, name string) (id int64, official string, err error) {
	err = tx.QueryRowContext(ctx, "SELECT id, name FROM bikes WHERE name = ?", strings.TrimSpace(name)).Scan(&id, &official)
	if errors.Is(err, sql.ErrNoRows) {
		err = fmt.Errorf("bike %q: %w", name, ErrNotFound)
	}
	return
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

const selectJobs = `SELECT j.id, b.name, j.name, j.every_km, j.every_hours, j.every_days, j.notes, j.paused, j.part_type,
		j.top_up_km, j.wet_factor, j.start_on, j.start_km
	FROM jobs j JOIN bikes b ON b.id = j.bike_id `

func scanJob(r *sql.Rows) (j maintenance.Job, err error) {
	var start sql.NullString
	if err = r.Scan(&j.ID, &j.Bike, &j.Name, &j.EveryKm, &j.EveryHours, &j.EveryDays, &j.Notes, &j.Paused, &j.PartType,
		&j.TopUpKm, &j.WetFactor, &start, &j.StartKm); err != nil {
		return
	}
	j.StartOn, err = parseDate(start)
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
