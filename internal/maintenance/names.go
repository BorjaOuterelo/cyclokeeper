package maintenance

import (
	"slices"
	"strings"
	"unicode"
)

// SimilarNames picks the names that may mean the same as a new one, such as "Wax
// chain" for "Wax the chain". Jobs are told apart by name, so a second spelling
// would split their history. The very same name is not in the answer.
func SimilarNames(name string, known []string) []string {
	want := keywords(name)
	var out []string
	for _, k := range known {
		have := keywords(k)
		if strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(k)) || len(want) == 0 || len(have) == 0 {
			continue
		}
		short, long := want, have
		if len(short) > len(long) {
			short, long = long, short
		}
		same := true
		for _, w := range short {
			same = same && slices.ContainsFunc(long, func(o string) bool { return w == o || oneTypo(w, o) })
		}
		if same && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// IsWaxing says if the name of a job means a waxing, such as "Wax chain".
func IsWaxing(job string) bool {
	return strings.EqualFold(strings.TrimSpace(job), "wax") || len(SimilarNames("wax", []string{job})) > 0
}

// PartTypesLike finds the types that a rider's word stands for: "tyres" are the
// front and the rear one, but "chain" is not the chainrings.
func PartTypesLike(s string) ([]string, error) {
	t, err := ParsePartType(s)
	if err == nil {
		return []string{t}, nil
	}
	want := keywords(strings.ReplaceAll(strings.ToLower(s), "tyre", "tire"))
	var out []string
	for _, t := range PartTypes {
		have := keywords(t)
		if len(want) > 0 && !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(have, w) }) {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, err
	}
	return out, nil
}

// keywords are the words of a name that carry its meaning, without endings.
func keywords(name string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if slices.Contains([]string{"a", "an", "and", "my", "of", "on", "the"}, w) {
			continue
		}
		for _, end := range []string{"ing", "s", "e"} { // truing, trues, true
			if stem := strings.TrimSuffix(w, end); len(stem) > 2 {
				w = stem
			}
		}
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// oneTypo says if two longer words differ by one letter: changed, added or left out.
func oneTypo(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(x) < 5 || len(y)-len(x) > 1 {
		return false
	}
	i := 0
	for i < len(x) && x[i] == y[i] {
		i++
	}
	if len(x) == len(y) {
		return i == len(x) || string(x[i+1:]) == string(y[i+1:])
	}
	return string(x[i:]) == string(y[i+1:])
}
