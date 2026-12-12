package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
)

// ResponseWithError sends the standard error envelope for a status.
//
// The message is written into the response body, so it must be a literal or
// built only from values this service controls. An error's text belongs in
// ResponseWithErrorFor, which logs it instead of answering with it.
func ResponseWithError(w http.ResponseWriter, r *http.Request, statusCode int, message string) {
	apierrors.RespondMessage(w, r, apierrors.CodeFor(statusCode), message, nil)
}

// ResponseWithErrorFor sends the same envelope and logs err behind it, so an
// operator can find the cause by the request id the body carries.
//
// A body that hit the server's cap is reported as such whatever status the
// caller chose. Every handler that reads a body learns about the cap the same
// way — the read fails part-way through decoding — and answering that with
// "the request body is not valid" would send someone looking for a syntax
// error in a document that was never delivered whole.
func ResponseWithErrorFor(w http.ResponseWriter, r *http.Request, statusCode int, message string, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		apierrors.Respond(w, r, apierrors.CodePayloadTooLarge, err)
		return
	}
	apierrors.RespondMessage(w, r, apierrors.CodeFor(statusCode), message, err)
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

// LogError logs an error with context information
func LogError(context string, err error) {
	if err != nil {
		log.Printf("Error %s: %v", context, err)
	}
}
