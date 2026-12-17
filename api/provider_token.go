package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
)

// requireProviderToken guards the endpoints Traefik's HTTP provider reads.
// The document they serve is Pangolin's whole configuration, which can carry
// shared header values, so when the operator sets a provider token a request
// must bring it as a bearer token, as Pangolin asks of its own endpoint.
// With no token set the endpoint stays open, as it was, and the port must be
// kept private.
func requireProviderToken(token string, next http.HandlerFunc) http.HandlerFunc {
	if token == "" {
		return next
	}
	// Both sides are hashed before the constant-time compare, which is
	// constant only for inputs of equal length: hashing first keeps the
	// token's length from showing in the time a wrong guess takes.
	want := sha256.Sum256([]byte("Bearer " + token))
	return func(w http.ResponseWriter, r *http.Request) {
		got := sha256.Sum256([]byte(strings.TrimSpace(r.Header.Get("Authorization"))))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			apierrors.RespondMessage(w, r, apierrors.CodeUnauthorized,
				"This endpoint needs the provider token as a bearer token.", nil)
			return
		}
		next(w, r)
	}
}
