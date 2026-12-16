package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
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
		if !first {
			buf.WriteByte(',')
		}
		first = false
		// A Go string always encodes, so the name needs no error check.
		key, _ := json.Marshal(name)
		buf.Write(key)
		buf.WriteByte(':')
		if err := encodeValue(&buf, value); err != nil {
			return fmt.Errorf("failed to encode field %q: %w", name, err)
		}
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

// encodeValue writes one value of the configuration. The upstream's own
// values, kept as bytes, are written exactly as they came, whitespace and
// escapes included: encoding/json would compact them and escape <, > and & in
// their strings. A map is written with its keys sorted, as encoding/json does,
// so the values inside it are written the same way. Everything else is
// encoded without HTML escaping, so a rule's && is written as &&.
func encodeValue(buf *bytes.Buffer, value interface{}) error {
	switch v := value.(type) {
	case json.RawMessage:
		if !json.Valid(v) {
			return fmt.Errorf("kept value is not valid JSON")
		}
		buf.Write(v)
		return nil
	case map[string]interface{}:
		if v == nil {
			buf.WriteString("null")
			return nil
		}
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			name, _ := json.Marshal(key)
			buf.Write(name)
			buf.WriteByte(':')
			if err := encodeValue(buf, v[key]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
		return nil
	case json.Marshaler:
		// The configuration's own types write their kept bytes through
		// marshalOrderedObject, so their output goes in unchanged.
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.IsNil() {
			buf.WriteString("null")
			return nil
		}
		encoded, err := v.MarshalJSON()
		if err != nil {
			return err
		}
		if !json.Valid(encoded) {
			return fmt.Errorf("encoded value is not valid JSON")
		}
		buf.Write(encoded)
		return nil
	default:
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(value); err != nil {
			return err
		}
		buf.Write(bytes.TrimSuffix(out.Bytes(), []byte("\n")))
		return nil
	}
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
