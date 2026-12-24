package maintenance

import (
	"fmt"
	"slices"
	"strings"
)

// Other is the type of a part that has none of its own. Its name says what it is.
const Other = "Other"

// PartTypes are the kinds of part that can be tracked. A bike holds one part of
// each type at a time, and of Other one by each name.
var PartTypes = []string{
	"Bar Tape", "Battery", "Belt", "Bike Computer", "Bottom Bracket",
	"Cassette", "Chain", "Chain Guide", "Chainrings", "Charger", "Cleats", "Crankset",
	"Derailleur Hanger", "Display", "Dropper Cable", "Fenders", "Fork", "Frame", "Freehub",
	"Front Brake", "Front Brake Cable", "Front Brake Lever", "Front Brake Pads", "Front Brake Rotor",
	"Front Derailleur", "Front Hub", "Front Light", "Front Shifter Cable", "Front Tire", "Front Wheel",
	"Gear Hub", "Grips", "Handlebar", "Headset", "Jockey Wheels", "Motor", "Pedals", "Pivot Bearings", "Power Meter", "Rack",
	"Rear Brake", "Rear Brake Cable", "Rear Brake Lever", "Rear Brake Pads", "Rear Brake Rotor",
	"Rear Derailleur", "Rear Hub", "Rear Light", "Rear Shifter Cable", "Rear Shock", "Rear Tire", "Rear Wheel",
	"Saddle", "Seatpost", "Shift Levers", "Shifting Battery", "Stem", Other,
}

// Other words for a type, as riders and other apps use them.
var typeAliases = map[string]string{
	"front shock": "fork", "suspension fork": "fork", "shock": "rear shock",
	"dropper": "seatpost", "dropper post": "seatpost",
	"mudguards": "fenders", "handlebar tape": "bar tape", "head unit": "bike computer", "computer": "bike computer",
	"pulleys": "jockey wheels", "pulley wheels": "jockey wheels", "derailleur pulleys": "jockey wheels",
	"front disc": "front brake rotor", "rear disc": "rear brake rotor",
	"front brake disc": "front brake rotor", "rear brake disc": "rear brake rotor",
	"front rotor": "front brake rotor", "rear rotor": "rear brake rotor",
	"front mech": "front derailleur", "rear mech": "rear derailleur", "hanger": "derailleur hanger",
	"shifters": "shift levers", "linkage bearings": "pivot bearings", "internal gear hub": "gear hub",
}

// ParsePartType returns the official spelling of a part type.
func ParsePartType(s string) (string, error) {
	want := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "tyre", "tire")
	if t, ok := typeAliases[want]; ok {
		want = t
	}
	i := slices.IndexFunc(PartTypes, func(t string) bool { return strings.ToLower(t) == want })
	if i < 0 {
		return "", fmt.Errorf("unknown part type %q; use Other with a name that says what it is, or one of: %s", s, strings.Join(PartTypes, ", "))
	}
	return PartTypes[i], nil
}

// Parts that fit at both ends of a bike, so they can move from one to the other.
var bothEnds = []string{"Brake", "Brake Cable", "Brake Lever", "Brake Pads", "Brake Rotor", "Shifter Cable", "Tire"}

// eitherEnd is a type without its end, or empty if it belongs to one end only.
func eitherEnd(t string) string {
	kind := strings.TrimPrefix(strings.TrimPrefix(t, "Front "), "Rear ")
	if kind == t || !slices.Contains(bothEnds, kind) {
		return ""
	}
	return kind
}

// SameKind says if a part of one type can be used as the other: they are the
// same, or a front and a rear one of something that fits at both ends.
func SameKind(a, b string) bool {
	return a == b || (eitherEnd(a) != "" && eitherEnd(a) == eitherEnd(b))
}

// Slot is a place on a bike that holds one part at a time.
type Slot struct {
	Type string
	Name string // in lower case, and only for Other
}

// Slot says where on a bike the part goes.
func (p Part) Slot() Slot {
	if p.Type != Other {
		return Slot{Type: p.Type}
	}
	return Slot{Type: Other, Name: strings.ToLower(strings.TrimSpace(p.Name))}
}

// Takes says if a part could go in this place, as a rear tyre can in front.
func (s Slot) Takes(p Part) bool {
	return p.Slot() == s || (s.Type != Other && SameKind(s.Type, p.Type))
}

// PartsLike picks the parts that a rider's word stands for: a type that they are
// or once were, or the name of another part. It fails if there is no such type or name.
func PartsLike(parts []Part, s string) ([]Part, error) {
	types, err := PartTypesLike(s)
	var out []Part
	for _, p := range parts {
		called := err != nil && p.Type == Other && (strings.EqualFold(strings.TrimSpace(s), p.Name) || len(SimilarNames(s, []string{p.Name})) > 0)
		was := slices.ContainsFunc(p.Uses, func(u Use) bool { return slices.Contains(types, u.Type) })
		if called || was || slices.Contains(types, p.Type) {
			out = append(out, p)
		}
	}
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return out, nil
}
