package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// MaxPluginIconSize caps a plugin icon. Catalogue icons are small logos; a
// larger answer is not one and is refused rather than stored.
const MaxPluginIconSize = 512 << 10

// iconTypes are the image types an icon may be served as. Anything else, HTML
// above all, is refused, so a catalogue entry cannot have this service serve
// a page from its own origin.
var iconTypes = map[string]bool{
	"image/png":                true,
	"image/jpeg":               true,
	"image/gif":                true,
	"image/webp":               true,
	"image/x-icon":             true,
	"image/vnd.microsoft.icon": true,
	"image/svg+xml":            true,
}

// PluginIconURL returns the icon address of a catalogue entry when it is one
// this service will fetch: an absolute https address with a host.
func PluginIconURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", false
	}
	return u.String(), true
}

// ErrIconMissing says the icon address answered, but with nothing that can be
// shown: not found, not an image, or too large. Asking again soon would get
// the same answer, so a caller may remember it for long. Any other error,
// such as a timeout or a server error, may pass.
var ErrIconMissing = errors.New("the plugin has no icon that can be shown")

// iconClient is the shared client with every redirect held to https too, so
// an icon host cannot send the fetch on over plain http.
func iconClient(base *http.Client) *http.Client {
	client := *base
	next := base.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("the icon redirect to %s was not followed: icons are fetched over https only", req.URL.Hostname())
		}
		if next != nil {
			return next(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &client
}

// FetchPluginIcon fetches a catalogue icon and returns it with the image type
// it is served as. The type is read from the bytes, not from the upstream's
// header, except for SVG, which has no signature and is recognised by its
// root element.
func FetchPluginIcon(ctx context.Context, rawURL string) ([]byte, string, error) {
	return fetchPluginIcon(ctx, iconClient(GetHTTPClient()), rawURL)
}

func fetchPluginIcon(ctx context.Context, client *http.Client, rawURL string) ([]byte, string, error) {
	iconURL, ok := PluginIconURL(rawURL)
	if !ok {
		return nil, "", errors.New("the icon address is not an https address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, iconURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", "MiddlewareManager/1.0")
	req.Header.Set("Accept", "image/*")

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("failed to fetch the icon: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return nil, "", fmt.Errorf("%w: the icon answered with status %d", ErrIconMissing, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("the icon answered with status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxPluginIconSize+1))
	if err != nil {
		return nil, "", fmt.Errorf("failed to read the icon: %w", err)
	}
	if len(data) > MaxPluginIconSize {
		return nil, "", fmt.Errorf("%w: the icon is larger than %d bytes", ErrIconMissing, MaxPluginIconSize)
	}
	contentType := IconType(data)
	if contentType == "" {
		return nil, "", fmt.Errorf("%w: the icon is not an image", ErrIconMissing)
	}
	return data, contentType, nil
}

// IconType is the image type data holds, or empty when it is no image an icon
// may be.
func IconType(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	detected := http.DetectContentType(data)
	if iconTypes[detected] && detected != "image/svg+xml" {
		return detected
	}
	if isSVG(data) {
		return "image/svg+xml"
	}
	return ""
}

// isSVG reports whether data is an SVG document: an svg root element, after
// an optional XML declaration, doctype, processing instructions and
// comments. The markup before the root is skipped a token at a time, so an
// "<svg" inside a comment is not taken for the root, and the root's name must
// be svg itself, not a name that only starts with it.
func isSVG(data []byte) bool {
	rest := bytes.ToLower(data)
	if len(rest) > 4096 {
		rest = rest[:4096]
	}
	for {
		rest = bytes.TrimLeft(rest, " \t\r\n\ufeff")
		var end []byte
		switch {
		case bytes.HasPrefix(rest, []byte("<?")):
			end = []byte("?>")
		case bytes.HasPrefix(rest, []byte("<!--")):
			end = []byte("-->")
		case bytes.HasPrefix(rest, []byte("<!doctype")):
			end = []byte(">")
		default:
			return isSVGRoot(rest)
		}
		i := bytes.Index(rest, end)
		if i < 0 {
			return false
		}
		rest = rest[i+len(end):]
	}
}

// isSVGRoot reports whether markup opens with an svg element.
func isSVGRoot(markup []byte) bool {
	if !bytes.HasPrefix(markup, []byte("<svg")) || len(markup) == len("<svg") {
		return false
	}
	switch markup[len("<svg")] {
	case ' ', '\t', '\r', '\n', '>', '/':
		return true
	}
	return false
}
