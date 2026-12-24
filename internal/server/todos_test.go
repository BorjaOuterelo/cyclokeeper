package server

import (
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func whats(todos []todoOut) string {
	var out []string
	for _, x := range todos {
		out = append(out, x.What+" "+x.Status)
	}
	return strings.Join(out, ", ")
}

func TestTodosAreListedByUrgency(t *testing.T) {
	srv, now := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_bike", obj{"bike": "Old", "new": true}, nil)
	var helmet savedTodoOut
	c.must("save_todo", obj{"what": "Helmet", "buy": true, "due_date": "2026-12-01"}, &helmet)
	if helmet.Bike != "" || !helmet.Buy || helmet.Status != "open" || helmet.AddedOn != "2026-05-01" {
		t.Errorf("saved = %+v", helmet)
	}
	c.must("save_todo", obj{"bike": "road", "what": "Tyres", "due_km": 2000}, nil)
	c.must("save_todo", obj{"bike": "Road", "what": "Bar tape", "due_date": "2026-04-30"}, nil)
	c.must("save_todo", obj{"bike": "Old", "what": "Sell it"}, nil)
	c.must("save_bike", obj{"bike": "Old", "retired": true}, nil)

	var due saveOdometersOut
	c.must("save_odometers", obj{"readings": []obj{{"bike": "Road", "km": 1950}}}, &due)
	if got := whats(due.Todos); got != "Bar tape due, Tyres soon, Helmet open" {
		t.Errorf("todos = %s", got)
	}
	var ahead listDueOut
	c.must("list_due", obj{"planned": []obj{{"bike": "Road", "km": 100}}}, &ahead)
	if x := ahead.Todos[1]; x.Then != "due" || ahead.Todos[2].Then != "open" {
		t.Errorf("after the trip: %+v", ahead.Todos)
	}
	var bike showBikeOut
	c.must("show_bike", obj{"bike": "Road"}, &bike)
	if len(bike.Todos) != 2 {
		t.Errorf("of the bike: %+v", bike.Todos)
	}

	// An old odometer can say that it is due, never that it can wait.
	c.must("save_todo", obj{"bike": "Road", "what": "Pads", "due_km": 3000}, nil)
	*now = now.AddDate(0, 0, 9)
	var old listDueOut
	c.must("list_due", obj{}, &old)
	if x := old.Todos[slices.IndexFunc(old.Todos, func(x todoOut) bool { return x.What == "Pads" })]; x.Status != "needs_reading" || len(x.Missing) != 1 {
		t.Errorf("from an old odometer: %+v", x)
	}

	c.must("save_todo", obj{"id": helmet.ID, "done": true, "done_on": "2026-05-05"}, &helmet)
	if helmet.DoneOn != "2026-05-05" || helmet.Status != "done" {
		t.Errorf("done = %+v", helmet)
	}
	id := helmet.ID
	helmet = savedTodoOut{}
	c.must("save_todo", obj{"id": id, "done": false}, &helmet)
	if helmet.DoneOn != "" || helmet.Status != "open" {
		t.Errorf("not done after all = %+v", helmet)
	}
	c.must("save_todo", obj{"id": helmet.ID, "remove": true}, &helmet)
	c.refused("save_todo", obj{"id": helmet.ID, "what": "x"}, "not found")
	c.refused("save_todo", obj{"id": 2, "remove": true, "what": "x"}, "only id")
	c.refused("save_todo", obj{"what": "x", "due_km": 5}, "bike")
	c.refused("save_todo", obj{"bike": "Road"}, "what")
}

func TestWorkSettlesTodos(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	var pads, chain savedTodoOut
	c.must("save_todo", obj{"bike": "Road", "what": "Replace the rear brake pads"}, &pads)
	c.must("save_todo", obj{"bike": "Road", "what": "Buy a chain", "buy": true}, &chain)
	var fitted fitPartOut
	c.must("fit_part", obj{"bike": "Road", "type": "Rear Brake Pads", "odometer_km": 10}, &fitted)
	if got := whats(fitted.MaySettle); got != "Replace the rear brake pads open" {
		t.Errorf("after fitting pads: %s", got)
	}
	var logged logServiceOut
	c.must("log_service", obj{"bike": "Road", "work": []obj{{"title": "New chain"}}, "closes": []int64{pads.ID}}, &logged)
	if len(logged.MaySettle) != 1 || logged.MaySettle[0].ID != chain.ID {
		t.Errorf("after a chain: %+v", logged.MaySettle)
	}
	var due listDueOut
	c.must("list_due", obj{}, &due)
	if len(due.Todos) != 1 || due.Todos[0].ID != chain.ID {
		t.Errorf("left = %+v", due.Todos)
	}
	c.refused("log_service", obj{"bike": "Road", "work": []obj{{"title": "x"}}, "closes": []int64{99}}, "to-do 99")
}

func TestDiaryEntries(t *testing.T) {
	srv, _ := start(t) // 2026-05-01
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	var crash savedEntryOut
	c.must("save_entry", obj{"bike": "road", "date": "2026-04-02", "kind": "crash", "what": "Slid on ice", "odometer_km": 500, "link": "https://example.com/photo"}, &crash)
	if crash.Entry.Bike != "Road" || crash.Entry.Kind != "crash" || len(crash.Todos) != 2 || crash.Todos[0].Status != "due" || crash.Todos[0].EntryID != crash.Entry.ID {
		t.Errorf("crash = %+v", crash)
	}
	c.must("save_entry", obj{"date": "2026-04-03", "kind": "purchase", "what": "Acme helmet", "cost": 80}, nil)
	c.must("save_entry", obj{"bike": "Road", "date": "2026-04-04", "kind": "bike fit", "what": "Saddle 5 mm up", "cost": 100}, nil)

	var bike showBikeOut
	c.must("show_bike", obj{"bike": "Road"}, &bike)
	if len(bike.Diary) != 2 || bike.Diary[1].Kind != "crash" || bike.Diary[1].EntryID != crash.Entry.ID || bike.Diary[1].Link == "" || *bike.OdometerKm != 500 {
		t.Errorf("diary = %+v", bike.Diary)
	}
	if y := bike.Years; len(y) != 1 || y[0].OtherCost != 100 {
		t.Errorf("years = %+v", y)
	}
	var spent spendingOut
	c.must("show_spending", obj{"year": 2026}, &spent)
	if y := spent.Years[0]; y.Total != 180 || y.Other != 180 || len(spent.Items) != 2 || spent.Items[0].Kind != "other" {
		t.Errorf("spent = %+v", spent)
	}
	for ask, want := range map[string]string{"helmet": "Acme helmet", "crash": "Slid on ice"} {
		var h historyOut
		c.must("get_history", obj{"job": ask}, &h)
		if len(h.Entries) != 1 || h.Entries[0].What != want {
			t.Errorf("history of %s = %+v", ask, h)
		}
	}
	var h historyOut
	c.must("get_history", obj{"bike": "Road"}, &h)
	if len(h.Entries) != 2 {
		t.Errorf("history of the bike = %+v", h.Entries)
	}

	c.must("fit_part", obj{"bike": "Road", "type": "Chain", "odometer_km": 600, "price": 30}, nil)
	var receipt savedEntryOut
	c.must("save_entry", obj{"date": "2026-05-01", "kind": "purchase", "what": "Receipt of the chain", "part_id": 1, "cost": 30, "link": "drawer 2"}, &receipt)
	if len(receipt.Warnings) != 1 || !strings.Contains(receipt.Entry.Part, "Chain") {
		t.Errorf("the chain is paid twice: %+v", receipt)
	}
	id := receipt.Entry.ID
	receipt = savedEntryOut{}
	c.must("save_entry", obj{"id": id, "clear": []string{"cost"}}, &receipt)
	if receipt.Entry.Cost != nil || len(receipt.Warnings) != 0 || receipt.Entry.Link != "drawer 2" {
		t.Errorf("without the cost = %+v", receipt)
	}
	c.must("save_entry", obj{"id": crash.Entry.ID, "remove": true}, nil)
	var due listDueOut
	c.must("list_due", obj{}, &due)
	if len(due.Todos) != 0 {
		t.Errorf("checks of a crash that never was: %+v", due.Todos)
	}
	c.refused("save_entry", obj{"bike": "Road", "what": "x", "date": "2027-01-01"}, "future")
	c.refused("save_entry", obj{"bike": "Road", "what": "x"}, "date")
}

// A name misspelt must not become a second bike.
func TestSaveBikeNeedsNew(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	var out savedBikeOut
	c.must("save_bike", obj{"bike": "Road", "new": true, "kind": "road", "size": "54"}, &out)
	if out.Bike.Name != "Road" || out.Bike.Size != "54" || len(out.Bikes) != 1 {
		t.Errorf("added = %+v", out)
	}
	c.refused("save_bike", obj{"bike": "Raod", "kind": "road"}, "known bikes: Road", "new")
	c.refused("save_bike", obj{"bike": "Road", "new": true}, "already")
}

func TestSaveRides(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	var out saveRidesOut
	c.must("save_rides", obj{"rides": []obj{{"bike": "Road", "date": "2026-04-01", "km": 40, "title": "Hills"}, {"bike": "Road", "date": "2026-04-02", "km": 20, "wet": false}}}, &out)
	if out.Added != 2 || len(out.Rides) != 2 || !out.Rides[0].Unasked || out.Rides[1].Unasked {
		t.Fatalf("saved = %+v", out)
	}
	id := out.Rides[0].ID
	out = saveRidesOut{}
	c.must("save_rides", obj{"rides": []obj{{"id": id, "wet": true, "note": "puddles"}}}, &out)
	if r := out.Rides[0]; out.Updated != 1 || !r.Wet || r.Unasked || r.Km != 40 || r.Title != "Hills" || r.Note != "puddles" {
		t.Errorf("answered = %+v", out)
	}
	c.refused("save_rides", obj{"rides": []obj{{"bike": "Road", "date": "2026-04-03", "km": 1}, {"bike": "Raod", "date": "2026-04-03", "km": 1}}}, "ride 2", "known bikes")
}

func TestImportAnotherStretchOfAPart(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	var out listPartsOut
	c.must("import_parts", obj{"bike": "Road", "parts": []obj{{"type": "Chain", "distance_km": 500, "fitted_on": "2025-01-01", "removed_on": "2025-02-01", "keep": true}}}, &out)
	c.must("import_parts", obj{"bike": "Road", "parts": []obj{{"part_id": out.Parts[0].ID, "distance_km": 300, "fitted_on": "2025-03-01", "removed_on": "2025-04-01"}}}, &out)
	if p := out.Parts[0]; len(p.Uses) != 2 || *p.TotalKm != 800 || p.Where != "shelf" {
		t.Errorf("two stretches = %+v", p)
	}
	c.refused("import_parts", obj{"bike": "Road", "parts": []obj{{"part_id": 1, "spare": true}}}, "line 1", "part_id")
	c.refused("import_parts", obj{"bike": "Road", "parts": []obj{{"distance_km": 5}}}, "type")
}

// An assistant that connected before the change still has the old names.
func TestOldToolsStillWork(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("add_bike", obj{"name": "Road"}, nil)
	c.must("add_bike", obj{"name": "Road"}, nil) // changes nothing
	c.must("update_bike", obj{"bike": "Road", "kind": "road"}, nil)
	var ride rideOut
	c.must("log_ride", obj{"bike": "Road", "date": "2026-04-01", "km": 40, "wet": true, "ride_id": "7"}, &ride)
	var rides saveRidesOut
	c.must("import_rides", obj{"rides": []obj{{"bike": "Road", "date": "2026-04-01", "km": 40, "title": "Mud", "ride_id": "7"}}}, &rides)
	if !ride.Wet || rides.Updated != 1 {
		t.Errorf("rides = %+v, %+v", ride, rides)
	}
	c.must("add_past_part", obj{"bike": "Road", "type": "Chain", "distance_km": 5}, nil)

	var names []string
	for tool, err := range c.s.Tools(t.Context(), &mcp.ListToolsParams{}) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, tool.Name)
	}
	for _, old := range oldTools {
		if slices.Contains(names, old) {
			t.Errorf("%s is listed", old)
		}
		if strings.Contains(instructions, old) {
			t.Errorf("the instructions name %s", old)
		}
		for _, topic := range guideTopics {
			if text, _ := guides.ReadFile("guides/" + topic + ".md"); strings.Contains(string(text), old) {
				t.Errorf("the guide %s names %s", topic, old)
			}
		}
	}
	if !slices.Contains(names, "save_bike") || len(names) > 32 {
		t.Errorf("%d tools: %v", len(names), names)
	}
}
