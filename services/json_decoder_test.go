package services

import (
	"testing"
)

// TestDecodeArrayOrMap tests the generic JSON decoder that handles both array and map formats
func TestDecodeArrayOrMap(t *testing.T) {
	type TestItem struct {
		Name  string `json:"name"`
		Value int    `json:"value"`
	}

	setName := func(item *TestItem, name string) {
		item.Name = name
	}

	tests := []struct {
		name      string
		data      string
		wantLen   int
		wantErr   bool
		checkFunc func(t *testing.T, items []TestItem)
	}{
		{
			name:    "array format",
			data:    `[{"name": "item1", "value": 1}, {"name": "item2", "value": 2}]`,
			wantLen: 2,
			wantErr: false,
			checkFunc: func(t *testing.T, items []TestItem) {
				if items[0].Name != "item1" || items[0].Value != 1 {
					t.Errorf("first item = %+v, want {Name: item1, Value: 1}", items[0])
				}
				if items[1].Name != "item2" || items[1].Value != 2 {
					t.Errorf("second item = %+v, want {Name: item2, Value: 2}", items[1])
				}
			},
		},
		{
			name:    "map format",
			data:    `{"key2": {"value": 20}, "key1": {"value": 10}}`,
			wantLen: 2,
			wantErr: false,
			checkFunc: func(t *testing.T, items []TestItem) {
				// The same response must always give the same order.
				want := []TestItem{{Name: "key1", Value: 10}, {Name: "key2", Value: 20}}
				for i := range want {
					if items[i] != want[i] {
						t.Errorf("items = %+v, want %+v", items, want)
						break
					}
				}
			},
		},
		{
			name:    "empty array",
			data:    `[]`,
			wantLen: 0,
			wantErr: false,
		},
		{
			name:    "empty map",
			data:    `{}`,
			wantLen: 0,
			wantErr: false,
		},
		{
			name:    "invalid JSON",
			data:    `{invalid}`,
			wantErr: true,
		},
		{
			// Traefik writes an empty list as null.
			name:    "null value",
			data:    `null`,
			wantLen: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := DecodeArrayOrMap([]byte(tt.data), setName)
			if (err != nil) != tt.wantErr {
				t.Errorf("DecodeArrayOrMap() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if err != nil {
				return
			}
			if len(items) != tt.wantLen {
				t.Errorf("DecodeArrayOrMap() len = %d, want %d", len(items), tt.wantLen)
			}
			if tt.checkFunc != nil {
				tt.checkFunc(t, items)
			}
		})
	}
}
