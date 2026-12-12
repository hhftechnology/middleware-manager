package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

// orderedField is one named field of a JSON object, written in the order given
// rather than the order a map would iterate in.
type orderedField struct {
	name  string
	value interface{}
	// omit drops the field entirely, the way `json:",omitempty"` would.
	omit bool
}

// marshalOrderedObject writes a JSON object with the named fields first, in the
// order given, followed by every key of extra in sorted order.
//
// The named fields exist so the response matches the field order the upstream
// used, which keeps a diff of two configurations readable. The extra map exists
// so a field this service has never heard of still reaches Traefik: the proxy
// is additive, and a key it does not recognise belongs to whoever sent it.
// Sorting the remainder keeps the output byte-identical across renders, which
// map iteration would not.
func marshalOrderedObject(fields []orderedField, extra map[string]interface{}) ([]byte, error) {
	named := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		named[f.name] = struct{}{}
	}

	extraKeys := make([]string, 0, len(extra))
	for key := range extra {
		if _, isNamed := named[key]; isNamed {
			// A named field owns the key; the duplicate would produce invalid
			// JSON and a parser would read whichever copy came last.
			continue
		}
		extraKeys = append(extraKeys, key)
	}
	sort.Strings(extraKeys)

	var buf bytes.Buffer
	buf.WriteByte('{')
	first := true

	write := func(name string, value interface{}) error {
		encoded, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("failed to encode field %q: %w", name, err)
		}
		if !first {
			buf.WriteByte(',')
		}
		first = false
		key, err := json.Marshal(name)
		if err != nil {
			return fmt.Errorf("failed to encode field name %q: %w", name, err)
		}
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(encoded)
		return nil
	}

	for _, f := range fields {
		if f.omit {
			continue
		}
		if err := write(f.name, f.value); err != nil {
			return nil, err
		}
	}
	for _, key := range extraKeys {
		if err := write(key, extra[key]); err != nil {
			return nil, err
		}
	}

	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// collectExtra copies every key of source that known does not list.
//
// Returns nil rather than an empty map when there is nothing left, so a config
// built from a plain upstream carries no empty maps around.
func collectExtra(source map[string]interface{}, known ...string) map[string]interface{} {
	if len(source) == 0 {
		return nil
	}
	skip := make(map[string]struct{}, len(known))
	for _, key := range known {
		skip[key] = struct{}{}
	}

	var extra map[string]interface{}
	for key, value := range source {
		if _, ok := skip[key]; ok {
			continue
		}
		if extra == nil {
			extra = make(map[string]interface{})
		}
		extra[key] = value
	}
	return extra
}

// rawOr prefers the upstream's own value for a named field, where this service
// could not read the shape it came in, over the value it parsed.
func rawOr(raw map[string]interface{}, name string, parsed interface{}, omit bool) orderedField {
	if value, ok := raw[name]; ok {
		return orderedField{name: name, value: value}
	}
	return orderedField{name: name, value: parsed, omit: omit}
}

// stringList reads a JSON list of strings. It reports false for anything else,
// including a list with one entry that is not a string: half a list is worse
// than the list the upstream sent, which the caller then passes through whole.
func stringList(value interface{}) ([]string, bool) {
	switch v := value.(type) {
	case []string:
		return v, true
	case []interface{}:
		out := make([]string, 0, len(v))
		for _, entry := range v {
			s, ok := entry.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

// intValue reads a JSON number as an int. JSON has one number type, so a
// decoded value arrives as float64, while a value this service put there
// itself is already an int.
func intValue(value interface{}) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	default:
		return 0, false
	}
}
