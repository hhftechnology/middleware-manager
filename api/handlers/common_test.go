package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// TestGenerateID tests ID generation
func TestGenerateID(t *testing.T) {
	// Generate multiple IDs and check uniqueness
	ids := make(map[string]bool)
	for i := 0; i < 100; i++ {
		id, err := generateID()
		if err != nil {
			t.Fatalf("generateID() error = %v", err)
		}

		// Should be 16 characters (8 bytes = 16 hex chars)
		if len(id) != 16 {
			t.Errorf("generateID() length = %d, want 16", len(id))
		}

		// Should be unique
		if ids[id] {
			t.Errorf("generateID() generated duplicate ID: %s", id)
		}
		ids[id] = true
	}
}

// TestIsValidMiddlewareType tests middleware type validation
func TestIsValidMiddlewareType(t *testing.T) {
	validTypes := []string{
		"basicAuth",
		"digestAuth",
		"forwardAuth",
		"ipAllowList",
		"rateLimit",
		"headers",
		"stripPrefix",
		"stripPrefixRegex",
		"addPrefix",
		"redirectRegex",
		"redirectScheme",
		"replacePath",
		"replacePathRegex",
		"chain",
		"plugin",
		"buffering",
		"circuitBreaker",
		"compress",
		"contentType",
		"errors",
		"grpcWeb",
		"inFlightReq",
		"passTLSClientCert",
		"retry",
	}

	for _, typ := range validTypes {
		t.Run("valid_"+typ, func(t *testing.T) {
			if !isValidMiddlewareType(typ) {
				t.Errorf("isValidMiddlewareType(%q) = false, want true", typ)
			}
		})
	}

	invalidTypes := []string{
		"invalid",
		"unknown",
		"",
		"HEADERS", // case sensitive
		"rate-limit",
		"basic_auth",
	}

	for _, typ := range invalidTypes {
		t.Run("invalid_"+typ, func(t *testing.T) {
			if isValidMiddlewareType(typ) {
				t.Errorf("isValidMiddlewareType(%q) = true, want false", typ)
			}
		})
	}
}

// TestResponseWithError tests error response formatting
func TestResponseWithError(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		message    string
	}{
		{
			name:       "bad request",
			statusCode: http.StatusBadRequest,
			message:    "Invalid input",
		},
		{
			name:       "not found",
			statusCode: http.StatusNotFound,
			message:    "Resource not found",
		},
		{
			name:       "internal error",
			statusCode: http.StatusInternalServerError,
			message:    "Database error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, rec := testutil.NewRequest(t, http.MethodGet, "/test", nil)
			ResponseWithError(rec, c, tt.statusCode, tt.message)

			if rec.Code != tt.statusCode {
				t.Errorf("status code = %d, want %d", rec.Code, tt.statusCode)
			}

			var response map[string]interface{}
			json.Unmarshal(rec.Body.Bytes(), &response)

			if response["message"] == nil {
				t.Error("response should contain 'message' field")
			}
			if response["code"] == nil {
				t.Error("response should contain 'code' field")
			}
		})
	}
}

// TestLogError tests error logging (mainly for coverage)
func TestLogError(t *testing.T) {
	// Should not panic with nil error
	LogError("test context", nil)

	// Should not panic with actual error
	LogError("test context", http.ErrBodyNotAllowed)
}
