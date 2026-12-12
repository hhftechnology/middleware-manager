package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
)

// ResponseWithError sends the standard error envelope for a status.
//
// The message is written into the response body, so it must be a literal or
// built only from values this service controls. An error's text belongs in
// ResponseWithErrorFor, which logs it instead of answering with it.
func ResponseWithError(c *gin.Context, statusCode int, message string) {
	apierrors.RespondMessage(c, apierrors.CodeFor(statusCode), message, nil)
}

// ResponseWithErrorFor sends the same envelope and logs err behind it, so an
// operator can find the cause by the request id the body carries.
//
// A body that hit the server's cap is reported as such whatever status the
// caller chose. Every handler that reads a body learns about the cap the same
// way — the read fails part-way through decoding — and answering that with
// "the request body is not valid" would send someone looking for a syntax
// error in a document that was never delivered whole.
func ResponseWithErrorFor(c *gin.Context, statusCode int, message string, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		apierrors.Respond(c, apierrors.CodePayloadTooLarge, err)
		return
	}
	apierrors.RespondMessage(c, apierrors.CodeFor(statusCode), message, err)
}

// generateID generates a random 16-character hex string
func generateID() (string, error) {
	bytes := make([]byte, 8)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("failed to generate random bytes: %w", err)
	}
	return hex.EncodeToString(bytes), nil
}

// isValidMiddlewareType checks if a middleware type is valid
func isValidMiddlewareType(typ string) bool {
	validTypes := map[string]bool{
		"basicAuth":         true,
		"digestAuth":        true,
		"forwardAuth":       true,
		"ipAllowList":       true,
		"rateLimit":         true,
		"headers":           true,
		"stripPrefix":       true,
		"stripPrefixRegex":  true,
		"addPrefix":         true,
		"redirectRegex":     true,
		"redirectScheme":    true,
		"replacePath":       true,
		"replacePathRegex":  true,
		"chain":             true,
		"plugin":            true,
		"buffering":         true,
		"circuitBreaker":    true,
		"compress":          true,
		"contentType":       true,
		"errors":            true,
		"grpcWeb":           true,
		"inFlightReq":       true,
		"passTLSClientCert": true,
		"retry":             true,
	}

	return validTypes[typ]
}

// sanitizeMiddlewareConfig ensures proper formatting of duration values and strings
func sanitizeMiddlewareConfig(config map[string]interface{}) {
	// List of keys that should be treated as duration values
	durationKeys := map[string]bool{
		"checkPeriod":      true,
		"fallbackDuration": true,
		"recoveryDuration": true,
		"initialInterval":  true,
		"retryTimeout":     true,
		"gracePeriod":      true,
	}

	// Process the configuration recursively
	sanitizeConfigRecursive(config, durationKeys)
}

// sanitizeConfigRecursive processes config values recursively
func sanitizeConfigRecursive(data interface{}, durationKeys map[string]bool) {
	// Process based on data type
	switch v := data.(type) {
	case map[string]interface{}:
		// Process each key-value pair in the map
		for key, value := range v {
			// Handle different value types
			switch innerVal := value.(type) {
			case string:
				// Check if this is a duration field and ensure proper format
				if durationKeys[key] {
					// Check if the string has extra quotes
					if len(innerVal) > 2 && strings.HasPrefix(innerVal, "\"") && strings.HasSuffix(innerVal, "\"") {
						// Remove the extra quotes
						v[key] = strings.Trim(innerVal, "\"")
					}
				}
			case map[string]interface{}, []interface{}:
				// Recursively process nested structures
				sanitizeConfigRecursive(innerVal, durationKeys)
			}
		}
	case []interface{}:
		// Process each item in the array
		for i, item := range v {
			switch innerVal := item.(type) {
			case map[string]interface{}, []interface{}:
				// Recursively process nested structures
				sanitizeConfigRecursive(innerVal, durationKeys)
			case string:
				// Check if string has unnecessary quotes
				if len(innerVal) > 2 && strings.HasPrefix(innerVal, "\"") && strings.HasSuffix(innerVal, "\"") {
					v[i] = strings.Trim(innerVal, "\"")
				}
			}
		}
	}
}

// LogError logs an error with context information
func LogError(context string, err error) {
	if err != nil {
		log.Printf("Error %s: %v", context, err)
	}
}
