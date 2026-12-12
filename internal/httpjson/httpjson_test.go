package httpjson

import (
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWrite(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		value      interface{}
		wantStatus int
		wantBody   string
	}{
		{"an object", http.StatusCreated, map[string]int{"a": 1}, http.StatusCreated, `{"a":1}`},
		{"html is escaped", http.StatusOK, "<b>", http.StatusOK, `"\u003cb\u003e"`},
		{"a value json cannot hold", http.StatusOK, math.Inf(1), http.StatusInternalServerError, `{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			Write(rec, tt.status, tt.value)
			if rec.Code != tt.wantStatus || rec.Body.String() != tt.wantBody {
				t.Errorf("Write = %d %s, want %d %s", rec.Code, rec.Body.String(), tt.wantStatus, tt.wantBody)
			}
			if got := rec.Header().Get("Content-Type"); got != ContentType {
				t.Errorf("Content-Type = %q, want %q", got, ContentType)
			}
		})
	}
}

type inner struct {
	Host string `json:"host" binding:"required"`
}

type request struct {
	Name     string            `json:"name" binding:"required"`
	Priority int               `json:"priority" binding:"required"`
	Config   map[string]string `json:"config" binding:"required"`
	IDs      []string          `json:"ids" binding:"required"`
	Target   inner             `json:"target"`
	Ref      *inner            `json:"ref"`
	Untagged string            `json:"untagged"`
	NoJSON   string            `binding:"required"`
	Spaced   string            `json:"spaced" binding:"omitempty, required"`
	hidden   string
}

func TestDecode(t *testing.T) {
	full := `{"name":"a","priority":1,"config":{},"ids":[],"target":{"host":"h"},"NoJSON":"x","spaced":"y"}`
	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{"every required field set", full, ""},
		{"empty list and map count as present", full, ""},
		{"a missing string", strings.Replace(full, `"name":"a",`, "", 1), `"name"`},
		{"a zero number", strings.Replace(full, `"priority":1`, `"priority":0`, 1), `"priority"`},
		{"a null map", strings.Replace(full, `"config":{}`, `"config":null`, 1), `"config"`},
		{"a missing list", strings.Replace(full, `"ids":[],`, "", 1), `"ids"`},
		{"a nested struct", strings.Replace(full, `{"host":"h"}`, `{}`, 1), `"target.host"`},
		{"a nested pointer", strings.Replace(full, `"NoJSON"`, `"ref":{},"NoJSON"`, 1), `"ref.host"`},
		{"a field named without json", strings.Replace(full, `"NoJSON":"x",`, "", 1), `"NoJSON"`},
		{"a rule list with spaces", strings.Replace(full, `,"spaced":"y"`, "", 1), `"spaced"`},
		{"not json", `{`, "unexpected EOF"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got request
			err := Decode(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body)), &got)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("Decode = %v, want no error", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("Decode = %v, want an error naming %s", err, tt.wantErr)
			}
		})
	}
}

func TestDecodeWithoutABody(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	var v request
	if err := Decode(req, &v); !errors.Is(err, io.EOF) {
		t.Errorf("Decode with an empty body = %v, want io.EOF", err)
	}
	req.Body = nil
	if err := Decode(req, &v); !errors.Is(err, io.EOF) {
		t.Errorf("Decode with a nil body = %v, want io.EOF", err)
	}
}

func TestDecodeIntoANonStruct(t *testing.T) {
	var m map[string]interface{}
	if err := Decode(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":1}`)), &m); err != nil || m["a"] != 1.0 {
		t.Errorf("Decode into a map = %v, %v", m, err)
	}
}
