package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

const testKey = "0123456789abcdef0123456789abcdef"

type withKey struct{}

func (withKey) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+testKey)
	return http.DefaultTransport.RoundTrip(r)
}

func start(t *testing.T) (*httptest.Server, *time.Time) {
	t.Helper()
	t.Parallel() // each test has a database of its own
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "t.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(New(Options{Store: db, Key: testKey, Now: func() time.Time { return now }}))
	t.Cleanup(srv.Close)
	return srv, &now
}

type client struct {
	t *testing.T
	s *mcp.ClientSession
}

func connect(t *testing.T, url string) client {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s, err := c.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: url + "/mcp", HTTPClient: &http.Client{Transport: withKey{}}, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return client{t, s}
}

// call runs a tool, decodes its answer into out and reports whether it succeeded.
func (c client) call(tool string, args, out any) bool {
	c.t.Helper()
	res, err := c.s.CallTool(c.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		c.t.Fatalf("%s: %v", tool, err)
	}
	if res.IsError || out == nil {
		return !res.IsError
	}
	b, err := json.Marshal(res.StructuredContent)
	if err == nil {
		err = json.Unmarshal(b, out)
	}
	if err != nil {
		c.t.Fatalf("%s: %v", tool, err)
	}
	return true
}

func (c client) must(tool string, args, out any) {
	c.t.Helper()
	if !c.call(tool, args, out) {
		c.t.Fatalf("%s(%v) failed", tool, args)
	}
}

type obj = map[string]any

func TestWaxingFromSetupToReminderAndBack(t *testing.T) {
	srv, now := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax chain", "every_km": 300}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Sealant", "every_days": 90}, nil)

	status := func(km float64) map[string]string {
		var out listDueOut
		c.must("list_due", obj{"odometers": []obj{{"bike": "road", "km": km}}}, &out)
		got := map[string]string{}
		for _, j := range out.Jobs {
			got[j.Job] = j.Status
		}
		return got
	}
	expect := func(got map[string]string, wax, sealant string) {
		t.Helper()
		if got["Wax chain"] != wax || got["Sealant"] != sealant {
			t.Errorf("got %v, want wax %s and sealant %s", got, wax, sealant)
		}
	}

	expect(status(1000), "never_logged", "never_logged")
	c.must("log_service", obj{"bike": "Road", "job": "wax chain", "odometer_km": 1000, "note": "chain at 0.3%"}, nil)
	c.must("log_service", obj{"bike": "Road", "job": "Sealant"}, nil)
	expect(status(1100), "ok", "ok")
	expect(status(1310), "due", "ok")

	var logged logServiceOut
	c.must("log_service", obj{"bike": "Road", "job": "Wax chain", "odometer_km": 1310}, &logged)
	expect(status(1320), "ok", "ok")

	if len(logged.Jobs) != 1 || logged.Jobs[0].EveryKm != 300 {
		t.Errorf("jobs = %+v", logged.Jobs)
	}

	// Undoing the second wax makes it due again.
	c.must("delete_service", obj{"id": logged.Logged.ID}, nil)
	expect(status(1320), "due", "ok")

	*now = now.AddDate(0, 0, 90)
	expect(status(1320), "due", "due")

	c.must("save_job", obj{"bike": "Road", "job": "Sealant", "paused": true}, nil)
	if got := status(1320); len(got) != 1 {
		t.Errorf("paused job still listed: %v", got)
	}

	var h historyOut
	c.must("get_history", obj{"bike": "Road"}, &h)
	if len(h.Services) != 2 || h.Services[0].Date != "2026-05-01" {
		t.Errorf("history = %+v", h.Services)
	}
}

func TestMostUrgentFirst(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "MTB", "new": true}, nil)
	for job, km := range map[string]int{"A ok": 1000, "B due": 100} {
		c.must("save_job", obj{"bike": "MTB", "job": job, "every_km": km}, nil)
		c.must("log_service", obj{"bike": "MTB", "job": job, "odometer_km": 0}, nil)
	}
	var out listDueOut
	c.must("list_due", obj{"odometers": []obj{{"bike": "MTB", "km": 150}}}, &out)
	if len(out.Jobs) != 2 || out.Jobs[0].Job != "B due" {
		t.Errorf("jobs = %+v", out.Jobs)
	}
}

func TestMistakesAreRejected(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Road", "new": true}, nil)
	c.must("save_job", obj{"bike": "Road", "job": "Wax", "every_km": 300}, nil)
	for name, call := range map[string]struct {
		tool string
		args obj
	}{
		"misspelt bike in reading": {"list_due", obj{"odometers": []obj{{"bike": "Raod", "km": 1}}}},
		"unknown job":              {"log_service", obj{"bike": "Road", "job": "Polish"}},
		"km job without odometer":  {"log_service", obj{"bike": "Road", "job": "Wax"}},
		"future date":              {"log_service", obj{"bike": "Road", "job": "Wax", "odometer_km": 1, "date": "2026-05-02"}},
		"bad date":                 {"log_service", obj{"bike": "Road", "job": "Wax", "odometer_km": 1, "date": "1 May"}},
		"job without interval":     {"save_job", obj{"bike": "Road", "job": "Nothing"}},
		"unknown service":          {"delete_service", obj{"id": 99}},
		"job and work":             {"log_service", obj{"bike": "Road", "job": "Wax", "odometer_km": 1, "work": []obj{{"title": "x"}}}},
		"nothing done":             {"log_service", obj{"bike": "Road", "odometer_km": 1}},
		"misspelt other bike":      {"log_service", obj{"bike": "Road", "job": "Wax", "odometer_km": 1, "other_odometers": []obj{{"bike": "Trubo", "km": 1}}}},
		"misspelt field":           {"log_service", obj{"bike": "Road", "job": "Wax", "odometer_km": 1, "odometr": 2}},
	} {
		if c.call(call.tool, call.args, nil) {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestWorkshopVisitWithAdvice(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "MTB", "new": true}, nil)
	c.must("save_job", obj{"bike": "MTB", "job": "Fork service", "every_hours": 50, "start_date": "2024-05-01"}, nil)
	due := func() listDueOut {
		var out listDueOut
		c.must("list_due", obj{"hours": []obj{{"bike": "MTB", "job": "Fork service", "hours": 80}}}, &out)
		return out
	}
	if got := due(); got.Jobs[0].Status != "due" || !strings.Contains(got.Jobs[0].LastDone, "never") {
		t.Errorf("counted from new: %+v", got.Jobs)
	}
	var v logServiceOut
	c.must("log_service", obj{"bike": "MTB", "done_by": "Corner Shop", "labour_cost": 60, "parts_cost": 25.5, "advice": "new bushings next time",
		"work": []obj{{"job": "Fork service", "products": "seal kit"}, {"title": "Bleed rear brake", "measurements": []obj{{"what": "rear pad", "value": 1.2, "unit": "mm"}}}}}, &v)
	if *v.Logged.Cost != 85.5 || len(v.Logged.Work) != 2 || v.Logged.Work[1].Measurements[0].Unit != "mm" {
		t.Errorf("logged = %+v", v.Logged)
	}
	if got := due(); len(got.Todos) != 1 || got.Todos[0].ServiceID != v.Logged.ID {
		t.Errorf("todos = %+v", got.Todos)
	}
	c.must("update_service", obj{"id": v.Logged.ID, "advice_done": true}, nil)
	if got := due(); len(got.Todos) != 0 {
		t.Errorf("advice still open: %+v", got.Todos)
	}
}

func TestRetiredBikeGetsNoReminders(t *testing.T) {
	srv, _ := start(t)
	c := connect(t, srv.URL)
	c.must("save_bike", obj{"bike": "Old", "new": true}, nil)
	c.must("save_job", obj{"bike": "Old", "job": "Check", "every_days": 30}, nil)
	c.must("fit_part", obj{"bike": "Old", "type": "Chain", "odometer_km": 0, "replace_after_km": 100}, nil)
	var jobs listJobsOut
	c.must("save_bike", obj{"bike": "Old", "new_name": "Older", "retired": true}, &jobs)
	if len(jobs.Bikes) != 0 || len(jobs.Jobs) != 0 || len(jobs.RetiredBikes) != 1 || jobs.RetiredBikes[0] != "Older" {
		t.Errorf("jobs = %+v", jobs)
	}
	var out listDueOut
	c.must("list_due", obj{}, &out)
	if len(out.Jobs) != 0 {
		t.Errorf("due = %+v", out.Jobs)
	}
}

// Clients keep an old output schema and refuse answers with fields it forbids.
func TestAnswersMayGainFields(t *testing.T) {
	srv, _ := start(t)
	list, err := connect(t, srv.URL).s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		b, err := json.Marshal(tool.OutputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"properties"`) || strings.Contains(string(b), `"additionalProperties"`) {
			t.Errorf("%s: output schema = %s", tool.Name, b)
		}
		if b, _ = json.Marshal(tool.InputSchema); !strings.Contains(string(b), `"additionalProperties":false`) {
			t.Errorf("%s accepts misspelt fields", tool.Name)
		}
	}
}

func TestKeyIsRequired(t *testing.T) {
	srv, _ := start(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	for name, tc := range map[string]struct {
		header, value string
		allowed       bool
	}{
		"none":         {"X-Other", "x", false},
		"wrong bearer": {"Authorization", "Bearer nope", false},
		"empty bearer": {"Authorization", "Bearer ", false},
		"bearer":       {"Authorization", "Bearer " + testKey, true},
		"api key":      {"X-Api-Key", testKey, true},
		"plain key":    {"Authorization", testKey, true},
		"plain wrong":  {"Authorization", "nope", false},
		"auth token":   {"X-Auth-Token", testKey, true},
		"stray spaces": {"X-Api-Key", " " + testKey + " ", true},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/mcp", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set(tc.header, tc.value)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if allowed := res.StatusCode != http.StatusUnauthorized; allowed != tc.allowed {
			t.Errorf("%s: status %d", name, res.StatusCode)
		}
	}
}

func TestRejectionsAreLoggedWithoutTheKey(t *testing.T) {
	var buf strings.Builder
	h := New(Options{Key: testKey, Logger: slog.New(slog.NewTextHandler(&buf, nil))})
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer wrong-secret")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got := buf.String(); !strings.Contains(got, "key_header=Authorization") || strings.Contains(got, "wrong-secret") {
		t.Errorf("log = %s", got)
	}
}

func TestShortKeyLocksTheServer(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	New(Options{Key: ""}).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d", rec.Code)
	}
}

func TestHealth(t *testing.T) {
	srv, _ := start(t)
	res, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("status = %d", res.StatusCode)
	}
}
