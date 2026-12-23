package maintenance

import (
	"slices"
	"testing"
	"time"
)

func TestWaxingsFollowEachChain(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }
	work := func(wax, part int64, d int, km float64) WaxWork {
		return WaxWork{WaxID: wax, Job: "Wax", Bike: "Road", PartID: part, DoneOn: day(d), Km: &km}
	}
	noKm := WaxWork{WaxID: 2, Job: "Wax", Bike: "Gravel", DoneOn: day(9)}
	got := Waxings([]WaxWork{
		work(1, 1, 1, 0), work(1, 1, 5, 300), work(2, 1, 8, 650),
		work(0, 2, 2, 100), work(1, 2, 6, 350), // waxed elsewhere before
		noKm,
	})
	var brought, lasted []float64
	for _, w := range got[1] {
		brought = append(brought, *w.BroughtKm)
		if w.LastedKm != nil {
			lasted = append(lasted, *w.LastedKm)
		}
	}
	if !slices.Equal(brought, []float64{0, 300, 250}) || !slices.Equal(lasted, []float64{300, 350}) {
		t.Errorf("pot 1: brought %v, lasted %v", brought, lasted)
	}
	if two := got[2]; len(two) != 2 || *two[0].BroughtKm != 350 || two[1].BroughtKm != nil {
		t.Errorf("pot 2: %+v", two)
	}
	r := Wax{MaxKm: 1000, Waxings: got[2]}.Evaluate()
	if r.Status != OK || len(r.Missing) != 1 {
		t.Errorf("unknown km not reported: %+v", r)
	}
}

func TestWaxIsDueAtItsFirstLimit(t *testing.T) {
	waxed := func(n int, km float64) (out []Waxing) {
		for range n {
			out = append(out, Waxing{BroughtKm: &km})
		}
		return
	}
	strip := func(pieces float64) Additive { return Additive{Product: "Strip Chip", Pieces: pieces, MaxPieces: 6} }
	for name, tt := range map[string]struct {
		wax  Wax
		want Status
	}{
		"no limits":     {Wax{Waxings: waxed(99, 300)}, OK},
		"fresh":         {Wax{MaxWaxings: 30, MaxKm: 8000, Waxings: waxed(3, 300)}, OK},
		"nearly":        {Wax{MaxWaxings: 30, Waxings: waxed(27, 100)}, Soon},
		"waxings":       {Wax{MaxWaxings: 30, MaxKm: 8000, Waxings: waxed(30, 100)}, Due},
		"km":            {Wax{MaxWaxings: 30, MaxKm: 8000, Waxings: waxed(20, 400)}, Due},
		"some chips":    {Wax{Additives: []Additive{strip(4)}}, OK},
		"full of chips": {Wax{Additives: []Additive{strip(4), {Product: "strip chip ", Pieces: 2}}}, OK},
		"one too many":  {Wax{Additives: []Additive{strip(6), strip(1)}}, Due},
	} {
		if got := tt.wax.Evaluate(); got.Status != tt.want {
			t.Errorf("%s: %+v, want %s", name, got, tt.want)
		}
	}
}
