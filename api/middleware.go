package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// requestIDHeader is both read and written: a reverse proxy in front of this
// service usually sets one, and correlating its logs with these needs the same
// value rather than a second one.
const requestIDHeader = "X-Request-ID"

// requestIDKey is where the id lives on the gin context, for handlers and the
// logger to read.
const requestIDKey = "request_id"

// maxRequestIDLength caps what is accepted from a caller. An id is echoed into
// response headers and log lines, so an unbounded one is a way to write
// arbitrary length into both.
const maxRequestIDLength = 64

// bodyLimitDefault is the cap on a request body for ordinary endpoints. Every
// payload this API accepts is a small JSON document: a middleware definition, a
// service definition, a resource's overrides. A megabyte is already generous.
const bodyLimitDefault = 1 << 20

// bodyLimitUpload is the cap for the endpoints that carry a certificate or a
// configuration import.
const bodyLimitUpload = 8 << 20

// requestID gives every request an id, taken from the caller's header when it
// is usable and generated otherwise, and echoes it back.
//
// The caller's value is not trusted as-is. It is truncated and filtered down to
// the characters an id can be made of, because it is written into response
// headers and log lines: a newline in it would split a log line in two, and a
// control character would be passed through to anything reading the header.
func requestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := sanitiseRequestID(c.GetHeader(requestIDHeader))
		if id == "" {
			id = newRequestID()
		}
		c.Set(requestIDKey, id)
		c.Writer.Header().Set(requestIDHeader, id)
		c.Next()
	}
}

// sanitiseRequestID keeps only characters that are safe in a header and a log
// line, and caps the length. It returns the empty string when nothing usable
// is left, which tells the caller to generate one instead.
func sanitiseRequestID(raw string) string {
	if raw == "" {
		return ""
	}
	if len(raw) > maxRequestIDLength {
		raw = raw[:maxRequestIDLength]
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-', r == '_', r == '.':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// newRequestID returns a random id. A failure of the system random source is
// not worth refusing the request over, so the id is left empty and the request
// simply carries none.
func newRequestID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(buf[:])
}

// RequestIDFrom returns the id given to this request, or the empty string.
func RequestIDFrom(c *gin.Context) string {
	if v, ok := c.Get(requestIDKey); ok {
		if id, ok := v.(string); ok {
			return id
		}
	}
	return ""
}

// securityHeaders sets the response headers that limit what a browser will do
// with this service's responses.
//
// There is no authentication in this release, so these headers are not a
// substitute for one: they narrow the damage a hostile page can do to an
// administrator who has this service open in another tab. Framing is denied
// outright, content sniffing is off, the referrer is not sent anywhere, and
// the browsing context is isolated from openers and popups.
//
// The content security policy is written for the built UI: its own scripts and
// styles, inline styles (the UI sets them), images as data URIs, fonts bundled
// with the application, and connections back to this origin only. There is no
// unsafe-eval, nothing is loaded from a CDN, and no plugin or object is
// allowed to load at all.
func securityHeaders() gin.HandlerFunc {
	const policy = "default-src 'self'; " +
		"script-src 'self'; " +
		"style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data:; " +
		"font-src 'self' data:; " +
		"connect-src 'self'; " +
		"object-src 'none'; " +
		"base-uri 'self'; " +
		"form-action 'self'; " +
		"frame-ancestors 'none'"

	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", policy)
		c.Next()
	}
}

// bodyLimit caps how much of a request body the server will read.
//
// Without a cap, one request can make the process allocate until it is killed,
// and no authentication stands between a caller and that. http.MaxBytesReader
// stops the read at the limit, so a handler decoding the body fails instead of
// buffering an unbounded amount of memory.
func bodyLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, bodyLimitFor(c.Request.URL.Path))
		}
		c.Next()
	}
}

// bodyLimitFor returns the cap for a path. The larger cap is given only to the
// endpoints that genuinely carry a certificate or an exported configuration;
// everything else gets the small one.
func bodyLimitFor(path string) int64 {
	for _, prefix := range uploadPathPrefixes {
		if strings.HasPrefix(path, prefix) {
			return bodyLimitUpload
		}
	}
	return bodyLimitDefault
}

// uploadPathPrefixes are the paths whose bodies may be large: certificate
// material for mTLS, and plugin or configuration import.
var uploadPathPrefixes = []string{
	"/api/mtls/",
	"/api/plugins/",
	"/api/config/import",
}
