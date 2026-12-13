package services

import (
	"encoding/json"
	"fmt"
)

// The configuration sections read the fields this service works with into
// typed maps and keep every other key as the upstream sent it. Traefik reads
// more than this service models (tls stores and certificates, tcp middlewares
// and servers transports, http models, and whatever a later version adds), and
// a key dropped on the way through is a setting the operator made in Pangolin
// that silently stops applying.

// UnmarshalJSON reads the known sections and keeps the rest.
func (c *ProxiedTraefikConfig) UnmarshalJSON(data []byte) error {
	extra, err := readSections(data, map[string]interface{}{
		"http": &c.HTTP, "tcp": &c.TCP, "udp": &c.UDP, "tls": &c.TLS,
	})
	c.Extra = extra
	return err
}

// MarshalJSON writes the known sections, then the kept ones.
func (c ProxiedTraefikConfig) MarshalJSON() ([]byte, error) {
	return marshalOrderedObject([]orderedField{
		{name: "http", value: c.HTTP, omit: c.HTTP == nil},
		{name: "tcp", value: c.TCP, omit: c.TCP == nil},
		{name: "udp", value: c.UDP, omit: c.UDP == nil},
		{name: "tls", value: c.TLS, omit: c.TLS == nil},
	}, keptValues(c.Extra))
}

// UnmarshalJSON reads the known http maps and keeps the rest, and each
// router's tls value as sent.
func (h *HTTPConfig) UnmarshalJSON(data []byte) error {
	extra, err := readSections(data, map[string]interface{}{
		"middlewares": &h.Middlewares, "routers": &h.Routers,
		"services": &h.Services, "serversTransports": &h.ServersTransports,
	})
	h.Extra = extra
	if err != nil {
		return err
	}
	h.routerTLS = routerTLSBytes(data)
	return nil
}

// routerTLSBytes returns each router's tls value as the upstream wrote it.
// A router that is not an object, or has no tls, is left out.
func routerTLSBytes(data []byte) map[string]json.RawMessage {
	var section struct {
		Routers map[string]json.RawMessage `json:"routers"`
	}
	if json.Unmarshal(data, &section) != nil {
		return nil
	}
	out := map[string]json.RawMessage{}
	for name, raw := range section.Routers {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil {
			continue
		}
		if tls, ok := fields["tls"]; ok {
			out[name] = tls
		}
	}
	return out
}

// MarshalJSON writes the known http maps, then the kept keys.
func (h HTTPConfig) MarshalJSON() ([]byte, error) {
	return marshalOrderedObject([]orderedField{
		mapField("middlewares", h.Middlewares),
		mapField("routers", h.Routers),
		mapField("services", h.Services),
		mapField("serversTransports", h.ServersTransports),
	}, keptValues(h.Extra))
}

// UnmarshalJSON reads the known tcp maps and keeps the rest.
func (s *TCPConfig) UnmarshalJSON(data []byte) error {
	extra, err := readSections(data, map[string]interface{}{"routers": &s.Routers, "services": &s.Services})
	s.Extra = extra
	return err
}

// MarshalJSON writes the known tcp maps, then the kept keys.
func (s TCPConfig) MarshalJSON() ([]byte, error) {
	return marshalOrderedObject([]orderedField{
		mapField("routers", s.Routers), mapField("services", s.Services),
	}, keptValues(s.Extra))
}

// UnmarshalJSON reads the known udp maps and keeps the rest.
func (s *UDPConfig) UnmarshalJSON(data []byte) error {
	extra, err := readSections(data, map[string]interface{}{"routers": &s.Routers, "services": &s.Services})
	s.Extra = extra
	return err
}

// MarshalJSON writes the known udp maps, then the kept keys.
func (s UDPConfig) MarshalJSON() ([]byte, error) {
	return marshalOrderedObject([]orderedField{
		mapField("routers", s.Routers), mapField("services", s.Services),
	}, keptValues(s.Extra))
}

// UnmarshalJSON reads the tls options, each kept as the upstream wrote it,
// and keeps the rest. An upstream option is never rewritten by this service,
// so its bytes go back out as they came in.
func (s *TLSConfig) UnmarshalJSON(data []byte) error {
	var options map[string]json.RawMessage
	extra, err := readSections(data, map[string]interface{}{"options": &options})
	s.Extra = extra
	if err != nil {
		return err
	}
	if options != nil {
		s.sentOptions = true
		s.Options = make(map[string]interface{}, len(options))
		for name, raw := range options {
			s.Options[name] = raw
		}
	}
	return nil
}

// MarshalJSON writes the tls options, then the kept keys. An options key the
// upstream sent is written even when it is empty.
func (s TLSConfig) MarshalJSON() ([]byte, error) {
	options := mapField("options", s.Options)
	if s.sentOptions {
		options.omit = false
		if s.Options == nil {
			options.value = map[string]interface{}{}
		}
	}
	return marshalOrderedObject([]orderedField{options}, keptValues(s.Extra))
}

// tlsOptionSettings reads one TLS option as plain values, whether it came
// from the upstream as bytes or was built here.
func tlsOptionSettings(value interface{}) (map[string]interface{}, bool) {
	switch v := value.(type) {
	case map[string]interface{}:
		return v, true
	case json.RawMessage:
		var settings map[string]interface{}
		if json.Unmarshal(v, &settings) != nil {
			return nil, false
		}
		return settings, true
	default:
		return nil, false
	}
}

// readSections decodes each named key of a JSON object into its target and
// returns every other key undecoded.
func readSections(data []byte, targets map[string]interface{}) (map[string]json.RawMessage, error) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	for name, target := range targets {
		raw, ok := all[name]
		if !ok {
			continue
		}
		delete(all, name)
		if err := json.Unmarshal(raw, target); err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
	}
	if len(all) == 0 {
		return nil, nil
	}
	return all, nil
}

// mapField writes a map, leaving it out when it is empty, as omitempty did.
func mapField(name string, value map[string]interface{}) orderedField {
	return orderedField{name: name, value: value, omit: len(value) == 0}
}

// keptValues adapts kept keys to the writer, which takes plain values.
func keptValues(kept map[string]json.RawMessage) map[string]interface{} {
	if len(kept) == 0 {
		return nil
	}
	out := make(map[string]interface{}, len(kept))
	for key, raw := range kept {
		out[key] = raw
	}
	return out
}
