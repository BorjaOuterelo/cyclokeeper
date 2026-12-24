package server

import (
	"context"
	"errors"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

type spendingIn struct {
	Bike string `json:"bike,omitempty" jsonschema:"the bike's name in the log; all together if omitted"`
	Year int    `json:"year,omitempty" jsonschema:"only this year, with each amount behind it"`
}

type yearSpendingOut struct {
	Year     int     `json:"year,omitempty" jsonschema:"missing for what has no date"`
	Total    float64 `json:"total" jsonschema:"services, parts and other, each amount once"`
	Services float64 `json:"services"`
	Parts    float64 `json:"parts" jsonschema:"parts bought that year, without those on the bill of a service"`
	Other    float64 `json:"other,omitempty" jsonschema:"from diary entries, such as a helmet or a bike fit"`
	NoPrice  int     `json:"parts_without_price,omitempty" jsonschema:"new parts whose price is not known, so the total is too low; tell the user"`
	Bikes    float64 `json:"bikes_bought,omitempty" jsonschema:"whole bikes, not in the total"`
	Sales    float64 `json:"bikes_sold,omitempty" jsonschema:"what sold bikes brought in, not in the total"`
}

type expenseOut struct {
	Date   string   `json:"date,omitempty"`
	Bike   string   `json:"bike,omitempty"`
	Kind   string   `json:"kind" jsonschema:"service, part, bike, sale or other"`
	What   string   `json:"what"`
	Amount *float64 `json:"amount,omitempty" jsonschema:"missing if the price is not known"`
}

type spendingOut struct {
	Years []yearSpendingOut `json:"years" jsonschema:"newest first; amounts are in the user's own currency"`
	Items []expenseOut      `json:"items,omitempty" jsonschema:"with year: each amount, newest first"`
}

func (t *tools) showSpending(ctx context.Context, _ *mcp.CallToolRequest, in spendingIn) (*mcp.CallToolResult, spendingOut, error) {
	out := spendingOut{Years: []yearSpendingOut{}}
	if in.Year != 0 && (in.Year < 1850 || in.Year > 2200) {
		return nil, out, errors.New("the year needs four digits, such as 2026")
	}
	bikes, err := t.store.Bikes(ctx)
	if err != nil {
		return nil, out, err
	}
	if in.Bike != "" {
		if _, err := readOdometers([]odometerIn{{Bike: in.Bike}}, bikes); err != nil {
			return nil, out, err
		}
	}
	parts, err := t.store.Parts(ctx)
	if err != nil {
		return nil, out, err
	}
	visits, err := t.store.History(ctx, store.VisitFilter{})
	if err != nil {
		return nil, out, err
	}
	entries, err := t.store.Entries(ctx)
	if err != nil {
		return nil, out, err
	}
	expenses := slices.DeleteFunc(maintenance.Expenses(bikes, visits, parts, entries), func(e maintenance.Expense) bool {
		return (in.Bike != "" && key(e.Bike) != key(in.Bike)) || (in.Year != 0 && (e.On == nil || e.On.Year() != in.Year))
	})
	for _, y := range maintenance.Spending(expenses) {
		out.Years = append(out.Years, yearSpendingOut{y.Year, y.Total(), y.Services, y.Parts, y.Other, y.NoPrice, y.Bikes, y.Sales})
	}
	if in.Year != 0 {
		for _, e := range expenses {
			out.Items = append(out.Items, expenseOut{dateString(e.On), e.Bike, e.Kind, e.What, e.Amount})
		}
	}
	return nil, out, nil
}

// billDoubts says why the prices of some parts may be counted wrong.
func (t *tools) billDoubts(ctx context.Context, ids ...int64) ([]string, error) {
	parts, err := t.store.Parts(ctx)
	if err != nil {
		return nil, err
	}
	visits, err := t.store.History(ctx, store.VisitFilter{})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range parts {
		if !slices.Contains(ids, p.ID) {
			continue
		}
		for _, d := range maintenance.BillDoubts(p, parts, visits) {
			if !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out, nil
}
