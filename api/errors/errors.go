// Package errors holds the one error envelope this API answers with.
//
// Nothing in this release authenticates a caller, so every error body is
// written on the assumption that whoever reads it was not meant to. The
// underlying error goes to the log, where an operator can find it by the
// request id; the body carries a stable code, the HTTP status, a message
// written for a person, and that same request id. It never carries the
// error's text, which is how an upstream URL, a filesystem path or a database
// detail would otherwise reach an anonymous caller.
package errors

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/internal/logging"
)

// Code is the stable identifier for a class of failure. It is part of the
// API: a client may branch on it, so a value here is not renamed once
// released, and a new class of failure gets a new code rather than reusing
// one whose meaning would have to widen.
type Code string

const (
	// CodeInvalidRequest covers a request this service will not act on: a
	// body it cannot decode, a parameter outside its allowed shape.
	CodeInvalidRequest Code = "invalid_request"
	// CodeUnauthorized covers a request without the credential its route
	// asks for, such as the provider token on the Traefik provider endpoint.
	CodeUnauthorized Code = "unauthorized"
	// CodeForbidden covers a request this deployment refuses whoever sends
	// it, such as a certificate authority change while no admin token is set.
	CodeForbidden Code = "forbidden"
	// CodeNotFound covers an addressed object that does not exist.
	CodeNotFound Code = "not_found"
	// CodeConflict covers a request that contradicts the stored state, such
	// as creating something under a name already taken.
	CodeConflict Code = "conflict"
	// CodeUnprocessable covers a request whose shape is right and whose
	// content this service refuses, such as a middleware configuration that
	// would not be valid Traefik.
	CodeUnprocessable Code = "unprocessable_entity"
	// CodePayloadTooLarge covers a body over the cap for its route.
	CodePayloadTooLarge Code = "payload_too_large"
	// CodeTooManyRequests covers a caller held back after too many failed
	// attempts, such as wrong admin tokens from one address.
	CodeTooManyRequests Code = "too_many_requests"
	// CodeTimeout covers work abandoned because the request's deadline passed
	// or the caller went away.
	CodeTimeout Code = "timeout"
	// CodeUpstreamUnavailable covers a failure to reach Pangolin, Traefik or
	// the plugin catalogue. It is distinct from CodeInternal because the fix
	// is an operator's, not a maintainer's.
	CodeUpstreamUnavailable Code = "upstream_unavailable"
	// CodeUnavailable covers this service being unable to serve the request
	// at all, such as a readiness check that has not passed.
	CodeUnavailable Code = "service_unavailable"
	// CodeInternal covers everything unclassified. It is the default, so a
	// new failure path leaks nothing while it is still unnamed.
	CodeInternal Code = "internal_error"
)

// definition is a code's fixed HTTP status and its default message.
type definition struct {
	status  int
	message string
}

// catalogue is the whole set. A code absent from here cannot be responded
// with: respondFor falls back to CodeInternal, so a typo answers 500 with a
// safe message instead of an empty envelope.
var catalogue = map[Code]definition{
	CodeInvalidRequest:      {http.StatusBadRequest, "The request is not valid."},
	CodeUnauthorized:        {http.StatusUnauthorized, "This request needs a credential."},
	CodeForbidden:           {http.StatusForbidden, "This request is not allowed here."},
	CodeNotFound:            {http.StatusNotFound, "The requested object does not exist."},
	CodeConflict:            {http.StatusConflict, "The request conflicts with the current state."},
	CodeUnprocessable:       {http.StatusUnprocessableEntity, "The request could not be processed."},
	CodePayloadTooLarge:     {http.StatusRequestEntityTooLarge, "The request body is too large."},
	CodeTooManyRequests:     {http.StatusTooManyRequests, "Too many attempts. Wait a moment and try again."},
	CodeTimeout:             {http.StatusGatewayTimeout, "The request took too long and was abandoned."},
	CodeUpstreamUnavailable: {http.StatusBadGateway, "An upstream service could not be reached."},
	CodeUnavailable:         {http.StatusServiceUnavailable, "The service cannot handle this request yet."},
	CodeInternal:            {http.StatusInternalServerError, "The request could not be completed."},
}

// APIError is the response body. Every error this API answers with has this
// shape, whichever handler produced it.
type APIError struct {
	// Code is the stable identifier a client branches on.
	Code Code `json:"code"`
	// Status repeats the HTTP status, so a body kept apart from its response
	// is still complete.
	Status int `json:"status"`
	// Message is written for a person and names no internal detail.
	Message string `json:"message"`
	// RequestID ties the body to the log line that holds the real error.
	RequestID string `json:"request_id,omitempty"`
}

// WithRequestID returns a context carrying the request's id. The id is kept
// by the logging package, so every log line written with this context names
// it without each call site adding it.
func WithRequestID(ctx context.Context, id string) context.Context {
	return logging.WithRequestID(ctx, id)
}

// RequestIDFrom reads the id this request was given, if it has one. Anything
// logging about a request uses it, so the log line and the error body the
// caller holds carry the same id.
func RequestIDFrom(ctx context.Context) string {
	return logging.RequestIDFrom(ctx)
}

// Respond answers with the code's own status and message, logging err.
func Respond(w http.ResponseWriter, r *http.Request, code Code, err error) {
	respondFor(w, r, code, "", err)
}

// RespondMessage answers with the code's status and a message of the
// caller's: use it where a handler can say something more useful than the
// catalogue's default. The message is written into the body as given, so it
// must be a literal or built only from values this service controls — never
// from an error, a path or anything a caller sent.
func RespondMessage(w http.ResponseWriter, r *http.Request, code Code, message string, err error) {
	respondFor(w, r, code, message, err)
}

// RespondLogged answers like RespondMessage for a failure that was already
// logged where it happened, such as the config proxy's, which is written once
// while it lasts. Its own line is debug, so a client asking every few seconds
// does not write the same failure to the log each time.
func RespondLogged(w http.ResponseWriter, r *http.Request, code Code, message string, err error) {
	respondAt(w, r, code, message, err, slog.LevelDebug)
}

// RespondWithFields answers like RespondMessage, logged at level, with extra
// fields written beside the envelope's for a client that reads an older
// shape of this answer. An extra field never replaces one of the envelope's,
// and its values follow the same rule as the message: nothing from an error.
func RespondWithFields(w http.ResponseWriter, r *http.Request, code Code, message string, err error, level slog.Level, extra map[string]any) {
	respondWith(w, r, code, message, err, level, extra)
}

// respondFor writes the envelope and logs the error behind it, at error level
// for a failure of this service and at warn for a refused request.
func respondFor(w http.ResponseWriter, r *http.Request, code Code, message string, err error) {
	// Anything can reach this port, so logging every refused request at error
	// level would bury a real fault under a scan's worth of 404s.
	level := slog.LevelWarn
	if def, ok := catalogue[code]; !ok || def.status >= http.StatusInternalServerError {
		level = slog.LevelError
	}
	respondAt(w, r, code, message, err, level)
}

// respondAt writes the envelope and logs it, with the error behind it, at
// level.
func respondAt(w http.ResponseWriter, r *http.Request, code Code, message string, err error, level slog.Level) {
	respondWith(w, r, code, message, err, level, nil)
}

// respondWith writes the envelope, with any extra fields, and logs it.
func respondWith(w http.ResponseWriter, r *http.Request, code Code, message string, err error, level slog.Level, extra map[string]any) {
	def, ok := catalogue[code]
	if !ok {
		code = CodeInternal
		def = catalogue[CodeInternal]
	}
	if message == "" {
		message = def.message
	}

	id := RequestIDFrom(r.Context())

	attrs := []any{
		slog.String("code", string(code)),
		slog.Int("status", def.status),
		slog.String("method", r.Method),
		slog.String("path", r.URL.Path),
	}
	if id != "" {
		attrs = append(attrs, slog.String("request_id", id))
	}
	if err != nil {
		attrs = append(attrs, slog.String("error", err.Error()))
	}
	slog.Log(r.Context(), level, message, attrs...)

	body := APIError{
		Code:      code,
		Status:    def.status,
		Message:   message,
		RequestID: id,
	}
	if len(extra) == 0 {
		httpjson.Write(w, def.status, body)
		return
	}
	fields := make(map[string]any, len(extra)+4)
	for key, value := range extra {
		fields[key] = value
	}
	fields["code"] = body.Code
	fields["status"] = body.Status
	fields["message"] = body.Message
	if id != "" {
		fields["request_id"] = id
	} else {
		delete(fields, "request_id")
	}
	httpjson.Write(w, def.status, fields)
}

// CodeFor maps an HTTP status to the code that carries it. It exists for the
// handlers that still choose a status directly; the status it was given is
// not used, so a status with no code of its own answers as internal rather
// than inventing a fifth way to describe a failure.
func CodeFor(status int) Code {
	switch status {
	case http.StatusBadRequest:
		return CodeInvalidRequest
	case http.StatusNotFound:
		return CodeNotFound
	case http.StatusConflict:
		return CodeConflict
	case http.StatusUnprocessableEntity:
		return CodeUnprocessable
	case http.StatusRequestEntityTooLarge:
		return CodePayloadTooLarge
	case http.StatusTooManyRequests:
		return CodeTooManyRequests
	case http.StatusGatewayTimeout:
		return CodeTimeout
	case http.StatusBadGateway:
		return CodeUpstreamUnavailable
	case http.StatusServiceUnavailable:
		return CodeUnavailable
	default:
		return CodeInternal
	}
}
