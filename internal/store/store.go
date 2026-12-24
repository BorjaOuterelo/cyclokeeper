// Package store keeps bikes, jobs and services in a SQLite file.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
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
`, `
ALTER TABLE bikes ADD COLUMN kind TEXT NOT NULL DEFAULT '';
ALTER TABLE bikes ADD COLUMN brand TEXT NOT NULL DEFAULT '';
ALTER TABLE bikes ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE bikes ADD COLUMN year INTEGER NOT NULL DEFAULT 0;
ALTER TABLE bikes ADD COLUMN size TEXT NOT NULL DEFAULT '';
ALTER TABLE bikes ADD COLUMN weight_kg REAL NOT NULL DEFAULT 0;
ALTER TABLE bikes ADD COLUMN bought_on TEXT;
ALTER TABLE bikes ADD COLUMN price REAL;
ALTER TABLE bikes ADD COLUMN seller TEXT NOT NULL DEFAULT '';
ALTER TABLE bikes ADD COLUMN notes TEXT NOT NULL DEFAULT '';
`, `
-- A new spare was on no bike yet, but was bought for one.
ALTER TABLE parts ADD COLUMN for_bike_id INTEGER REFERENCES bikes(id);
-- A fork could be entered under two types. If a bike has one of each, the second
-- stays apart, by its name.
UPDATE parts SET type = 'Other', name = iif(name = '', 'Front Shock', name) WHERE type = 'Front Shock' AND EXISTS (
	SELECT 1 FROM part_uses mine JOIN part_uses u ON u.bike_id = mine.bike_id JOIN parts p ON p.id = u.part_id
	WHERE mine.part_id = parts.id AND mine.distance_km IS NULL AND u.distance_km IS NULL AND p.type = 'Fork');
UPDATE parts SET type = 'Fork' WHERE type = 'Front Shock';
UPDATE jobs SET part_type = 'Fork' WHERE part_type = 'Front Shock';
UPDATE OR IGNORE shares SET part_type = 'Fork' WHERE part_type = 'Front Shock';
DELETE FROM shares WHERE part_type = 'Front Shock';
`, `
ALTER TABLE bikes ADD COLUMN serial TEXT NOT NULL DEFAULT '';
ALTER TABLE bikes ADD COLUMN registry TEXT NOT NULL DEFAULT '';
ALTER TABLE bikes ADD COLUMN warranty_until TEXT;
ALTER TABLE bikes ADD COLUMN sold_on TEXT;
ALTER TABLE bikes ADD COLUMN sold_price REAL;
ALTER TABLE parts ADD COLUMN serial TEXT NOT NULL DEFAULT '';
ALTER TABLE parts ADD COLUMN bought_on TEXT;
ALTER TABLE parts ADD COLUMN warranty_until TEXT;
-- The service whose bill has the price of the part already.
ALTER TABLE parts ADD COLUMN billed_in INTEGER REFERENCES visits(id) ON DELETE SET NULL;
-- Riding time after one day, up to and including another.
CREATE TABLE ride_hours (
	id      INTEGER PRIMARY KEY,
	bike_id INTEGER NOT NULL REFERENCES bikes(id) ON DELETE CASCADE,
	since   TEXT NOT NULL,
	until   TEXT NOT NULL,
	hours   REAL NOT NULL,
	source  TEXT NOT NULL DEFAULT '',
	UNIQUE (bike_id, since, until)
);
`, `
CREATE TABLE entries (
	id          INTEGER PRIMARY KEY,
	bike_id     INTEGER REFERENCES bikes(id),
	part_id     INTEGER REFERENCES parts(id) ON DELETE SET NULL,
	happened_on TEXT NOT NULL,
	kind        TEXT NOT NULL,
	what        TEXT NOT NULL,
	odometer_km REAL,
	cost        REAL,
	link        TEXT NOT NULL DEFAULT ''
);
CREATE TABLE todos (
	id       INTEGER PRIMARY KEY,
	bike_id  INTEGER REFERENCES bikes(id),
	part_id  INTEGER REFERENCES parts(id) ON DELETE SET NULL,
	visit_id INTEGER UNIQUE REFERENCES visits(id) ON DELETE CASCADE,
	entry_id INTEGER REFERENCES entries(id) ON DELETE CASCADE,
	what     TEXT NOT NULL,
	buy      INTEGER NOT NULL DEFAULT 0,
	due_on   TEXT,
	due_km   REAL,
	added_on TEXT NOT NULL,
	done_on  TEXT
);
-- Advice is open as long as it has an open to-do.
INSERT INTO todos (bike_id, visit_id, what, added_on) SELECT bike_id, id, advice, done_on FROM visits WHERE advice <> '' AND NOT advice_done;
ALTER TABLE visits DROP COLUMN advice_done;
-- Earlier changes were noted with the old columns and types of part, so they can
-- no longer be undone.
DELETE FROM undo_log;
DELETE FROM changes;
`, `
-- What was measured in a service has a work_id, and takes the bike, part and day
-- from there.
CREATE TABLE measurements (
	id          INTEGER PRIMARY KEY,
	work_id     INTEGER REFERENCES work(id) ON DELETE CASCADE,
	bike_id     INTEGER REFERENCES bikes(id),
	part_id     INTEGER REFERENCES parts(id) ON DELETE CASCADE,
	measured_on TEXT,
	what        TEXT NOT NULL COLLATE NOCASE,
	value       REAL NOT NULL,
	unit        TEXT NOT NULL DEFAULT '',
	CHECK ((work_id IS NULL) = (measured_on IS NOT NULL))
);
INSERT INTO measurements (work_id, what, value, unit)
	SELECT w.id, m.value ->> 'what', m.value ->> 'value', coalesce(m.value ->> 'unit', '') FROM work w, json_each(w.measurements) m ORDER BY w.id, m.key;
ALTER TABLE work DROP COLUMN measurements;
ALTER TABLE jobs ADD COLUMN measure TEXT NOT NULL DEFAULT '' COLLATE NOCASE;
ALTER TABLE jobs ADD COLUMN at_most REAL;
ALTER TABLE jobs ADD COLUMN at_least REAL;
ALTER TABLE jobs ADD COLUMN limit_unit TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN figures_from TEXT NOT NULL DEFAULT '';
DELETE FROM undo_log;
DELETE FROM changes;
`, `
-- A tyre can move from front to rear, so each use says what the part was then.
ALTER TABLE part_uses ADD COLUMN type TEXT NOT NULL DEFAULT '';
UPDATE part_uses SET type = (SELECT type FROM parts WHERE id = part_id);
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

// Bike is a bike with its details.
type Bike = maintenance.Bike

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
	return collect(ctx, s.db, scanBike, selectBikes+"ORDER BY name")
}

const selectBikes = `SELECT name, retired, kind, brand, model, year, size, weight_kg, bought_on, price, seller, notes,
	serial, registry, warranty_until, sold_on, sold_price FROM bikes `

func scanBike(r *sql.Rows) (b Bike, err error) {
	var bought, warranty, sold sql.NullString
	if err = r.Scan(&b.Name, &b.Retired, &b.Kind, &b.Brand, &b.Model, &b.Year, &b.Size, &b.WeightKg, &bought, &b.Price, &b.Seller, &b.Notes,
		&b.Serial, &b.Registry, &warranty, &sold, &b.SoldPrice); err != nil {
		return
	}
	err = parseDates(map[**time.Time]sql.NullString{&b.BoughtOn: bought, &b.WarrantyUntil: warranty, &b.SoldOn: sold})
	return
}

// BikeChange describes an edit. Nil fields keep their value.
type BikeChange struct {
	New      bool // the bike is not there yet
	NewName  *string
	Retired  *bool
	Kind     *string
	Brand    *string
	Model    *string
	Year     *int
	Size     *string
	WeightKg *float64
	BoughtOn *time.Time
	Price    *float64
	Seller   *string
	Notes    *string

	Serial, Registry *string
	WarrantyUntil    *time.Time
	SoldOn           *time.Time // also retires the bike
	SoldPrice        *float64

	Clear []string // fields to empty: bought_on, price, warranty_until, sold_on, sold_price
}

// UpdateBike changes a bike's details, renames it, or retires it and brings it
// back. A retired bike keeps its history and gets no reminders. With New it adds
// the bike first.
func (s *Store) UpdateBike(ctx context.Context, name string, c BikeChange) error {
	name = strings.TrimSpace(name)
	what := "update bike " + name
	if c.New {
		what = "add bike " + name
	}
	return s.inTx(ctx, what, func(tx *sql.Tx) error {
		if c.New && name != "" {
			res, err := tx.ExecContext(ctx, "INSERT INTO bikes (name) VALUES (?) ON CONFLICT DO NOTHING", name)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				return fmt.Errorf("there is already a bike called %s; leave new out to change it", name)
			}
		}
		id, name, err := findBike(ctx, tx, name)
		if err != nil {
			return err
		}
		found, err := collect(ctx, tx, scanBike, selectBikes+"WHERE id = ?", id)
		if err != nil {
			return err
		}
		b := found[0]
		wasRetired := b.Retired
		if err := clearFields(c.Clear, map[string]func(){
			"bought_on":      func() { b.BoughtOn = nil },
			"price":          func() { b.Price = nil },
			"warranty_until": func() { b.WarrantyUntil = nil },
			"sold_on":        func() { b.SoldOn = nil },
			"sold_price":     func() { b.SoldPrice = nil },
		}); err != nil {
			return err
		}
		set(&b.Name, c.NewName)
		set(&b.Retired, c.Retired)
		set(&b.Kind, c.Kind)
		set(&b.Brand, c.Brand)
		set(&b.Model, c.Model)
		set(&b.Year, c.Year)
		set(&b.Size, c.Size)
		set(&b.WeightKg, c.WeightKg)
		set(&b.Seller, c.Seller)
		set(&b.Notes, c.Notes)
		set(&b.Serial, c.Serial)
		set(&b.Registry, c.Registry)
		give(&b.BoughtOn, c.BoughtOn)
		give(&b.Price, c.Price)
		give(&b.WarrantyUntil, c.WarrantyUntil)
		give(&b.SoldOn, c.SoldOn)
		give(&b.SoldPrice, c.SoldPrice)
		if c.SoldOn != nil {
			b.Retired = true
		}
		for _, text := range []*string{&b.Name, &b.Kind, &b.Brand, &b.Model, &b.Size, &b.Seller, &b.Notes, &b.Serial, &b.Registry} {
			*text = strings.TrimSpace(*text)
		}
		if err := b.Validate(); err != nil {
			return err
		}
		if other, _, err := findBike(ctx, tx, b.Name); err == nil && other != id {
			return fmt.Errorf("there is already a bike called %s", b.Name)
		} else if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if b.Retired && !wasRetired {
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
		_, err = tx.ExecContext(ctx, `UPDATE bikes SET name = ?, retired = ?, kind = ?, brand = ?, model = ?, year = ?, size = ?,
			weight_kg = ?, bought_on = ?, price = ?, seller = ?, notes = ?, serial = ?, registry = ?, warranty_until = ?,
			sold_on = ?, sold_price = ? WHERE id = ?`,
			b.Name, b.Retired, b.Kind, b.Brand, b.Model, b.Year, b.Size, b.WeightKg, dateOrNil(b.BoughtOn), b.Price, b.Seller, b.Notes,
			b.Serial, b.Registry, dateOrNil(b.WarrantyUntil), dateOrNil(b.SoldOn), b.SoldPrice, id)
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
	Clear      []string // fields to empty: start_date, start_km, at_most, at_least

	Measure         *string // "" takes the limit out
	AtMost, AtLeast *float64
	LimitUnit       *string
	FiguresFrom     *string
}

// SavedJob is a job as it is after a change.
type SavedJob struct {
	maintenance.Job
	Created bool
	AlsoOn  []string // other bikes whose job was renamed along with it
}

// SaveJob creates the job, or changes it if the bike already has one by that
// name. A part takes its record along by the name of the job, so renaming a job
// that follows a part renames it on every bike.
func (s *Store) SaveJob(ctx context.Context, c JobChange) (SavedJob, error) {
	c.Name = strings.TrimSpace(c.Name)
	var saved SavedJob
	err := s.inOdometerTx(ctx, fmt.Sprintf("save job %q on %s", c.Name, c.Bike), func(tx *sql.Tx) error {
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
		if err := clearFields(c.Clear, map[string]func(){
			"start_date": func() { j.StartOn = nil },
			"start_km":   func() { j.StartKm = nil },
			"at_most":    func() { j.AtMost = nil },
			"at_least":   func() { j.AtLeast = nil },
		}); err != nil {
			return err
		}
		set(&j.FiguresFrom, c.FiguresFrom)
		if c.Measure != nil {
			if j.Measure = strings.TrimSpace(*c.Measure); j.Measure == "" {
				j.AtMost, j.AtLeast, j.LimitUnit = nil, nil, ""
			}
		}
		give(&j.AtMost, c.AtMost)
		give(&j.AtLeast, c.AtLeast)
		if c.LimitUnit != nil {
			j.LimitUnit = strings.TrimSpace(*c.LimitUnit)
		}
		if c.PartType != nil && *c.PartType != "" {
			j.StartOn, j.StartKm = nil, nil // the part has its own
		}
		if c.StartOn != nil {
			j.StartOn = c.StartOn
		}
		if c.StartKm != nil {
			j.StartKm = c.StartKm
		}
		if j.PartType != "" {
			if j.PartType, err = maintenance.ParsePartType(j.PartType); err != nil {
				return err
			}
			if j.PartType == maintenance.Other {
				return errNotOther
			}
			if err := refuseBorrowed(ctx, tx, bike, j.PartType); err != nil {
				return err
			}
		}
		if c.NewName != nil {
			old := j.Name
			j.Name = strings.TrimSpace(*c.NewName)
			if saved.AlsoOn, err = renameTwins(ctx, tx, j, old); err != nil {
				return err
			}
		}
		if err := j.Validate(); err != nil {
			return err
		}
		saved.Job, saved.Created = j, j.ID == 0
		var id any
		if j.ID != 0 {
			id = j.ID
		}
		return tx.QueryRowContext(ctx, `
			INSERT INTO jobs (id, bike_id, name, every_km, every_hours, every_days, notes, paused, part_type, top_up_km, wet_factor, start_on, start_km,
				measure, at_most, at_least, limit_unit, figures_from)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET name = excluded.name,
				every_km = excluded.every_km, every_hours = excluded.every_hours,
				every_days = excluded.every_days, notes = excluded.notes, paused = excluded.paused,
				part_type = excluded.part_type, top_up_km = excluded.top_up_km, wet_factor = excluded.wet_factor,
				start_on = excluded.start_on, start_km = excluded.start_km, measure = excluded.measure, at_most = excluded.at_most,
				at_least = excluded.at_least, limit_unit = excluded.limit_unit, figures_from = excluded.figures_from
			RETURNING id`,
			id, bikeID, j.Name, j.EveryKm, j.EveryHours, j.EveryDays, j.Notes, j.Paused, j.PartType,
			j.TopUpKm, j.WetFactor, dateOrNil(j.StartOn), j.StartKm, j.Measure, j.AtMost, j.AtLeast, j.LimitUnit, j.FiguresFrom).Scan(&saved.ID)
	})
	return saved, err
}

// renameTwins gives the jobs of the same name that follow the same type of part
// on other bikes the new name of j too, and returns those bikes.
func renameTwins(ctx context.Context, tx *sql.Tx, j maintenance.Job, old string) ([]string, error) {
	jobs, err := collect(ctx, tx, scanJob, selectJobs+"ORDER BY b.name")
	if err != nil {
		return nil, err
	}
	taken := func(bike string, id int64) error {
		if i := slices.IndexFunc(jobs, func(o maintenance.Job) bool {
			return o.Bike == bike && o.ID != id && strings.EqualFold(o.Name, j.Name)
		}); i >= 0 {
			return fmt.Errorf("%s already has a job called %q", bike, jobs[i].Name)
		}
		return nil
	}
	if err := taken(j.Bike, j.ID); err != nil {
		return nil, err
	}
	var also []string
	for _, o := range jobs {
		if o.ID == j.ID || j.PartType == "" || o.PartType != j.PartType || !strings.EqualFold(o.Name, old) {
			continue
		}
		if err := taken(o.Bike, o.ID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE jobs SET name = ? WHERE id = ?", j.Name, o.ID); err != nil {
			return nil, err
		}
		also = append(also, o.Bike)
	}
	return also, nil
}

// RemoveJob deletes a job entered by mistake. One with a history stays.
func (s *Store) RemoveJob(ctx context.Context, bike, name string) error {
	return s.inTx(ctx, fmt.Sprintf("remove job %q from %s", name, bike), func(tx *sql.Tx) error {
		_, bike, err := findBike(ctx, tx, bike)
		if err != nil {
			return err
		}
		j, err := findJob(ctx, tx, bike, name)
		if err != nil {
			return err
		}
		var times int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM work WHERE job_id = ?", j.ID).Scan(&times); err != nil {
			return err
		}
		if times > 0 {
			return fmt.Errorf("%q was logged %d time(s) on %s, and removing it would lose that; pause it instead", j.Name, times, bike)
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM jobs WHERE id = ?", j.ID)
		return err
	})
}

func findBike(ctx context.Context, tx *sql.Tx, name string) (id int64, official string, err error) {
	err = tx.QueryRowContext(ctx, "SELECT id, name FROM bikes WHERE name = ?", strings.TrimSpace(name)).Scan(&id, &official)
	if errors.Is(err, sql.ErrNoRows) {
		err = unknownBike(ctx, tx, name)
	}
	return
}

// unknownBike and unknownJob name what there is, so that a misspelt name can be
// put right at once.
func unknownBike(ctx context.Context, q querier, name string) error {
	known, err := collect(ctx, q, scanString, "SELECT name FROM bikes ORDER BY name")
	if err != nil {
		return err
	}
	if len(known) == 0 {
		return fmt.Errorf("bike %q: %w; there are no bikes yet", name, ErrNotFound)
	}
	return fmt.Errorf("bike %q: %w; known bikes: %s", name, ErrNotFound, strings.Join(known, ", "))
}

func unknownJob(ctx context.Context, q querier, bike, name string) error {
	known, err := collect(ctx, q, scanString, "SELECT DISTINCT j.name FROM jobs j JOIN bikes b ON b.id = j.bike_id WHERE ? = '' OR b.name = ? ORDER BY j.name", bike, bike)
	if err != nil {
		return err
	}
	switch {
	case bike == "" && len(known) > 0:
		return fmt.Errorf("job %q: %w; known jobs: %s", name, ErrNotFound, strings.Join(known, ", "))
	case bike == "":
		return fmt.Errorf("job %q: %w; there are no jobs yet", name, ErrNotFound)
	case len(known) == 0:
		return fmt.Errorf("job %q: %w; %s has no jobs yet", name, ErrNotFound, bike)
	}
	return fmt.Errorf("job %q: %w; jobs of %s: %s", name, ErrNotFound, bike, strings.Join(known, ", "))
}

// clearFields empties the named fields, for values that were entered by mistake.
func clearFields(names []string, can map[string]func()) error {
	for _, n := range names {
		empty, ok := can[strings.TrimSpace(n)]
		if !ok {
			return fmt.Errorf("%q cannot be cleared here; choose from: %s", n, strings.Join(slices.Sorted(maps.Keys(can)), ", "))
		}
		empty()
	}
	return nil
}

// give is set for a field that may be unknown.
func give[T any](dst **T, v *T) {
	if v != nil {
		*dst = v
	}
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

const selectJobs = `SELECT j.id, b.name, j.name, j.every_km, j.every_hours, j.every_days, j.notes, j.paused, j.part_type,
		j.top_up_km, j.wet_factor, j.start_on, j.start_km, j.measure, j.at_most, j.at_least, j.limit_unit, j.figures_from
	FROM jobs j JOIN bikes b ON b.id = j.bike_id `

func scanJob(r *sql.Rows) (j maintenance.Job, err error) {
	var start sql.NullString
	if err = r.Scan(&j.ID, &j.Bike, &j.Name, &j.EveryKm, &j.EveryHours, &j.EveryDays, &j.Notes, &j.Paused, &j.PartType,
		&j.TopUpKm, &j.WetFactor, &start, &j.StartKm, &j.Measure, &j.AtMost, &j.AtLeast, &j.LimitUnit, &j.FiguresFrom); err != nil {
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
		return maintenance.Job{}, unknownJob(ctx, q, strings.TrimSpace(bike), name)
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
