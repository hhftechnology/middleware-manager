package services

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPluginIconURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://raw.githubusercontent.com/a/b/main/.assets/icon.png": true,
		" https://example.com/icon.svg ":                              true,
		"http://example.com/icon.png":                                 false,
		".assets/icon.png":                                            false,
		"":                                                            false,
		"https://":                                                    false,
		"https://user:pass@example.com/icon.png":                      false,
		"javascript:alert(1)":                                         false,
		"file:///etc/passwd":                                          false,
	} {
		if _, got := PluginIconURL(raw); got != want {
			t.Errorf("PluginIconURL(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestIconType(t *testing.T) {
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	tests := map[string]struct {
		data string
		want string
	}{
		"png":                             {png, "image/png"},
		"jpeg":                            {"\xff\xd8\xff\xe0\x00\x10JFIF", "image/jpeg"},
		"gif":                             {"GIF89a\x01\x00", "image/gif"},
		"svg":                             {`<svg xmlns="http://www.w3.org/2000/svg"><circle r="1"/></svg>`, "image/svg+xml"},
		"svg with prolog":                 {"<?xml version=\"1.0\"?>\n<!-- logo -->\n<!DOCTYPE svg>\n<svg></svg>", "image/svg+xml"},
		"svg with a script":               {`<svg><script>alert(1)</script></svg>`, "image/svg+xml"},
		"html":                            {"<!doctype html><html><body>hi</body></html>", ""},
		"html wrapping svg":               {"<html><svg></svg></html>", ""},
		"text before svg":                 {"hello <svg></svg>", ""},
		"script then svg":                 {"<script>x</script><svg></svg>", ""},
		"json":                            {`{"a":1}`, ""},
		"empty":                           {"", ""},
		"unclosed comment":                {"<!-- <svg></svg>", ""},
		"unclosed prolog":                 {"<?xml <svg></svg>", ""},
		"plain text":                      {"just some words", ""},
		"pdf":                             {"%PDF-1.4", ""},
		"unclosed doctype":                {"<!doctype svg", ""},
		"svg uppercase root":              {"<SVG></SVG>", "image/svg+xml"},
		"svg named in a comment":          {"<!-- <svg> --><svg></svg>", "image/svg+xml"},
		"comment names svg, root is html": {"<!-- <svg> --><html></html>", ""},
		"root only starts with svg":       {"<svgfoo></svgfoo>", ""},
		"self-closing svg":                {"<svg/>", "image/svg+xml"},
		"processing instruction":          {"<?xml-stylesheet href=\"a\"?><svg></svg>", "image/svg+xml"},
		"byte order mark":                 {"\ufeff<svg></svg>", "image/svg+xml"},
		"bare svg tag":                    {"<svg", ""},
	}
	for name, tt := range tests {
		if got := IconType([]byte(tt.data)); got != tt.want {
			t.Errorf("%s: IconType = %q, want %q", name, got, tt.want)
		}
	}
}

func TestFetchPluginIconRefusesAnAddressThatIsNotHTTPS(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1/icon.png", "file:///etc/passwd", ""} {
		if _, _, err := FetchPluginIcon(context.Background(), raw); err == nil || !strings.Contains(err.Error(), "https") {
			t.Errorf("FetchPluginIcon(%q) error = %v, want a refusal", raw, err)
		}
	}
}

func TestFetchPluginIcon(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/icon.png":
			// The upstream's own type is not trusted; the bytes decide.
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write(png)
		case "/page.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("<html><script>alert(1)</script></html>"))
		case "/huge.png":
			_, _ = w.Write(append(png, make([]byte, MaxPluginIconSize)...))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	data, contentType, err := fetchPluginIcon(context.Background(), server.Client(), server.URL+"/icon.png")
	if err != nil || contentType != "image/png" || string(data) != string(png) {
		t.Errorf("icon.png = %q, %q, %v, want the PNG", data, contentType, err)
	}
	for _, path := range []string{"/page.png", "/huge.png", "/missing.png"} {
		if _, _, err := fetchPluginIcon(context.Background(), server.Client(), server.URL+path); err == nil {
			t.Errorf("%s was accepted as an icon", path)
		}
	}
}

func TestFetchPluginIconReportsATransportFailure(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	url := server.URL + "/icon.png"
	client := server.Client()
	server.Close()
	_, _, err := fetchPluginIcon(context.Background(), client, url)
	if err == nil || errors.Is(err, ErrIconMissing) {
		t.Errorf("a closed server = %v, want a failure that may pass", err)
	}
}

func TestFetchPluginIconStopsWhenCancelled(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(png)
	}))
	defer server.Close()
	if _, _, err := fetchPluginIcon(context.Background(), server.Client(), server.URL+"/icon.png"); err != nil {
		t.Fatalf("a working icon failed: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := fetchPluginIcon(ctx, server.Client(), server.URL+"/icon.png"); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled fetch = %v, want context.Canceled", err)
	}
}

func TestFetchPluginIconSaysWhenThereIsNoIcon(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gone.png":
			w.WriteHeader(http.StatusGone)
		case "/busy.png":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	for path, missing := range map[string]bool{"/missing.png": true, "/gone.png": true, "/busy.png": false} {
		_, _, err := fetchPluginIcon(context.Background(), server.Client(), server.URL+path)
		if err == nil || errors.Is(err, ErrIconMissing) != missing {
			t.Errorf("%s = %v, want missing %v", path, err, missing)
		}
	}
}

func TestIconRedirectsStayOnHTTPS(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the icon fetch followed a redirect to plain http")
	}))
	defer plain.Close()
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	var secure *httptest.Server
	secure = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-plain.png":
			http.Redirect(w, r, plain.URL+"/icon.png", http.StatusFound)
		case "/to-secure.png":
			http.Redirect(w, r, secure.URL+"/icon.png", http.StatusFound)
		default:
			_, _ = w.Write(png)
		}
	}))
	defer secure.Close()
	client := iconClient(secure.Client())
	if _, _, err := fetchPluginIcon(context.Background(), client, secure.URL+"/to-plain.png"); err == nil {
		t.Error("an icon redirected to plain http was fetched")
	}
	if _, _, err := fetchPluginIcon(context.Background(), client, secure.URL+"/to-secure.png"); err != nil {
		t.Errorf("an icon redirected over https failed: %v", err)
	}
	if iconClient(GetHTTPClient()).CheckRedirect == nil {
		t.Error("the shared icon client has no redirect check")
	}
}
