package handlers

import (
	"bytes"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// marshalStaticConfig renders the changed Traefik static configuration while
// keeping the operator's file as it was wherever nothing changed: comments,
// key order and quoting stay, and only the keys that were added, removed or
// given a new value are rewritten. When the original cannot be read as a
// YAML mapping the configuration is rendered fresh.
func marshalStaticConfig(original []byte, config map[string]interface{}) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(original, &doc); err != nil || doc.Kind != yaml.DocumentNode ||
		len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return encodeYAML(config)
	}
	if err := mergeNode(doc.Content[0], config); err != nil {
		return nil, err
	}
	out, err := encodeYAML(&doc)
	if err != nil {
		return nil, err
	}
	return restoreBlankLines(original, out), nil
}

// restoreBlankLines puts back the empty lines the YAML encoder drops: where a
// rendered line appears unchanged in the original after an empty line, the
// empty line goes back in front of it. Lines are matched in order, so a line
// that moved or changed simply gets none.
func restoreBlankLines(original, rendered []byte) []byte {
	orig := strings.Split(string(original), "\n")
	lines := strings.Split(string(rendered), "\n")
	var buf bytes.Buffer
	next := 0
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			for j := next; j < len(orig); j++ {
				if orig[j] != line {
					continue
				}
				if j > 0 && strings.TrimSpace(orig[j-1]) == "" && i > 0 && strings.TrimSpace(lines[i-1]) != "" {
					buf.WriteByte('\n')
				}
				next = j + 1
				break
			}
		}
		buf.WriteString(line)
		if i < len(lines)-1 {
			buf.WriteByte('\n')
		}
	}
	return buf.Bytes()
}

func encodeYAML(v interface{}) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// mergeNode makes node hold value, touching as little of node as it can.
func mergeNode(node *yaml.Node, value interface{}) error {
	if m, ok := value.(map[string]interface{}); ok && node.Kind == yaml.MappingNode {
		return mergeMapping(node, m)
	}
	var current interface{}
	if err := node.Decode(&current); err == nil && reflect.DeepEqual(current, value) {
		return nil
	}
	return replaceNode(node, value)
}

func mergeMapping(node *yaml.Node, m map[string]interface{}) error {
	seen := make(map[string]bool, len(m))
	kept := make([]*yaml.Node, 0, len(node.Content))
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, val := node.Content[i], node.Content[i+1]
		want, ok := m[key.Value]
		if key.Kind != yaml.ScalarNode || !ok || seen[key.Value] {
			continue // removed, or a duplicate the map could not hold
		}
		seen[key.Value] = true
		if err := mergeNode(val, want); err != nil {
			return err
		}
		kept = append(kept, key, val)
	}
	added := make([]string, 0, len(m))
	for k := range m {
		if !seen[k] {
			added = append(added, k)
		}
	}
	sort.Strings(added)
	for _, k := range added {
		val := &yaml.Node{}
		if err := val.Encode(m[k]); err != nil {
			return err
		}
		kept = append(kept, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, val)
	}
	node.Content = kept
	return nil
}

func replaceNode(node *yaml.Node, value interface{}) error {
	fresh := &yaml.Node{}
	if err := fresh.Encode(value); err != nil {
		return err
	}
	head, line, foot := node.HeadComment, node.LineComment, node.FootComment
	*node = *fresh
	node.HeadComment, node.LineComment, node.FootComment = head, line, foot
	return nil
}
