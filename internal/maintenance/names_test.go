package maintenance

import (
	"slices"
	"testing"
)

func TestSimilarNames(t *testing.T) {
	known := []string{"Wax chain", "Check front pads", "Sealant", "Fork service"}
	for name, want := range map[string][]string{
		"Wax the chain":    {"Wax chain"},
		"chain waxing":     {"Wax chain"},
		"Wax":              {"Wax chain"},
		"Sealent":          {"Sealant"},
		"Service the fork": {"Fork service"},
		"Check rear pads":  nil,
		"Bleed brakes":     nil,
		"wax chain":        nil, // the same name, not a similar one
		"Rest":             nil,
	} {
		if got := SimilarNames(name, known); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}
