package mcp

import (
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// The input schemas (design 7.1, "Arguments are strict"). Every schema is
// an object that refuses a member it does not name (additionalProperties
// false), with enumerations as enum, the field limits as maxLength,
// maxItems and ranges, and dates, times and ids as patterns. The SDK checks
// every call's arguments against its tool's schema before the tool runs,
// and answers a refusal as a tool error; the tool then parses each value
// with wire's parsers, so that what reaches ops is what the API would
// take. Every schema is built once, at start-up, so that the SDK's schema
// cache, keyed by the schema's pointer, resolves each once.

// The patterns of design 7.4's dates, times and ids.
const (
	datePattern = `^[0-9]{4}-[0-9]{2}-[0-9]{2}$`
	timePattern = `^[0-9]{2}:[0-9]{2}$`
	uuidPattern = `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`
)

// The lengths of design 7.4's task references and names.
const (
	minRef         = 4
	maxRef         = 36
	maxNameOrID    = 100
	maxDescription = 20_000
	maxCommentBody = 20_000
	maxTitle       = 500
	maxRRule       = 500
	maxWhere       = 2_000
	maxSearch      = 100
	maxLeadDays    = 3_660
)

// property is one member of an object schema.
type property struct {
	name     string
	schema   *jsonschema.Schema
	required bool
}

func optional(name string, s *jsonschema.Schema) property { return property{name: name, schema: s} }

func required(name string, s *jsonschema.Schema) property {
	return property{name: name, schema: s, required: true}
}

// object is an object schema of props, in their order, refusing every
// other member.
func object(props ...property) *jsonschema.Schema {
	s := &jsonschema.Schema{
		Type:                 "object",
		Properties:           map[string]*jsonschema.Schema{},
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
	}
	for _, p := range props {
		s.Properties[p.name] = p.schema
		s.PropertyOrder = append(s.PropertyOrder, p.name)
		if p.required {
			s.Required = append(s.Required, p.name)
		}
	}
	return s
}

func ptr[T any](v T) *T { return &v }

// text is a string of minLen to maxLen characters.
func text(description string, minLen, maxLen int) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "string", Description: description, MinLength: ptr(minLen), MaxLength: ptr(maxLen)}
}

// integer is an integer from lo to hi.
func integer(description string, lo, hi int) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "integer", Description: description,
		Minimum: ptr(float64(lo)), Maximum: ptr(float64(hi))}
}

// atLeast is an integer of lo or more.
func atLeast(description string, lo int) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "integer", Description: description, Minimum: ptr(float64(lo))}
}

func boolean(description string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "boolean", Description: description}
}

// enum is one of values.
func enum(description string, values ...string) *jsonschema.Schema {
	s := &jsonschema.Schema{Type: "string", Description: description}
	for _, v := range values {
		s.Enum = append(s.Enum, v)
	}
	return s
}

// date is a date, YYYY-MM-DD.
func date(description string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "string", Description: description, Pattern: datePattern}
}

// timeOfDay is a time of day, HH:MM.
func timeOfDay(description string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "string", Description: description, Pattern: timePattern}
}

// id is a full id, a UUID.
func id(description string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "string", Description: description, Format: "uuid", Pattern: uuidPattern}
}

// ref is a task reference: a short id as a list showed it, a longer prefix
// of the id, or the whole id.
func ref(description string) *jsonschema.Schema { return text(description, minRef, maxRef) }

// nameOrID is a project's, a label's or a saved filter's name or full id.
func nameOrID(description string) *jsonschema.Schema { return text(description, 1, maxNameOrID) }

// list is an array of at most maxItems items.
func list(description string, items *jsonschema.Schema, maxItems int) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "array", Description: description, Items: items, MaxItems: ptr(maxItems)}
}

// nullable is s or null; null clears the member it is given for.
func nullable(s *jsonschema.Schema) *jsonschema.Schema {
	n := *s
	n.Types = []string{"null", s.Type}
	n.Type = ""
	if n.Enum != nil {
		n.Enum = append(append([]any{}, n.Enum...), nil)
	}
	return &n
}

// withDefault is s with the default value v, which the SDK fills in for
// an absent member before the tool sees it.
func withDefault(s *jsonschema.Schema, v any) *jsonschema.Schema {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("mcp: a default that does not encode: %v", err))
	}
	s.Default = raw
	return s
}

// noArguments is the schema of a tool that takes none.
func noArguments() *jsonschema.Schema { return object() }

// argError is a tool's own refusal of an argument the schema let through,
// naming the member, as every refusal does (design 7.1); with no member,
// a refusal of the arguments together, whose message names the members.
type argError struct{ member, message string }

func (e *argError) Error() string {
	if e.member == "" {
		return e.message
	}
	return e.member + ": " + e.message
}

var uuidShape = regexp.MustCompile(uuidPattern)

// parseID reads an id member: a UUID in its usual 36-character form.
func parseID(member, s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil || !uuidShape.MatchString(s) {
		return uuid.Nil, &argError{member, "not an id: give the full id, as a list or get_task gave it"}
	}
	return id, nil
}

// parseDate reads a date member, YYYY-MM-DD, with wire's parser.
func parseDate(member, s string) (wire.Date, error) {
	d, err := wire.ParseDate(s)
	if err != nil {
		return wire.Date{}, &argError{member, "not a date: give YYYY-MM-DD, a day that exists"}
	}
	return d, nil
}

// parseTime reads a time member, HH:MM, with wire's parser.
func parseTime(member, s string) (wire.TimeOfDay, error) {
	t, err := wire.ParseTimeOfDay(s)
	if err != nil {
		return wire.TimeOfDay{}, &argError{member, "not a time: give HH:MM, from 00:00 to 23:59"}
	}
	return t, nil
}

// optDate is parseDate of a member that may be absent (nil).
func optDate(member string, s *string) (*wire.Date, error) {
	if s == nil {
		return nil, nil
	}
	d, err := parseDate(member, *s)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// optTime is parseTime of a member that may be absent (nil).
func optTime(member string, s *string) (*wire.TimeOfDay, error) {
	if s == nil {
		return nil, nil
	}
	t, err := parseTime(member, *s)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// patchOf turns an Optional member read as text into the Optional ops
// takes, parsing a value with parse: absent stays absent, null stays null.
func patchOf[T any](member string, o wire.Optional[string], parse func(member, s string) (T, error)) (wire.Optional[T], error) {
	switch {
	case !o.Set:
		return wire.Optional[T]{}, nil
	case o.Null:
		return wire.Null[T](), nil
	}
	v, err := parse(member, o.Value)
	if err != nil {
		return wire.Optional[T]{}, err
	}
	return wire.Some(v), nil
}
