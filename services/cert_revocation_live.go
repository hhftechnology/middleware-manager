package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// How far a revocation has got. Marking a certificate revoked in the
// database changes nothing at the door: Traefik refuses it only once every
// mtlswhitelist middleware it runs is HHF Technology's build and has loaded
// the serial. So the state is read back from Traefik itself.
const (
	// RevocationRecorded: the plugin Traefik is set up to load cannot refuse
	// a revoked certificate, so the mark stays in Middleware Manager only.
	RevocationRecorded = "recorded"
	// RevocationPending: the plugin can refuse it, but Traefik has not yet
	// loaded the serial into every mtlswhitelist middleware, or reports one
	// of them as not working.
	RevocationPending = "pending"
	// RevocationEnforced: every mtlswhitelist middleware Traefik runs is
	// working and lists the serial.
	RevocationEnforced = "enforced"
	// RevocationUnchecked: the plugin can refuse it, but Traefik's API could
	// not be read, so nobody knows whether it has loaded the serial.
	RevocationUnchecked = "unchecked"
)

// RevocationLoad is what Traefik's API says about the mtlswhitelist
// middlewares it runs.
type RevocationLoad struct {
	// Middlewares counts the mtlswhitelist middlewares Traefik runs.
	Middlewares int
	// Failing names the ones Traefik reports as not working.
	Failing []string
	// serials holds, for each working middleware, the serials it lists.
	serials []map[string]bool
	// StartedAt is when the Traefik read started, the earliest of them
	// when several were read. Traefik loads a plugin build only at start,
	// so a static configuration changed after it says nothing yet about
	// the build running.
	StartedAt time.Time
}

// StartedBefore reports whether any Traefik read started before t, and so
// may still run the plugin build its static configuration named before then.
func (l RevocationLoad) StartedBefore(t time.Time) bool {
	return !l.StartedAt.IsZero() && l.StartedAt.Before(t)
}

// Carries reports whether every mtlswhitelist middleware is working and
// lists the serial. With no such middleware there is nothing that could
// refuse the certificate, so the answer is no.
func (l RevocationLoad) Carries(serial string) bool {
	if l.Middlewares == 0 || len(l.Failing) > 0 {
		return false
	}
	for _, listed := range l.serials {
		if !listed[serial] {
			return false
		}
	}
	return true
}

// revocationPageSize is how many middlewares one request to Traefik's API
// asks for; Traefik pages its lists and names the next page in X-Next-Page.
const revocationPageSize = 100

// maxRevocationPages bounds the pages read from one Traefik, so an API that
// keeps naming a next page cannot hold the check open.
const maxRevocationPages = 1000

// ReadRevocationLoad reads every page of the HTTP middlewares from Traefik's
// API and keeps the mtlswhitelist ones, with when that Traefik started, since
// a plugin build is loaded only at start.
//
// The start is read before the middlewares and again after them, and the two
// must agree. Otherwise a restart in between, which is how a plugin upgrade
// is loaded, could pair the old process's middlewares with the new process's
// start, and the answer would describe a Traefik that never ran. A restart in
// between is read again, a few times, before it is reported.
func ReadRevocationLoad(ctx context.Context, client *http.Client, source models.DataSourceConfig) (RevocationLoad, error) {
	for range maxRevocationReads {
		before, err := readTraefikStart(ctx, client, source)
		if err != nil {
			return RevocationLoad{}, err
		}
		load, err := readRevocationPages(ctx, client, source)
		if err != nil {
			return RevocationLoad{}, err
		}
		after, err := readTraefikStart(ctx, client, source)
		if err != nil {
			return RevocationLoad{}, err
		}
		if before.Equal(after) {
			load.StartedAt = after
			return load, nil
		}
	}
	return RevocationLoad{}, errTraefikRestarting
}

// maxRevocationReads is how many times the middlewares are read while
// Traefik keeps restarting under the read.
const maxRevocationReads = 3

// errTraefikRestarting reports a Traefik that restarted during every read.
var errTraefikRestarting = errors.New("traefik restarted while its middlewares were being read; ask again once it has started")

// readRevocationPages reads every page of the HTTP middlewares and keeps the
// mtlswhitelist ones.
func readRevocationPages(ctx context.Context, client *http.Client, source models.DataSourceConfig) (RevocationLoad, error) {
	var load RevocationLoad
	for page := 1; ; page++ {
		if page > maxRevocationPages {
			return RevocationLoad{}, fmt.Errorf("traefik's API named more than %d pages of middlewares", maxRevocationPages)
		}
		body, next, err := getTraefikAPI(ctx, client, source, fmt.Sprintf("/api/http/middlewares?per_page=%d&page=%d", revocationPageSize, page))
		if err != nil {
			return RevocationLoad{}, err
		}
		one, err := parseRevocationLoad(body)
		if err != nil {
			return RevocationLoad{}, err
		}
		load.Add(one)
		// Traefik names page 1 again on the last page; a next page that is
		// missing or not further on ends the list.
		if !laterPage(next, page) {
			break
		}
	}
	sort.Strings(load.Failing)
	return load, nil
}

// laterPage reports whether Traefik's next-page header names a page after
// this one.
func laterPage(next string, page int) bool {
	n, err := strconv.Atoi(strings.TrimSpace(next))
	return err == nil && n > page
}

// readTraefikStart reads when Traefik started, from /api/version.
func readTraefikStart(ctx context.Context, client *http.Client, source models.DataSourceConfig) (time.Time, error) {
	body, _, err := getTraefikAPI(ctx, client, source, "/api/version")
	if err != nil {
		return time.Time{}, err
	}
	var version struct {
		StartDate time.Time `json:"startDate"`
	}
	if err := json.Unmarshal(body, &version); err != nil || version.StartDate.IsZero() {
		return time.Time{}, fmt.Errorf("traefik's API did not say when Traefik started")
	}
	return version.StartDate, nil
}

// getTraefikAPI reads one path of Traefik's API and returns the body and the
// X-Next-Page header.
func getTraefikAPI(ctx context.Context, client *http.Client, source models.DataSourceConfig, path string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL+path, nil)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create the request to Traefik: %w", err)
	}
	applyDataSourceCredentials(req, source)
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("traefik's API could not be reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("traefik's API answered %d", resp.StatusCode)
	}
	body, err := readUpstreamBody(resp.Body)
	if err != nil {
		return nil, "", err
	}
	return body, resp.Header.Get("X-Next-Page"), nil
}

// traefikPluginMiddleware is the part of a middleware in Traefik's API that
// the check needs.
type traefikPluginMiddleware struct {
	Name   string                                `json:"name"`
	Status string                                `json:"status"`
	Plugin map[string]map[string]json.RawMessage `json:"plugin"`
}

func parseRevocationLoad(body []byte) (RevocationLoad, error) {
	middlewares, err := decodePluginMiddlewares(body)
	if err != nil {
		return RevocationLoad{}, err
	}
	var load RevocationLoad
	for _, mw := range middlewares {
		conf, ok := mw.Plugin["mtlswhitelist"]
		if !ok {
			continue
		}
		load.Middlewares++
		if mw.Status != "enabled" {
			load.Failing = append(load.Failing, mw.Name)
			continue
		}
		listed := map[string]bool{}
		if raw, ok := conf["revokedSerials"]; ok {
			serials, err := decodeSerials(raw)
			if err != nil {
				return RevocationLoad{}, fmt.Errorf("the revoked serials of %s could not be read: %w", mw.Name, err)
			}
			for _, s := range serials {
				listed[s] = true
			}
		}
		load.serials = append(load.serials, listed)
	}
	return load, nil
}

// decodeSerials reads a list of serials. Some providers hand lists on as
// objects keyed "0", "1" and so on, so those are read too. Numbers are kept
// as written, so a long decimal serial keeps every digit.
func decodeSerials(raw json.RawMessage) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value interface{}
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	var items []interface{}
	switch v := value.(type) {
	case []interface{}:
		items = v
	case map[string]interface{}:
		for _, item := range v {
			items = append(items, item)
		}
	default:
		return nil, fmt.Errorf("a list was expected")
	}
	serials := make([]string, 0, len(items))
	for _, item := range items {
		serials = append(serials, fmt.Sprint(item))
	}
	return serials, nil
}

// decodePluginMiddlewares accepts the list Traefik answers with, and the map
// some versions and proxies use, named by key.
func decodePluginMiddlewares(body []byte) ([]traefikPluginMiddleware, error) {
	list, err := DecodeArrayOrMap(body, func(mw *traefikPluginMiddleware, name string) {
		if mw.Name == "" {
			mw.Name = name
		}
	})
	if err != nil {
		return nil, fmt.Errorf("traefik's middlewares could not be read: %w", err)
	}
	return list, nil
}

// TraefikInstance is a data source that reads one Traefik's own API.
type TraefikInstance struct {
	Name   string
	Source models.DataSourceConfig
}

// TraefikAPISources lists every data source that reads a Traefik's own API,
// by name, each address once, so a revocation is confirmed on every Traefik
// this service knows of and not on one picked among them. The active source
// counts too when it is a Traefik that no named source reaches.
func TraefikAPISources(active models.DataSourceConfig, sources map[string]models.DataSourceConfig) []TraefikInstance {
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	seen := map[string]bool{}
	var instances []TraefikInstance
	for _, name := range names {
		if s := sources[name]; s.Type == models.TraefikAPI && s.URL != "" && !seen[s.URL] {
			seen[s.URL] = true
			instances = append(instances, TraefikInstance{Name: name, Source: s})
		}
	}
	if active.Type == models.TraefikAPI && active.URL != "" && !seen[active.URL] {
		instances = append(instances, TraefikInstance{Name: "active", Source: active})
	}
	return instances
}

// Add folds another Traefik's middlewares into l, so a serial counts as
// carried only when every Traefik read lists it.
func (l *RevocationLoad) Add(other RevocationLoad) {
	l.Middlewares += other.Middlewares
	l.Failing = append(l.Failing, other.Failing...)
	l.serials = append(l.serials, other.serials...)
	if l.StartedAt.IsZero() || (!other.StartedAt.IsZero() && other.StartedAt.Before(l.StartedAt)) {
		l.StartedAt = other.StartedAt
	}
}
