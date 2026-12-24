package server

import (
	"reflect"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/BorjaOuterelo/cyclokeeper/internal/maintenance"
)

// Fields that take one of a few values have a type of their own, so that the
// schema lists the values.
type (
	reason       string
	guideTopic   string
	clearBike    string
	clearJob     string
	clearService string
	clearPart    string
	clearUse     string
	clearTodo    string
	clearEntry   string
	entryKind    string
)

var choices = &jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
	reflect.TypeFor[reason]():       oneOf(append([]string{""}, maintenance.Reasons...)...), // empty is unknown
	reflect.TypeFor[guideTopic]():   oneOf(guideTopics...),
	reflect.TypeFor[clearBike]():    oneOf("bought_on", "price", "warranty_until", "sold_on", "sold_price"),
	reflect.TypeFor[clearJob]():     oneOf("start_date", "start_km", "at_most", "at_least"),
	reflect.TypeFor[clearService](): oneOf("odometer_km", "cost", "labour_cost", "parts_cost"),
	reflect.TypeFor[clearPart]():    oneOf("price", "bought_on", "warranty_until", "billed_in"),
	reflect.TypeFor[clearUse]():     oneOf("fitted_on", "removed_on"),
	reflect.TypeFor[clearTodo]():    oneOf("bike", "part_id", "due_date", "due_km"),
	reflect.TypeFor[clearEntry]():   oneOf("bike", "part_id", "odometer_km", "cost"),
	reflect.TypeFor[entryKind]():    oneOf(maintenance.EntryKinds...),
}}

func oneOf(values ...string) *jsonschema.Schema {
	s := &jsonschema.Schema{Type: "string"}
	for _, v := range values {
		s.Enum = append(s.Enum, v)
	}
	return s
}

func texts[T ~string](in []T) []string {
	var out []string
	for _, v := range in {
		out = append(out, string(v))
	}
	return out
}
