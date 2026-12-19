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

// FetchPluginIcon fetches a catalogue icon and returns it with the image type
// it is served as. The type is read from the bytes, not from the upstream's
// header, except for SVG, which has no signature and is recognised by its
// root element.
func FetchPluginIcon(ctx context.Context, rawURL string) ([]byte, string, error) {
	return fetchPluginIcon(ctx, GetHTTPClient(), rawURL)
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
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("the icon answered with status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxPluginIconSize+1))
	if err != nil {
		return nil, "", fmt.Errorf("failed to read the icon: %w", err)
	}
	if len(data) > MaxPluginIconSize {
		return nil, "", fmt.Errorf("the icon is larger than %d bytes", MaxPluginIconSize)
	}
	contentType := IconType(data)
	if contentType == "" {
		return nil, "", errors.New("the icon is not an image")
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
// an optional XML declaration, doctype and comments.
func isSVG(data []byte) bool {
	head := bytes.ToLower(bytes.TrimSpace(data))
	if len(head) > 4096 {
		head = head[:4096]
	}
	if bytes.Contains(head, []byte("<html")) || bytes.Contains(head, []byte("<script")) && !bytes.Contains(head, []byte("<svg")) {
		return false
	}
	idx := bytes.Index(head, []byte("<svg"))
	if idx < 0 {
		return false
	}
	prefix := head[:idx]
	// Only a declaration, a doctype or comments may come before the root.
	for len(bytes.TrimSpace(prefix)) > 0 {
		prefix = bytes.TrimSpace(prefix)
		var end int
		switch {
		case bytes.HasPrefix(prefix, []byte("<?xml")):
			end = bytes.Index(prefix, []byte("?>")) + 2
		case bytes.HasPrefix(prefix, []byte("<!--")):
			end = bytes.Index(prefix, []byte("-->")) + 3
		case bytes.HasPrefix(prefix, []byte("<!doctype")):
			end = bytes.IndexByte(prefix, '>') + 1
		default:
			return false
		}
		if end <= 1 {
			return false
		}
		prefix = prefix[end:]
	}
	return true
}
