package store

import (
	"testing"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

func openTodos(t *testing.T, s *Store) []maintenance.Todo {
	t.Helper()
	got, err := s.Todos(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAdviceIsATodo(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	v := visit("2026-01-01", p(100.0), maintenance.Work{Title: "Bleed"})
	v.Advice = "new cassette soon"
	v = logged(t, s, v)
	got := openTodos(t, s)
	if len(got) != 1 || got[0].What != "new cassette soon" || got[0].Bike != "Road" || *got[0].ServiceID != v.ID || !got[0].AddedOn.Equal(v.DoneOn) {
		t.Fatalf("todos = %+v", got)
	}
	change := func(c VisitChange) maintenance.Visit {
		t.Helper()
		v, err := s.UpdateVisit(ctx, v.ID, c)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	change(VisitChange{Advice: p("new cassette now")})
	if got := openTodos(t, s); len(got) != 1 || got[0].What != "new cassette now" {
		t.Errorf("reworded: %+v", got)
	}
	if v := change(VisitChange{AdviceDone: p(true)}); !v.AdviceDone || len(openTodos(t, s)) != 0 {
		t.Errorf("done: %+v", v)
	}
	if v := change(VisitChange{AdviceDone: p(false)}); v.AdviceDone || len(openTodos(t, s)) != 1 {
		t.Errorf("not done after all: %+v", v)
	}
	if _, err := s.SaveTodo(ctx, TodoChange{ID: got[0].ID, DoneOn: p(on("2026-02-01"))}); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.History(ctx, VisitFilter{}); !h[0].AdviceDone {
		t.Error("the service does not know that its advice was followed")
	}
	if _, err := s.DeleteVisit(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.Todos(ctx, false); len(all) != 0 {
		t.Errorf("advice of a service that never was: %+v", all)
	}
}

func TestTodos(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	c, _ := fit(t, s, Fit{Part: newChain("1"), Bike: "Road", On: p(on("2026-01-01")), OdometerKm: 100})
	may := on("2026-05-01")
	pads, err := s.SaveTodo(ctx, TodoChange{Bike: p("road"), What: p(" Pads "), Buy: p(true), DueOn: &may, DueKm: p(900.0), PartID: &c.ID, AddedOn: may})
	if err != nil || pads.What != "Pads" || pads.Bike != "Road" || pads.Part != c.Label() || !pads.Buy || *pads.DueKm != 900 {
		t.Fatalf("saved = %+v, %v", pads, err)
	}
	if got, err := s.SaveTodo(ctx, TodoChange{ID: pads.ID, Clear: []string{"due_date", "due_km"}}); err != nil || got.DueOn != nil || got.DueKm != nil || got.What != "Pads" {
		t.Errorf("cleared = %+v, %v", got, err)
	}
	_, err = s.SaveTodo(ctx, TodoChange{ID: 99, What: p("x")})
	wantError(t, "unknown", err, "to-do 99")
	_, err = s.SaveTodo(ctx, TodoChange{Bike: p("Raod"), What: p("x")})
	wantError(t, "unknown bike", err, "Road")

	v := visit("2026-05-02", p(200.0), maintenance.Work{Title: "Pads"})
	v.Closes = []int64{pads.ID}
	logged(t, s, v)
	if len(openTodos(t, s)) != 0 {
		t.Error("the work closed it")
	}
	if all, _ := s.Todos(ctx, false); len(all) != 1 || !all[0].DoneOn.Equal(v.DoneOn) {
		t.Errorf("all = %+v", all)
	}
	v.Closes = []int64{99}
	_, err = s.LogVisit(ctx, v, nil)
	wantError(t, "closes nothing", err, "to-do 99")

	if _, err := s.DeletePart(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.Todos(ctx, false); len(all) != 1 || all[0].PartID != nil {
		t.Errorf("a to-do outlives its part: %+v", all)
	}
	if _, err := s.RemoveTodo(ctx, pads.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.Todos(ctx, false); len(all) != 0 {
		t.Errorf("removed: %+v", all)
	}
}

func TestCrashOpensChecks(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	crash, err := s.SaveEntry(ctx, EntryChange{Bike: p("Road"), On: p(on("2026-02-01")), Kind: p("crash"), What: p("Slid on ice"), OdometerKm: p(500.0), Link: p("https://example.com/photo")})
	if err != nil || crash.Bike != "Road" || crash.Link == "" {
		t.Fatalf("crash = %+v, %v", crash, err)
	}
	got := openTodos(t, s)
	if len(got) != 2 || got[0].Bike != "Road" || !got[0].DueOn.Equal(crash.On) || got[1].Bike != "" {
		t.Errorf("checks = %+v", got)
	}
	if _, err := s.SaveEntry(ctx, EntryChange{ID: crash.ID, What: p("Slid on wet leaves")}); err != nil || len(openTodos(t, s)) != 2 {
		t.Errorf("a correction opened more checks, or failed: %v", err)
	}
	_, err = s.SaveEntry(ctx, EntryChange{Bike: p("Road"), On: p(on("2026-02-10")), What: p("Fit"), OdometerKm: p(400.0)})
	wantError(t, "an odometer that goes down", err, "diary entry 1")
	if _, err := s.RemoveEntry(ctx, crash.ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := s.Entries(ctx); len(left) != 0 || len(openTodos(t, s)) != 0 {
		t.Errorf("left = %+v, %+v", left, openTodos(t, s))
	}
}

func TestMergeMovesTodosAndEntries(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	past := func(from, to string) maintenance.Part {
		a, b := on(from), on(to)
		c, err := s.AddPastUse(ctx, PastUse{Part: PartRef{Type: "Chain"}, Bike: "Road", FittedOn: &a, RemovedOn: &b, DistanceKm: 10})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	one, two := past("2026-01-01", "2026-02-01"), past("2026-02-01", "2026-03-01")
	if _, err := s.SaveTodo(ctx, TodoChange{What: p("Measure it"), PartID: &two.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveEntry(ctx, EntryChange{What: p("Noisy"), PartID: &two.ID, On: p(on("2026-02-02"))}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MergeParts(ctx, one.ID, []int64{two.ID}, ""); err != nil {
		t.Fatal(err)
	}
	entries, _ := s.Entries(ctx)
	if todos := openTodos(t, s); todos[0].PartID == nil || *todos[0].PartID != one.ID || entries[0].PartID == nil || *entries[0].PartID != one.ID {
		t.Errorf("left behind: %+v, %+v", todos, entries)
	}
}

func TestUpgradeTurnsAdviceIntoTodos(t *testing.T) {
	s := oldDatabase(t, 8, `
		INSERT INTO bikes (id, name) VALUES (1, 'Road');
		INSERT INTO visits (id, bike_id, done_on, advice, advice_done) VALUES (1, 1, '2026-01-01', 'new cassette', 0), (2, 1, '2026-01-02', 'new chain', 1), (3, 1, '2026-01-03', '', 0);
		INSERT INTO work (visit_id, title) VALUES (1, 'a'), (2, 'b'), (3, 'c');
		INSERT INTO changes (made_at, what) VALUES ('2026-01-01', 'log service');
		INSERT INTO undo_log (change_id, statement) VALUES (1, 'UPDATE visits SET advice_done = 0 WHERE id = 1');`)
	if got := openTodos(t, s); len(got) != 1 || got[0].What != "new cassette" || *got[0].ServiceID != 1 {
		t.Errorf("open = %+v", got)
	}
	h, err := s.History(t.Context(), VisitFilter{})
	if err != nil || h[2].AdviceDone || !h[1].AdviceDone || h[0].AdviceDone {
		t.Errorf("history = %+v, %v", h, err)
	}
	if _, _, err := s.UndoLast(t.Context()); err == nil {
		t.Error("a change from before the upgrade was undone with columns that are gone")
	}
}

func TestSaveBikeAtOnce(t *testing.T) {
	s := withWax(t)
	ctx := t.Context()
	wantError(t, "a typo", s.UpdateBike(ctx, "Raod", BikeChange{Kind: p("road")}), "Road")
	wantError(t, "twice", s.UpdateBike(ctx, "road", BikeChange{New: true}), "already")
	if err := s.UpdateBike(ctx, "Gravel", BikeChange{New: true, Year: p(24)}); err == nil {
		t.Error("the year 24")
	}
	if err := s.UpdateBike(ctx, " Gravel ", BikeChange{New: true, Kind: p("gravel")}); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.Bikes(ctx); len(b) != 2 || b[0].Name != "Gravel" || b[0].Kind != "gravel" {
		t.Errorf("bikes = %+v", b)
	}
	if undone, _, err := s.UndoLast(ctx); err != nil || undone.What != "add bike Gravel" {
		t.Errorf("one change: %+v, %v", undone, err)
	}
	if b, _ := s.Bikes(ctx); len(b) != 1 {
		t.Errorf("bikes = %+v", b)
	}
}
