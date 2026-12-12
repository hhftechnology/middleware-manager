package services

import (
	"strings"
	"testing"
)

func TestMarshalOrderedObject(t *testing.T) {
	tests := []struct {
		name    string
		fields  []orderedField
		extra   map[string]interface{}
		want    string
		wantErr string
	}{
		{
			name:   "named fields keep their order and extras follow sorted",
			fields: []orderedField{{name: "z", value: 1}, {name: "a", value: "text"}},
			extra:  map[string]interface{}{"y": true, "b": nil},
			want:   `{"z":1,"a":"text","b":null,"y":true}`,
		},
		{
			name:   "a named field owns its key over an extra of the same name",
			fields: []orderedField{{name: "url", value: "parsed"}},
			extra:  map[string]interface{}{"url": "raw", "weight": 2},
			want:   `{"url":"parsed","weight":2}`,
		},
		{
			name:   "an omitted field leaves no key, and no comma behind",
			fields: []orderedField{{name: "gone", omit: true}, {name: "kept", value: 0}},
			want:   `{"kept":0}`,
		},
		{
			name: "nothing at all",
			want: `{}`,
		},
		{
			name:    "a named field JSON cannot hold",
			fields:  []orderedField{{name: "stream", value: make(chan int)}},
			wantErr: `failed to encode field "stream"`,
		},
		{
			name:    "an extra field JSON cannot hold",
			fields:  []orderedField{{name: "ok", value: 1}},
			extra:   map[string]interface{}{"call": func() {}},
			wantErr: `failed to encode field "call"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := marshalOrderedObject(tt.fields, tt.extra)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || string(got) != tt.want {
				t.Fatalf("marshalOrderedObject() = %s, %v; want %s", got, err, tt.want)
			}
		})
	}
}

func TestStringList(t *testing.T) {
	tests := []struct {
		name   string
		value  interface{}
		want   []string
		wantOK bool
	}{
		{"typed list", []string{"a", "b"}, []string{"a", "b"}, true},
		{"decoded list", []interface{}{"a", "b"}, []string{"a", "b"}, true},
		{"empty decoded list", []interface{}{}, []string{}, true},
		{"one entry is not a string", []interface{}{"a", 2.0}, nil, false},
		{"not a list", "a", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := stringList(tt.value)
			if ok != tt.wantOK || strings.Join(got, ",") != strings.Join(tt.want, ",") || (got == nil) != (tt.want == nil) {
				t.Fatalf("stringList(%v) = %v, %v; want %v, %v", tt.value, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestIntValue(t *testing.T) {
	tests := []struct {
		name   string
		value  interface{}
		want   int
		wantOK bool
	}{
		{"int", 7, 7, true},
		{"int64", int64(8), 8, true},
		{"decoded number", 9.0, 9, true},
		{"string", "10", 0, false},
		{"nothing", nil, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := intValue(tt.value)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("intValue(%v) = %d, %v; want %d, %v", tt.value, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
