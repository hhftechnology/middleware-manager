package errors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newTestContext returns a request and its recorder, because the envelope
// logs the method and path of the request it is answering.
func newTestContext() (*http.Request, *httptest.ResponseRecorder) {
	return httptest.NewRequest(http.MethodGet, "/api/middlewares/abc", nil), httptest.NewRecorder()
}

func parseResponse(t *testing.T, w *httptest.ResponseRecorder) APIError {
	t.Helper()
	var resp APIError
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("parsing %q: %v", w.Body.String(), err)
	}
	return resp
}

// allCodes is every code the package declares. The table below checks each
// one against the catalogue, so a code added without an entry fails here
// rather than answering 500 at runtime.
var allCodes = []Code{
	CodeInvalidRequest,
	CodeUnauthorized,
	CodeForbidden,
	CodeNotFound,
	CodeConflict,
	CodeUnprocessable,
	CodePayloadTooLarge,
	CodeTooManyRequests,
	CodeTimeout,
	CodeUpstreamUnavailable,
	CodeUnavailable,
	CodeInternal,
}

func TestCatalogueCoversEveryCode(t *testing.T) {
	if len(catalogue) != len(allCodes) {
		t.Fatalf("catalogue holds %d entries, %d codes are declared", len(catalogue), len(allCodes))
	}

	for _, code := range allCodes {
		def, ok := catalogue[code]
		if !ok {
			t.Errorf("%s has no catalogue entry", code)
			continue
		}
		if def.status < 400 || def.status > 599 {
			t.Errorf("%s answers %d, which is not a failure status", code, def.status)
		}
		if def.message == "" {
			t.Errorf("%s has no message", code)
		}
		if !strings.HasSuffix(def.message, ".") {
			t.Errorf("%s message %q is not a sentence", code, def.message)
		}
	}
}

func TestRespondWritesTheEnvelope(t *testing.T) {
	tests := []struct {
		name   string
		code   Code
		status int
	}{
		{"invalid request", CodeInvalidRequest, http.StatusBadRequest},
		{"not found", CodeNotFound, http.StatusNotFound},
		{"conflict", CodeConflict, http.StatusConflict},
		{"unprocessable", CodeUnprocessable, http.StatusUnprocessableEntity},
		{"payload too large", CodePayloadTooLarge, http.StatusRequestEntityTooLarge},
		{"too many requests", CodeTooManyRequests, http.StatusTooManyRequests},
		{"timeout", CodeTimeout, http.StatusGatewayTimeout},
		{"upstream", CodeUpstreamUnavailable, http.StatusBadGateway},
		{"unavailable", CodeUnavailable, http.StatusServiceUnavailable},
		{"internal", CodeInternal, http.StatusInternalServerError},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, w := newTestContext()
			Respond(w, c, tc.code, nil)

			if w.Code != tc.status {
				t.Errorf("HTTP status = %d, want %d", w.Code, tc.status)
			}
			resp := parseResponse(t, w)
			if resp.Code != tc.code {
				t.Errorf("code = %q, want %q", resp.Code, tc.code)
			}
			if resp.Status != tc.status {
				t.Errorf("status in body = %d, want %d", resp.Status, tc.status)
			}
			if resp.Message != catalogue[tc.code].message {
				t.Errorf("message = %q, want the catalogue's", resp.Message)
			}
		})
	}
}

// TestRespondNeverEchoesTheError is the point of this package. Nothing
// authenticates a caller in this release, so an error's text — which names
// upstream addresses, filesystem paths and database detail — must not reach
// the response body.
func TestRespondNeverEchoesTheError(t *testing.T) {
	secret := "dial tcp 10.1.2.3:3001: connect: connection refused while reading /etc/traefik/dynamic.yml"
	wrapped := errors.New("failed to fetch Pangolin config: " + secret)

	for _, tc := range []struct {
		name string
		call func(w http.ResponseWriter, c *http.Request)
	}{
		{"default message", func(w http.ResponseWriter, c *http.Request) { Respond(w, c, CodeUpstreamUnavailable, wrapped) }},
		{"caller message", func(w http.ResponseWriter, c *http.Request) {
			RespondMessage(w, c, CodeInternal, "The request could not be completed.", wrapped)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w := newTestContext()
			tc.call(w, c)

			body := w.Body.String()
			for _, fragment := range []string{secret, "10.1.2.3", "connection refused", "/etc/traefik", "Pangolin"} {
				if strings.Contains(body, fragment) {
					t.Errorf("response body leaks %q: %s", fragment, body)
				}
			}
			if parseResponse(t, w).Message == "" {
				t.Error("the response carries no message at all")
			}
		})
	}
}

func TestRespondMessageKeepsTheCallersMessage(t *testing.T) {
	c, w := newTestContext()
	RespondMessage(w, c, CodeNotFound, "That middleware does not exist.", nil)

	resp := parseResponse(t, w)
	if resp.Message != "That middleware does not exist." {
		t.Errorf("message = %q", resp.Message)
	}
	if resp.Code != CodeNotFound {
		t.Errorf("code = %q, want %q", resp.Code, CodeNotFound)
	}
}

func TestRespondMessageFallsBackToTheCatalogue(t *testing.T) {
	c, w := newTestContext()
	RespondMessage(w, c, CodeConflict, "", nil)

	if got := parseResponse(t, w).Message; got != catalogue[CodeConflict].message {
		t.Errorf("message = %q, want the catalogue's %q", got, catalogue[CodeConflict].message)
	}
}

func TestRespondCarriesTheRequestID(t *testing.T) {
	c, w := newTestContext()
	c = c.WithContext(WithRequestID(c.Context(), "0123456789abcdef"))
	Respond(w, c, CodeInternal, errors.New("boom"))

	if got := parseResponse(t, w).RequestID; got != "0123456789abcdef" {
		t.Errorf("request_id = %q, want the id the request carries", got)
	}
}

func TestRespondWithoutARequestIDOmitsTheField(t *testing.T) {
	c, w := newTestContext()
	Respond(w, c, CodeInternal, nil)

	if strings.Contains(w.Body.String(), "request_id") {
		t.Errorf("body names request_id with no id to report: %s", w.Body.String())
	}
}

// TestRespondWithAnUnknownCodeAnswersInternal keeps a mistyped code from
// answering with an empty envelope and a zero status.
func TestRespondWithAnUnknownCodeAnswersInternal(t *testing.T) {
	c, w := newTestContext()
	Respond(w, c, Code("no_such_code"), nil)

	if w.Code != http.StatusInternalServerError {
		t.Errorf("HTTP status = %d, want %d", w.Code, http.StatusInternalServerError)
	}
	resp := parseResponse(t, w)
	if resp.Code != CodeInternal {
		t.Errorf("code = %q, want %q", resp.Code, CodeInternal)
	}
	if resp.Status != http.StatusInternalServerError {
		t.Errorf("status in body = %d", resp.Status)
	}
}

func TestCodeFor(t *testing.T) {
	tests := []struct {
		status int
		want   Code
	}{
		{http.StatusBadRequest, CodeInvalidRequest},
		{http.StatusNotFound, CodeNotFound},
		{http.StatusConflict, CodeConflict},
		{http.StatusUnprocessableEntity, CodeUnprocessable},
		{http.StatusRequestEntityTooLarge, CodePayloadTooLarge},
		{http.StatusTooManyRequests, CodeTooManyRequests},
		{http.StatusGatewayTimeout, CodeTimeout},
		{http.StatusBadGateway, CodeUpstreamUnavailable},
		{http.StatusServiceUnavailable, CodeUnavailable},
		{http.StatusInternalServerError, CodeInternal},
		{http.StatusTeapot, CodeInternal},
		{0, CodeInternal},
	}

	for _, tc := range tests {
		if got := CodeFor(tc.status); got != tc.want {
			t.Errorf("CodeFor(%d) = %q, want %q", tc.status, got, tc.want)
		}
	}
}

func TestRequestIDFrom(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"absent", context.Background(), ""},
		{"present", WithRequestID(context.Background(), "abc"), "abc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RequestIDFrom(tt.ctx); got != tt.want {
				t.Errorf("RequestIDFrom = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRespondLogLevel: a failure this service caused is an error, one the
// caller caused a warning, and one already logged where it happened is
// debug, so a client asking again and again does not repeat it in the log.
func TestRespondLogLevel(t *testing.T) {
	cause := errors.New("database is locked")
	tests := []struct {
		name      string
		call      func(w http.ResponseWriter, r *http.Request)
		wantLevel string
	}{
		{"a server failure is an error", func(w http.ResponseWriter, r *http.Request) { Respond(w, r, CodeInternal, cause) }, "ERROR"},
		{"a caller's mistake is a warning", func(w http.ResponseWriter, r *http.Request) { Respond(w, r, CodeNotFound, nil) }, "WARN"},
		{"an unknown code is answered as an internal error and logged as one", func(w http.ResponseWriter, r *http.Request) { Respond(w, r, Code("not_a_code"), cause) }, "ERROR"},
		{"a failure already logged is debug", func(w http.ResponseWriter, r *http.Request) {
			RespondLogged(w, r, CodeUpstreamUnavailable, "The configuration could not be assembled.", cause)
		}, "DEBUG"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			defer slog.SetDefault(previous)

			c, w := newTestContext()
			tc.call(w, c)

			var entry map[string]any
			if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
				t.Fatalf("want one JSON log line, got %q", logs.String())
			}
			if entry["level"] != tc.wantLevel {
				t.Errorf("level = %v, want %s", entry["level"], tc.wantLevel)
			}
			if parseResponse(t, w).Message == "" {
				t.Error("the response carries no message")
			}
		})
	}
}

// TestRespondWithFieldsKeepsTheEnvelope covers the answer that carries an
// older shape's fields beside the envelope: the extra fields are written,
// the envelope's own always win, and a request_id the caller passes is never
// written when the request has none.
func TestRespondWithFieldsKeepsTheEnvelope(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	extra := map[string]any{"success": false, "name": "pangolin", "code": "mine", "status": 1, "message": "mine", "request_id": "forged"}

	r, w := newTestContext()
	RespondWithFields(w, r, CodeUpstreamUnavailable, "Connection test failed.", errors.New("dial tcp: refused"), slog.LevelInfo, extra)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("parsing %q: %v", w.Body.String(), err)
	}
	if w.Code != http.StatusBadGateway || body["code"] != string(CodeUpstreamUnavailable) || body["status"] != float64(http.StatusBadGateway) || body["message"] != "Connection test failed." {
		t.Errorf("answer = %d %v, want the envelope's own fields", w.Code, body)
	}
	if body["success"] != false || body["name"] != "pangolin" {
		t.Errorf("answer = %v, want the extra fields beside the envelope", body)
	}
	if _, present := body["request_id"]; present {
		t.Errorf("answer = %v, want no request_id when the request has none", body)
	}
	if strings.Contains(w.Body.String(), "refused") {
		t.Errorf("answer %q carries the error", w.Body.String())
	}
	if !strings.Contains(logs.String(), "level=INFO") || !strings.Contains(logs.String(), "dial tcp: refused") {
		t.Errorf("log = %q, want the error logged at the level given", logs.String())
	}

	r, w = newTestContext()
	r = r.WithContext(WithRequestID(r.Context(), "req-fields"))
	RespondWithFields(w, r, Code("no_such_code"), "", nil, slog.LevelWarn, extra)
	body = map[string]any{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("parsing %q: %v", w.Body.String(), err)
	}
	if w.Code != http.StatusInternalServerError || body["code"] != string(CodeInternal) || body["request_id"] != "req-fields" || body["message"] == "mine" {
		t.Errorf("answer = %d %v, want internal with the request's own id", w.Code, body)
	}
}
