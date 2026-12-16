// Package logging builds the process's logger.
//
// Two things make this a package rather than three lines in main. The first is
// that every log line this service writes goes through one handler, including
// the ones written with the standard log package: slog.SetDefault redirects
// that package too, so a line a dependency writes with log.Printf gets the
// same level filter and redaction as this service's own. The second is
// redaction. A log line is the most likely place for a credential to
// escape, because the value that carries it is usually part of something else:
// a data source's URL with its user information, a struct printed with %+v, a
// certificate read from the database. Scrubbing at the handler means a new call
// site cannot forget.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
)

// redactedMarker replaces a value that must not be written.
const redactedMarker = "[redacted]"

// secretKeys are the attribute names whose value is replaced outright. A key
// here is matched case-insensitively and in full, so "token" is redacted and
// "token_expiry" is not.
var secretKeys = map[string]bool{
	"authorization":    true,
	"password":         true,
	"passwd":           true,
	"secret":           true,
	"token":            true,
	"bearer_token":     true,
	"bearertoken":      true,
	"api_key":          true,
	"apikey":           true,
	"key":              true,
	"private_key":      true,
	"p12":              true,
	"p12_password":     true,
	"certificate_key":  true,
	"client_secret":    true,
	"basic_auth":       true,
	"basicauth":        true,
	"credentials":      true,
	"traefik_api_key":  true,
	"config_token":     true,
	"x_api_key":        true,
	"proxy_credential": true,
}

// urlUserInfo matches the user information of a URL, which is where a data
// source's credentials live when an operator writes them into the address.
var urlUserInfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.\-]*://)[^/?#\s@]+@`)

// headerCredential matches a credential written the way an HTTP header carries
// one, which is how it appears when a request or a header map is printed.
var headerCredential = regexp.MustCompile(`(?i)\b(bearer|basic|token)\s+[A-Za-z0-9._\-+/=]{4,}`)

// assignedSecret matches a secret-named field with its value, which is how a
// credential appears when a struct is printed with %v or %+v.
var assignedSecret = regexp.MustCompile(`(?i)\b(bearer[_]?token|password|passwd|api[_]?key|secret|token|credential)s?(["']?\s*[:=]\s*["']?)[^\s",}\]]+`)

// pemHeader marks certificate or key material. A value holding one is replaced
// whole: a private key is many lines long and nothing in it is worth keeping.
const pemHeader = "-----BEGIN"

// Scrub returns value with anything that looks like a credential replaced.
//
// It is deliberately blunt. A false positive costs a reader one unredacted
// detail they can find another way; a false negative writes a credential to a
// file that is collected, shipped and kept.
func Scrub(value string) string {
	if value == "" {
		return value
	}
	if strings.Contains(value, pemHeader) {
		return "[redacted certificate material]"
	}
	value = urlUserInfo.ReplaceAllString(value, "${1}"+redactedMarker+"@")
	value = headerCredential.ReplaceAllString(value, "$1 "+redactedMarker)
	value = assignedSecret.ReplaceAllString(value, "$1$2"+redactedMarker)
	return value
}

// isSecretKey reports whether an attribute's value must be replaced outright.
func isSecretKey(key string) bool {
	return secretKeys[strings.ToLower(key)]
}

// replaceAttr is the handler's rewriting step: it runs over the message and
// over every attribute, including the ones the standard log package produces.
func replaceAttr(_ []string, a slog.Attr) slog.Attr {
	if isSecretKey(a.Key) {
		return slog.String(a.Key, redactedMarker)
	}
	switch a.Value.Kind() {
	case slog.KindString:
		if scrubbed := Scrub(a.Value.String()); scrubbed != a.Value.String() {
			return slog.String(a.Key, scrubbed)
		}
	case slog.KindAny:
		// An error or anything else that prints itself is turned into its
		// text here, so the same scrubbing applies: the handler would print
		// it unscrubbed otherwise.
		switch v := a.Value.Any().(type) {
		case error:
			return slog.String(a.Key, Scrub(v.Error()))
		case fmt.Stringer:
			return slog.String(a.Key, Scrub(v.String()))
		}
	}
	return a
}

// requestIDKey is where a request's id is kept on its context.
type requestIDKey struct{}

// WithRequestID returns a context carrying a request's id.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestIDFrom reads the id a context's request was given, if it has one.
func RequestIDFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// requestIDHandler adds request_id to a line logged with a request's context,
// so every line a request causes can be found by the id its caller was given.
type requestIDHandler struct {
	slog.Handler
}

func (h requestIDHandler) Handle(ctx context.Context, record slog.Record) error {
	if id := RequestIDFrom(ctx); id != "" {
		named := false
		record.Attrs(func(a slog.Attr) bool {
			named = a.Key == "request_id"
			return !named
		})
		if !named {
			record = record.Clone()
			record.AddAttrs(slog.String("request_id", id))
		}
	}
	return h.Handler.Handle(ctx, record)
}

func (h requestIDHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestIDHandler{h.Handler.WithAttrs(attrs)}
}

func (h requestIDHandler) WithGroup(name string) slog.Handler {
	return requestIDHandler{h.Handler.WithGroup(name)}
}

// NewHandler returns the handler every log line goes through.
func NewHandler(w io.Writer, level slog.Level) slog.Handler {
	return requestIDHandler{slog.NewTextHandler(w, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: replaceAttr,
	})}
}

// ParseLevel reads the value of LOG_LEVEL. An unrecognised value is reported
// rather than silently treated as info: an operator who misspells it is
// usually trying to see more, and would otherwise see no difference and no
// reason why.
func ParseLevel(raw string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return slog.LevelInfo, true
	case "debug":
		return slog.LevelDebug, true
	case "warn", "warning":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	default:
		return slog.LevelInfo, false
	}
}

// Configure installs the logger for the process and returns it. It also
// redirects the standard log package, so a dependency's call to log.Printf is
// filtered and redacted the same way.
//
// debug wins over level: a deployment that turns on DEBUG is asking for
// everything, whatever LOG_LEVEL says.
func Configure(w io.Writer, rawLevel string, debug bool) *slog.Logger {
	level, known := ParseLevel(rawLevel)
	if debug {
		level = slog.LevelDebug
	}

	logger := slog.New(NewHandler(w, level))
	slog.SetDefault(logger)

	if !known {
		logger.Warn("LOG_LEVEL is not a level this service knows; using info",
			slog.String("value", rawLevel),
			slog.String("known_levels", "debug, info, warn, error"),
		)
	}
	return logger
}
