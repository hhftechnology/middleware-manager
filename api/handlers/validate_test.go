package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// paramContext returns a context carrying one path parameter, the way the
// router would have set it.
func paramContext(t *testing.T, param, value string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	c, rec := testutil.NewContext(t, http.MethodGet, "/api/middlewares/x", nil)
	c.Params = gin.Params{{Key: param, Value: value}}
	return c, rec
}

func TestValidParam(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  bool
	}{
		{"a generated id", "a1b2c3d4e5f60718", true},
		{"a template slug", "rate-limit", true},
		{"a numeric upstream id", "42", true},
		{"a provider suffix", "chain-internal@file", true},
		{"a dotted name", "my.middleware_1", true},
		{"the longest accepted", strings.Repeat("a", maxParamLength), true},

		{"empty", "", false},
		{"too long", strings.Repeat("a", maxParamLength+1), false},
		{"a space", "my middleware", false},
		{"a path separator", "a/b", false},
		{"an encoded path separator that arrived decoded", "../../etc/passwd", false},
		{"a parent directory", "..", false},
		{"the current directory", ".", false},
		{"a quote", "a'b", false},
		{"a percent sign", "a%2fb", false},
		{"a newline", "a\nb", false},
		{"a null byte", "a\x00b", false},
		{"a semicolon", "a;DROP", false},
		{"a wildcard", "*", false},
		{"non-ascii", "café", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, rec := paramContext(t, "id", tt.value)
			got, ok := validParam(c, "id", "The middleware id")

			if ok != tt.want {
				t.Fatalf("accepted = %v, want %v (body: %s)", ok, tt.want, rec.Body.String())
			}
			if tt.want {
				if got != tt.value {
					t.Errorf("value = %q, want %q", got, tt.value)
				}
				if rec.Code != http.StatusOK {
					t.Errorf("an accepted parameter wrote status %d", rec.Code)
				}
				return
			}

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
			}
			var resp apierrors.APIError
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("body %q is not the error envelope: %v", rec.Body.String(), err)
			}
			if resp.Code != apierrors.CodeInvalidRequest {
				t.Errorf("code = %q, want %q", resp.Code, apierrors.CodeInvalidRequest)
			}
			if !strings.HasPrefix(resp.Message, "The middleware id") {
				t.Errorf("message = %q, want it to name the parameter", resp.Message)
			}
			// The value is never reflected: it is a caller's string, and the
			// message is read by a person and written to a log. A value that
			// is only punctuation is skipped, since the message's own full
			// stop would match it.
			if len(strings.Trim(tt.value, ".")) > 0 && strings.Contains(resp.Message, tt.value) {
				t.Errorf("message %q echoes the rejected value", resp.Message)
			}
		})
	}
}

func TestValidDataSourceName(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  bool
	}{
		{"pangolin", "pangolin", true},
		{"traefik", "traefik", true},
		{"empty", "", false},
		{"unknown", "nonexistent", false},
		{"wrong case", "Pangolin", false},
		{"a path", "../pangolin", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, rec := paramContext(t, "name", tt.value)
			got, ok := validDataSourceName(c)

			if ok != tt.want {
				t.Fatalf("accepted = %v, want %v (body: %s)", ok, tt.want, rec.Body.String())
			}
			if tt.want {
				if got != tt.value {
					t.Errorf("value = %q, want %q", got, tt.value)
				}
				return
			}
			if rec.Code != http.StatusNotFound {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
			}
		})
	}
}

func TestValidEnumQuery(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		fallback string
		allowed  []string
		want     string
		wantOK   bool
	}{
		{"absent takes the fallback", "", "active", []string{"active", "disabled", "all"}, "active", true},
		{"absent with an empty fallback", "", "", []string{"pangolin", "traefik"}, "", true},
		{"a known value", "?status=disabled", "active", []string{"active", "disabled", "all"}, "disabled", true},
		{"an unknown value", "?status=deleted", "active", []string{"active", "disabled", "all"}, "", false},
		{"wrong case", "?status=Active", "active", []string{"active", "disabled", "all"}, "", false},
		{"present but empty takes the fallback", "?status=", "active", []string{"active"}, "active", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, rec := testutil.NewContext(t, http.MethodGet, "/api/resources"+tt.query, nil)
			got, ok := validEnumQuery(c, "status", tt.fallback, tt.allowed...)

			if ok != tt.wantOK {
				t.Fatalf("accepted = %v, want %v (body: %s)", ok, tt.wantOK, rec.Body.String())
			}
			if got != tt.want {
				t.Errorf("value = %q, want %q", got, tt.want)
			}
			if !tt.wantOK {
				if rec.Code != http.StatusBadRequest {
					t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
				}
				if !strings.Contains(rec.Body.String(), strings.Join(tt.allowed, ", ")) {
					t.Errorf("the error does not list the accepted values: %s", rec.Body.String())
				}
			}
		})
	}
}

// FuzzParamValidation holds the property the rest of the service relies on:
// anything validParam accepts is made only of characters that mean nothing to
// a shell, a path, a URL or SQL, and is not a directory reference.
func FuzzParamValidation(f *testing.F) {
	for _, seed := range []string{
		"", "a", "a1b2c3d4e5f60718", "rate-limit", "chain@file", "..", ".", "a/b", "a b", "a%2fb", "a\x00b",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, value string) {
		c, _ := testutil.NewContext(t, http.MethodGet, "/api/middlewares/x", nil)
		c.Params = gin.Params{{Key: "id", Value: value}}

		got, ok := validParam(c, "id", "The middleware id")
		if !ok {
			return
		}

		if got != value {
			t.Fatalf("an accepted value was altered: %q became %q", value, got)
		}
		if got == "" || len(got) > maxParamLength {
			t.Fatalf("accepted a value of length %d", len(got))
		}
		if got == "." || got == ".." {
			t.Fatalf("accepted the directory reference %q", got)
		}
		for _, r := range got {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			case r == '.', r == '_', r == '-', r == '@':
			default:
				t.Fatalf("accepted %q, which holds %q", got, r)
			}
		}
	})
}
