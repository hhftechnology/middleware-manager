package services

import (
	"encoding/json"
	"testing"
)

// TestDropEmptyPluginValues checks that a plugin configuration loses every
// key holding null, an empty object or an empty list, at any depth, while
// the items of a list are never taken out, so no rule disappears from a
// list of rules.
func TestDropEmptyPluginValues(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"nothing empty", `{"caFiles":["/a"],"refreshInterval":"5m"}`, `{"caFiles":["/a"],"refreshInterval":"5m"}`},
		{"an empty object", `{"caFiles":["/a"],"externalData":{}}`, `{"caFiles":["/a"]}`},
		{"null", `{"caFiles":["/a"],"externalData":null}`, `{"caFiles":["/a"]}`},
		{"an empty list", `{"caFiles":["/a"],"rules":[]}`, `{"caFiles":["/a"]}`},
		{"an object left empty once its empty parts go", `{"externalData":{"headers":{},"params":null}}`, `{}`},
		{"false, zero and empty text are values, not empty", `{"skip":false,"code":0,"message":""}`, `{"code":0,"message":"","skip":false}`},
		{"empty parts inside list items", `{"rules":[{"type":"header","headers":{}},{"type":"ip","ranges":["10.0.0.0/8"]}]}`,
			`{"rules":[{"type":"header"},{"ranges":["10.0.0.0/8"],"type":"ip"}]}`},
		{"a list item that ends up empty is kept", `{"rules":[{"headers":{}},{"type":"ip"}]}`, `{"rules":[{},{"type":"ip"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var config map[string]interface{}
			if err := json.Unmarshal([]byte(tt.in), &config); err != nil {
				t.Fatal(err)
			}
			dropEmptyPluginValues(config)
			got, _ := json.Marshal(config)
			if string(got) != tt.want {
				t.Errorf("dropEmptyPluginValues(%s) = %s, want %s", tt.in, got, tt.want)
			}
		})
	}

	t.Run("typed empty maps and lists", func(t *testing.T) {
		config := map[string]interface{}{"requestHeaders": map[string]string{}, "caFiles": []string{}, "revokedSerials": []string{"7"}}
		dropEmptyPluginValues(config)
		if got, _ := json.Marshal(config); string(got) != `{"revokedSerials":["7"]}` {
			t.Errorf("got %s", got)
		}
	})
}
