package store

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// dump reads every row the rider can change.
func dump(t *testing.T, s *Store) map[string][][]any {
	t.Helper()
	out := map[string][][]any{}
	for _, table := range undoable {
		rows, err := s.db.QueryContext(context.Background(), "SELECT * FROM "+table+" ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		columns, _ := rows.Columns()
		for rows.Next() {
			row := make([]any, len(columns))
			ptrs := make([]any, len(columns))
			for i := range row {
				ptrs[i] = &row[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			out[table] = append(out[table], row)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()
	}
	return out
}

// Each step changes the log; undoing them all must walk back through every state.
func TestUndoRevertsEveryKindOfChange(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	jan, feb := on("2026-01-01"), on("2026-02-01")
	turbo := maintenance.Odometers{"turbo": 60.7}
	steps := []func() error{
		func() error { return s.AddBike(ctx, "Turbo") },
		func() error { return s.ShareParts(ctx, "Road", "Turbo", []string{"Chain"}, jan, 50) },
		func() error {
			_, err := s.SaveJob(ctx, JobChange{Bike: "Road", Name: "Wax", PartType: p("Chain"), Notes: p("it's 'hot'\nand good")})
			return err
		},
		func() error {
			_, _, err := s.FitPart(ctx, Fit{Part: newChain("1"), Bike: "Road", On: &jan, OdometerKm: 1000.1, Others: maintenance.Odometers{"turbo": 50}})
			return err
		},
		func() error {
			_, err := s.LogVisit(ctx, visit("2026-01-05", p(1010.3), wax), turbo)
			return err
		},
		func() error { _, err := s.UpdateVisit(ctx, 1, VisitChange{Note: p("n")}); return err },
		func() error {
			_, _, err := s.FitPart(ctx, Fit{Part: PartRef{SameAs: 1}, Bike: "Road", On: &feb, OdometerKm: 1200, Others: turbo})
			return err
		},
		func() error { _, _, err := s.SaveRides(ctx, []RideChange{wetRide}); return err },
		func() error {
			_, _, err := s.SaveRides(ctx, []RideChange{{Bike: "Road", On: &feb, Km: p(40.0), Hours: 1.5, Title: "it's long"}})
			return err
		},
		func() error {
			r := wetRide
			r.Wet = p(false)
			_, _, err := s.SaveRides(ctx, []RideChange{r})
			return err
		},
		func() error {
			_, err := s.SaveTodo(ctx, TodoChange{What: p("it's due"), PartID: p(int64(1)), DueOn: &feb})
			return err
		},
		func() error { _, err := s.UpdateVisit(ctx, 1, VisitChange{Advice: p("later")}); return err },
		func() error { _, err := s.UpdateVisit(ctx, 1, VisitChange{AdviceDone: p(true)}); return err },
		func() error {
			_, err := s.SaveEntry(ctx, EntryChange{Bike: p("Road"), PartID: p(int64(1)), On: &feb, Kind: p("crash"), What: p("it's bent")})
			return err
		},
		func() error { _, err := s.RemoveEntry(ctx, 1); return err }, // takes its checks along
		func() error {
			_, _, err := s.FitPart(ctx, Fit{Part: PartRef{Type: "Front Tire"}, Bike: "Road", On: &jan, OdometerKm: 1000})
			return err
		},
		func() error {
			_, _, err := s.FitPart(ctx, Fit{Part: PartRef{ID: 3, Type: "Rear Tire"}, Bike: "Road", On: &feb, OdometerKm: 1200})
			return err
		},
		func() error {
			_, err := s.SaveMeasurements(ctx, MeasureChange{Bike: "Road", PartID: 1, On: jan, List: []maintenance.Measurement{{What: "it's worn", Value: 0.1, Unit: "%"}}})
			return err
		},
		func() error {
			_, err := s.UpdateVisit(ctx, 1, VisitChange{Work: []maintenance.Work{{Job: "wax", PartID: p(int64(1)), PartKm: p(5.0), Measurements: []maintenance.Measurement{{What: "wear", Value: 1}}}}})
			return err
		},
		func() error {
			_, err := s.SaveWax(ctx, WaxChange{Name: p("Pot"), FilledOn: &jan, PastJob: "Wax", LastsFactor: p(1.5), Add: []maintenance.Additive{{Product: "it's a chip", Pieces: 1, AddedOn: "2026-01-02"}}})
			return err
		},
		func() error { _, err := s.SaveWax(ctx, WaxChange{Replaces: 1, FilledOn: &feb}); return err },
		func() error { return s.UpdateBike(ctx, "Turbo", BikeChange{NewName: p("Trainer")}) },
		func() error { return s.StopSharing(ctx, "Road", "Trainer", nil, feb, 70) },
		func() error { _, err := s.DeletePart(ctx, 1); return err }, // takes uses and work along
		func() error { _, err := s.UpdatePart(ctx, 2, PartChange{Name: p("2")}); return err },
	}
	var states []map[string][][]any
	for i, step := range steps {
		states = append(states, dump(t, s))
		if err := step(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	for i := len(steps) - 1; i >= 0; i-- {
		undone, previous, err := s.UndoLast(ctx)
		if err != nil {
			t.Fatalf("undo step %d: %v", i, err)
		}
		if previous == nil || undone.What == "" {
			t.Errorf("undo step %d: %+v, %+v", i, undone, previous)
		}
		if got := dump(t, s); !reflect.DeepEqual(got, states[i]) {
			t.Errorf("undo step %d (%s):\n got %v\nwant %v", i, undone.What, got, states[i])
		}
	}
}

func TestChangeThatDoesNothingIsNotListed(t *testing.T) {
	s := withWax(t)
	if err := s.AddBike(t.Context(), "Road"); err != nil {
		t.Fatal(err)
	}
	if undone, _, err := s.UndoLast(t.Context()); err != nil || undone.What != `save job "Wax" on road` {
		t.Errorf("undone = %+v, %v", undone, err)
	}
}

func TestBackup(t *testing.T) {
	s := withWax(t)
	dir := filepath.Join(t.TempDir(), "backups")
	day := on("2026-05-01")
	for i := range 20 {
		if done, err := s.Backup(t.Context(), dir, day.AddDate(0, 0, i)); err != nil || !done {
			t.Fatal(done, err)
		}
	}
	if done, err := s.Backup(t.Context(), dir, day.AddDate(0, 0, 19)); err != nil || done {
		t.Errorf("same day again: %v, %v", done, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != keepBackups || files[0].Name() != "cyclokeeper-2026-05-07.db" {
		t.Fatalf("files = %v, %v", files, err)
	}
	if jobs, err := open(t, filepath.Join(dir, files[0].Name())).Jobs(t.Context()); err != nil || len(jobs) != 1 {
		t.Errorf("the copy holds %v, %v", jobs, err)
	}
}
