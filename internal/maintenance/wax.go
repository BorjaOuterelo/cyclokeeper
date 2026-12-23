package maintenance

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Additive is something put into a pot of wax, such as a chip that makes each
// waxing last longer. It stays in that wax until the wax is changed.
type Additive struct {
	Product   string  `json:"product" jsonschema:"always worded the same way, such as Endurance Chip"`
	Pieces    float64 `json:"pieces" jsonschema:"how many pieces went in"`
	MaxPieces float64 `json:"max_pieces,omitempty" jsonschema:"the most pieces this wax can take, if the maker sets a limit; one more needs fresh wax"`
	AddedOn   string  `json:"added_on,omitempty" jsonschema:"YYYY-MM-DD; today if omitted"`
}

// Wax is one filling of a pot. New wax in the same pot is a new filling.
type Wax struct {
	ID         int64 // permanent, and shown to the rider as #ID
	Name       string
	Product    string
	Notes      string
	FilledOn   time.Time
	EmptiedOn  *time.Time // nil while in use
	MaxWaxings int        // change it after this many waxings; 0 is no limit
	MaxKm      float64    // change it after this many km; 0 is no limit
	// LastsFactor is how many times a job's every_km a waxing with it lasts, such
	// as 1.5 with an additive for endurance. 0 means once, like plain wax.
	LastsFactor float64
	Additives   []Additive
	Waxings     []Waxing // oldest first
}

// Waxing is one chain waxed in a pot.
type Waxing struct {
	DoneOn time.Time
	Bike   string
	Part   string
	// BroughtKm is how far the chain had gone since it was waxed before. That
	// riding is what carries dirt into the pot. Nil means unknown.
	BroughtKm *float64
	// LastedKm is how far it went until the next waxing. Nil until then.
	LastedKm *float64
}

// Validate reports whether the details make sense.
func (w Wax) Validate() error {
	if strings.TrimSpace(w.Name) == "" {
		return errors.New("the wax needs a name, such as Pot 1")
	}
	if w.MaxWaxings < 0 || !(w.MaxKm >= 0) { // also catches NaN
		return errors.New("limits cannot be negative")
	}
	if w.LastsFactor != 0 && !(w.LastsFactor >= 0.2 && w.LastsFactor <= 5) {
		return errors.New("lasts_factor must be between 0.2 and 5; 1 is like plain wax")
	}
	if w.EmptiedOn != nil && w.EmptiedOn.Before(w.FilledOn) {
		return errors.New("the wax cannot be emptied before it was filled")
	}
	for _, a := range w.Additives {
		if strings.TrimSpace(a.Product) == "" || !(a.Pieces > 0) || !(a.MaxPieces >= 0) {
			return errors.New("an additive needs a product and how many pieces went in")
		}
		on, err := time.Parse(DateLayout, a.AddedOn)
		if err != nil {
			return fmt.Errorf("date %q is not YYYY-MM-DD", a.AddedOn)
		}
		if on.Before(w.FilledOn) || (w.EmptiedOn != nil && on.After(*w.EmptiedOn)) {
			return fmt.Errorf("%s was added on %s, when this wax was not in the pot", a.Product, a.AddedOn)
		}
	}
	return nil
}

// Label describes the wax to a person.
func (w Wax) Label() string {
	label := fmt.Sprintf("%s #%d", w.Name, w.ID)
	if w.Product != "" {
		label += " (" + w.Product + ")"
	}
	return label
}

// Km is how far the chains had gone before their waxings, all together.
func (w Wax) Km() float64 {
	var km float64
	for _, x := range w.Waxings {
		if x.BroughtKm != nil {
			km += *x.BroughtKm
		}
	}
	return km
}

// Evaluate says whether the wax should be changed. Whichever limit is reached
// first makes it due.
func (w Wax) Evaluate() Result {
	res := Result{Status: OK}
	measure := func(used, limit float64, unit string) {
		if limit == 0 {
			return
		}
		res.Usage = append(res.Usage, fmt.Sprintf("%.0f of %.0f %s", used, limit, unit))
		s := OK
		if used >= limit {
			s = Due
		} else if used >= limit*soonFraction {
			s = Soon
		}
		if s.Rank() < res.Status.Rank() {
			res.Status = s
		}
	}
	measure(float64(len(w.Waxings)), float64(w.MaxWaxings), "waxings")
	measure(w.Km(), w.MaxKm, "km ridden before its waxings")

	var products []string // in the order they went in
	pieces, limits, names := map[string]float64{}, map[string]float64{}, map[string]string{}
	for _, a := range w.Additives {
		k := strings.ToLower(strings.TrimSpace(a.Product))
		if _, seen := names[k]; !seen {
			products, names[k] = append(products, k), strings.TrimSpace(a.Product)
		}
		pieces[k] += a.Pieces
		limits[k] = cmp.Or(a.MaxPieces, limits[k])
	}
	for _, k := range products {
		// Full is fine: the wax can still be used, only not with more of this.
		switch line := fmt.Sprintf("%g of %g pieces of %s", pieces[k], limits[k], names[k]); {
		case limits[k] == 0:
		case pieces[k] > limits[k]:
			res.Usage, res.Status = append(res.Usage, line+", too many for this wax"), Due
		case pieces[k] == limits[k]:
			res.Usage = append(res.Usage, line+", so the next one needs fresh wax")
		default:
			res.Usage = append(res.Usage, line)
		}
	}

	if w.MaxKm > 0 {
		unknown := 0
		for _, x := range w.Waxings {
			if x.BroughtKm == nil {
				unknown++
			}
		}
		if unknown > 0 {
			res.Missing = append(res.Missing, fmt.Sprintf("the km of %d waxings are unknown, so the real km are higher", unknown))
		}
	}
	return res
}

// WaxWork is a full service that may have used wax from a pot.
type WaxWork struct {
	WaxID  int64 // 0 if it used none
	Job    string
	Bike   string
	PartID int64 // 0 if the job counts the km of the bike
	Part   string
	DoneOn time.Time
	Km     *float64 // of the part, or else of the bike
}

// Waxings works out the waxings of each pot, oldest first. It needs every full
// service, since the one before or after may have used another pot or none.
func Waxings(all []WaxWork) map[int64][]Waxing {
	type series struct {
		partID    int64
		bike, job string
	}
	groups := map[series][]WaxWork{}
	for _, w := range all {
		k := series{partID: w.PartID, job: strings.ToLower(w.Job)}
		if w.PartID == 0 {
			k.bike = w.Bike
		}
		groups[k] = append(groups[k], w)
	}
	out := map[int64][]Waxing{}
	for _, list := range groups {
		var known []WaxWork
		for _, w := range list {
			if w.Km != nil {
				known = append(known, w)
			} else if w.WaxID != 0 {
				out[w.WaxID] = append(out[w.WaxID], Waxing{DoneOn: w.DoneOn, Bike: w.Bike, Part: w.Part})
			}
		}
		// By km, like Lasted: a service may be logged late, or with a wrong date.
		slices.SortStableFunc(known, func(a, b WaxWork) int { return cmp.Compare(*a.Km, *b.Km) })
		for i, w := range known {
			if w.WaxID == 0 {
				continue
			}
			// A chain is stripped before its first waxing, so it brings nothing.
			x := Waxing{DoneOn: w.DoneOn, Bike: w.Bike, Part: w.Part, BroughtKm: new(float64)}
			if i > 0 {
				*x.BroughtKm = *w.Km - *known[i-1].Km
			}
			if i+1 < len(known) {
				km := *known[i+1].Km - *w.Km
				x.LastedKm = &km
			}
			out[w.WaxID] = append(out[w.WaxID], x)
		}
	}
	for _, list := range out {
		slices.SortFunc(list, func(a, b Waxing) int {
			return cmp.Or(a.DoneOn.Compare(b.DoneOn), cmp.Compare(a.Part, b.Part))
		})
	}
	return out
}
