package maintenance

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// Expense is money spent or, for a sale, received.
type Expense struct {
	On     *time.Time // nil if unknown
	Bike   string
	Kind   string // one of the kinds below
	What   string
	Amount *float64 // nil for a part whose price nobody said
}

// Kinds of expense.
const (
	ServiceBill = "service"
	PartBought  = "part"
	BikeBought  = "bike"
	BikeSold    = "sale"
	OtherCost   = "other"
)

// Expenses lists what was paid, each amount once. A part that is on the bill of a
// service is left out, as the bill has it. A part counts on the day it was
// bought or, if unknown, first fitted. One that came with the bike cost nothing.
func Expenses(bikes []Bike, visits []Visit, parts []Part, entries []Entry) []Expense {
	var out []Expense
	for _, e := range entries {
		if e.Cost != nil {
			out = append(out, Expense{&e.On, e.Bike, OtherCost, e.What, e.Cost})
		}
	}
	bought := map[string]*time.Time{}
	for _, b := range bikes {
		bought[b.Name] = b.BoughtOn
		if b.Price != nil {
			out = append(out, Expense{b.BoughtOn, b.Name, BikeBought, b.Name, b.Price})
		}
		if b.SoldPrice != nil {
			out = append(out, Expense{b.SoldOn, b.Name, BikeSold, b.Name, b.SoldPrice})
		}
	}
	for _, v := range visits {
		if v.Cost != nil {
			out = append(out, Expense{&v.DoneOn, v.Bike, ServiceBill, v.Summary(), v.Cost})
		}
	}
	for _, p := range parts {
		if p.BilledIn != nil {
			continue
		}
		e := Expense{On: p.BoughtOn, Bike: p.ForBike, Kind: PartBought, What: p.Label(), Amount: p.Price}
		if len(p.Uses) > 0 {
			first := p.Uses[max(0, slices.IndexFunc(p.Uses, func(u Use) bool { return !u.Borrowed }))]
			e.Bike = first.Bike
			e.On = cmp.Or(e.On, first.FittedOn)
		}
		original := e.On == nil || (bought[e.Bike] != nil && !e.On.After(*bought[e.Bike]))
		if e.Amount == nil && original {
			continue
		}
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b Expense) int {
		if a.On == nil || b.On == nil {
			return cmp.Compare(boolInt(a.On == nil), boolInt(b.On == nil))
		}
		return b.On.Compare(*a.On)
	})
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// YearSpending sums up the expenses of one year. Whole bikes and sales are not in
// the total, or one of them would hide what upkeep costs.
type YearSpending struct {
	Year                          int // 0 if the date is unknown
	Services, Parts, Bikes, Sales float64
	Other                         float64 // from diary entries, such as a helmet or a bike fit
	NoPrice                       int     // parts without a price
}

// Total is what upkeep cost that year.
func (y YearSpending) Total() float64 { return cents(y.Services + y.Parts + y.Other) }

// Spending adds up expenses by year, newest first and undated ones last.
func Spending(expenses []Expense) []YearSpending {
	years := map[int]*YearSpending{}
	for _, e := range expenses {
		year := 0
		if e.On != nil {
			year = e.On.Year()
		}
		y := years[year]
		if y == nil {
			y = &YearSpending{Year: year}
			years[year] = y
		}
		if e.Amount == nil {
			y.NoPrice++
			continue
		}
		sum := map[string]*float64{ServiceBill: &y.Services, PartBought: &y.Parts, BikeBought: &y.Bikes, BikeSold: &y.Sales, OtherCost: &y.Other}[e.Kind]
		*sum = cents(*sum + *e.Amount)
	}
	var out []YearSpending
	for _, y := range years {
		out = append(out, *y)
	}
	slices.SortFunc(out, func(a, b YearSpending) int { return cmp.Compare(b.Year, a.Year) })
	return out
}

// cents rounds money, so that sums don't gather dust such as 0.30000000000000004.
func cents(v float64) float64 { return math.Round(v*100) / 100 }

// BillDoubts says why the price of a part may be counted wrong: it may be on the
// bill of a service as well, or that bill is too small for it.
func BillDoubts(p Part, parts []Part, visits []Visit) []string {
	var out []string
	forParts := func(v Visit) float64 { // the most that parts can have cost
		switch {
		case v.PartsCost != nil:
			return *v.PartsCost
		case v.Cost == nil || v.LabourCost != nil:
			return 0
		}
		return *v.Cost
	}
	for _, v := range visits {
		if p.Price == nil {
			break
		}
		if p.BilledIn != nil && *p.BilledIn == v.ID {
			var sum float64
			for _, o := range parts {
				if o.BilledIn != nil && *o.BilledIn == v.ID && o.Price != nil {
					sum += *o.Price
				}
			}
			if paid := forParts(v); cents(sum) > cents(paid) {
				out = append(out, fmt.Sprintf("service %d has %.2f for parts, but the parts billed in it cost %.2f; one of the numbers is wrong", v.ID, paid, sum))
			}
		}
		sameDay := slices.ContainsFunc(p.Uses, func(u Use) bool { return u.Bike == v.Bike && u.FittedOn != nil && u.FittedOn.Equal(v.DoneOn) })
		if p.BilledIn == nil && sameDay && forParts(v) > 0 {
			out = append(out, fmt.Sprintf("%s was fitted on the day of service %d: if its price is on the bill of service %d, set billed_in with update_part, or it counts twice", p.Label(), v.ID, v.ID))
		}
	}
	return out
}

const warrantyDays = 30

// WarrantiesEnding lists the warranties that end within a month, soonest first,
// while there is still time to claim.
func WarrantiesEnding(bikes []Bike, parts []Part, today time.Time) []string {
	type end struct {
		what string
		on   time.Time
	}
	var ends []end
	add := func(what string, on *time.Time, retired bool) {
		if on == nil || retired {
			return
		}
		if left := DaysBetween(today, *on); left >= 0 && left <= warrantyDays {
			ends = append(ends, end{what, *on})
		}
	}
	for _, b := range bikes {
		add(b.Name, b.WarrantyUntil, b.Retired)
	}
	for _, p := range parts {
		add(p.Label(), p.WarrantyUntil, p.Retired)
	}
	slices.SortStableFunc(ends, func(a, b end) int { return cmp.Or(a.on.Compare(b.on), strings.Compare(a.what, b.what)) })
	var out []string
	for _, e := range ends {
		out = append(out, fmt.Sprintf("%s: its warranty ends on %s", e.what, e.on.Format(DateLayout)))
	}
	return out
}
