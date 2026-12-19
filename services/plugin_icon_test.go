package services

import (
	"context"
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
		"png":                {png, "image/png"},
		"jpeg":               {"\xff\xd8\xff\xe0\x00\x10JFIF", "image/jpeg"},
		"gif":                {"GIF89a\x01\x00", "image/gif"},
		"svg":                {`<svg xmlns="http://www.w3.org/2000/svg"><circle r="1"/></svg>`, "image/svg+xml"},
		"svg with prolog":    {"<?xml version=\"1.0\"?>\n<!-- logo -->\n<!DOCTYPE svg>\n<svg></svg>", "image/svg+xml"},
		"svg with a script":  {`<svg><script>alert(1)</script></svg>`, "image/svg+xml"},
		"html":               {"<!doctype html><html><body>hi</body></html>", ""},
		"html wrapping svg":  {"<html><svg></svg></html>", ""},
		"text before svg":    {"hello <svg></svg>", ""},
		"script then svg":    {"<script>x</script><svg></svg>", ""},
		"json":               {`{"a":1}`, ""},
		"empty":              {"", ""},
		"unclosed comment":   {"<!-- <svg></svg>", ""},
		"unclosed prolog":    {"<?xml <svg></svg>", ""},
		"plain text":         {"just some words", ""},
		"pdf":                {"%PDF-1.4", ""},
		"unclosed doctype":   {"<!doctype svg", ""},
		"svg uppercase root": {"<SVG></SVG>", "image/svg+xml"},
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
	if _, _, err := fetchPluginIcon(context.Background(), client, url); err == nil {
		t.Error("a closed server's icon was accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := fetchPluginIcon(ctx, client, url); err == nil {
		t.Error("a cancelled fetch was accepted")
	}
}
