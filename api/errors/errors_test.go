package errors

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

// newTestContext returns a context carrying a request, because the envelope
// logs the method and path of the request it is answering.
func newTestContext() (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/middlewares/abc", nil)
	return c, w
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
	CodeNotFound,
	CodeConflict,
	CodeUnprocessable,
	CodePayloadTooLarge,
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
		{"timeout", CodeTimeout, http.StatusGatewayTimeout},
		{"upstream", CodeUpstreamUnavailable, http.StatusBadGateway},
		{"unavailable", CodeUnavailable, http.StatusServiceUnavailable},
		{"internal", CodeInternal, http.StatusInternalServerError},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, w := newTestContext()
			Respond(c, tc.code, nil)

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
			if !c.IsAborted() {
				t.Error("the request was not aborted, so a handler that forgets to return would answer twice")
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
		call func(c *gin.Context)
	}{
		{"default message", func(c *gin.Context) { Respond(c, CodeUpstreamUnavailable, wrapped) }},
		{"caller message", func(c *gin.Context) {
			RespondMessage(c, CodeInternal, "The request could not be completed.", wrapped)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w := newTestContext()
			tc.call(c)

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
	RespondMessage(c, CodeNotFound, "That middleware does not exist.", nil)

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
	RespondMessage(c, CodeConflict, "", nil)

	if got := parseResponse(t, w).Message; got != catalogue[CodeConflict].message {
		t.Errorf("message = %q, want the catalogue's %q", got, catalogue[CodeConflict].message)
	}
}

func TestRespondCarriesTheRequestID(t *testing.T) {
	c, w := newTestContext()
	c.Set(RequestIDKey(), "0123456789abcdef")
	Respond(c, CodeInternal, errors.New("boom"))

	if got := parseResponse(t, w).RequestID; got != "0123456789abcdef" {
		t.Errorf("request_id = %q, want the id the request carries", got)
	}
}

func TestRespondWithoutARequestIDOmitsTheField(t *testing.T) {
	c, w := newTestContext()
	Respond(c, CodeInternal, nil)

	if strings.Contains(w.Body.String(), "request_id") {
		t.Errorf("body names request_id with no id to report: %s", w.Body.String())
	}
}

// TestRespondWithAnUnknownCodeAnswersInternal keeps a mistyped code from
// answering with an empty envelope and a zero status.
func TestRespondWithAnUnknownCodeAnswersInternal(t *testing.T) {
	c, w := newTestContext()
	Respond(c, Code("no_such_code"), nil)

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
	t.Run("absent", func(t *testing.T) {
		c, _ := newTestContext()
		if got := RequestIDFrom(c); got != "" {
			t.Errorf("RequestIDFrom = %q, want empty", got)
		}
	})

	t.Run("wrong type", func(t *testing.T) {
		c, _ := newTestContext()
		c.Set(RequestIDKey(), 42)
		if got := RequestIDFrom(c); got != "" {
			t.Errorf("RequestIDFrom = %q, want empty", got)
		}
	})

	t.Run("present", func(t *testing.T) {
		c, _ := newTestContext()
		c.Set(RequestIDKey(), "abc")
		if got := RequestIDFrom(c); got != "abc" {
			t.Errorf("RequestIDFrom = %q, want %q", got, "abc")
		}
	})
}
