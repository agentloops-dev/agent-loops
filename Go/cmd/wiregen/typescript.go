package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// A schema's type, as TypeScript writes it inline: wiregen compares two fields' types by it
// when it merges shapes (golang.go). The web page's generated.ts went with the web client
// (#10653).

var identifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

func tsOptional(s *Schema, name string) string {
	if s.IsRequired(name) {
		return ""
	}
	return "?"
}

func tsKey(name string) string {
	if identifier.MatchString(name) {
		return name
	}
	return fmt.Sprintf("%q", name)
}

func tsLiteral(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// tsType is the TypeScript for a schema written inline.
func tsType(s *Schema) string {
	switch {
	case s.TSType != "":
		return s.TSType
	case s.Ref != "":
		return s.RefName()
	case s.AnyOf != nil:
		parts := make([]string, len(s.AnyOf))
		for i, m := range s.AnyOf {
			parts[i] = tsType(m)
		}
		return strings.Join(parts, " | ")
	case s.HasConst:
		return tsLiteral(s.Const)
	case s.Enum != nil:
		parts := make([]string, len(s.Enum))
		for i, v := range s.Enum {
			parts[i] = tsLiteral(v)
		}
		return strings.Join(parts, " | ")
	case len(s.Types) > 1:
		parts := make([]string, len(s.Types))
		for i, t := range s.Types {
			parts[i] = tsType(&Schema{Types: []string{t}})
		}
		return strings.Join(parts, " | ")
	}
	return tsPlainType(s)
}

// tsPlainType is the TypeScript for a schema of one JSON type.
func tsPlainType(s *Schema) string {
	switch {
	case s.Is("string"):
		return "string"
	case s.Is("number"), s.Is("integer"):
		return "number"
	case s.Is("boolean"):
		return "boolean"
	case s.Is("null"):
		return "null"
	case s.Is("array"):
		return tsArrayType(s)
	case s.Is("object"):
		return tsObjectType(s)
	}
	return "JSONValue"
}

// tsArrayType is the TypeScript for an array: a tuple for a fixed length, else T[].
func tsArrayType(s *Schema) string {
	if s.Items == nil {
		return "JSONValue[]"
	}
	item := tsType(s.Items)
	if s.MinItems != nil && s.MaxItems != nil && *s.MinItems == *s.MaxItems && *s.MinItems > 0 {
		parts := make([]string, *s.MinItems)
		for i := range parts {
			parts[i] = item
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	if strings.ContainsAny(item, "|&") && !strings.HasPrefix(item, "{") {
		item = "(" + item + ")"
	}
	return item + "[]"
}

// tsObjectType is the TypeScript for an object written inline.
func tsObjectType(s *Schema) string {
	if len(s.Properties) > 0 {
		parts := make([]string, len(s.Properties))
		for i, p := range s.Properties {
			parts[i] = fmt.Sprintf("%s%s: %s", tsKey(p.Name), tsOptional(s, p.Name), tsType(p.Schema))
		}
		return "{ " + strings.Join(parts, "; ") + " }"
	}
	if s.More != nil && s.More.Not != nil {
		return "Record<string, never>"
	}
	if s.More != nil {
		return "Record<string, " + tsType(s.More) + ">"
	}
	return "{}"
}
