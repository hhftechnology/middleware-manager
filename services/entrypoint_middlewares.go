package services

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// Traefik's static configuration can put middlewares on an entry point
// (entryPoints.<name>.http.middlewares). Traefik then runs them first on every
// router of that entry point, whatever the router's own list says, and it does
// not drop a router's own copy of the same middleware: the same reference runs
// twice. Pangolin's stock CrowdSec setup does this with crowdsec@file.
//
// EntrypointMiddlewares reads which middlewares each entry point adds, so the
// rest of Middleware Manager can show them, keep from serving a router a
// second copy of the same one, and say when the static configuration names a
// middleware Traefik cannot find. It reads two places:
//
//   - Traefik's API (/api/entrypoints and /api/http/middlewares), which says
//     what Traefik actually runs and whether each middleware exists. It wins
//     when it answers.
//   - The static configuration file, which is the fallback while the API does
//     not answer, and the only place that says whether a file provider is
//     declared at all.

// Where an EntrypointSnapshot came from.
const (
	EntrypointSourceTraefikAPI = "traefik_api"
	EntrypointSourceStaticFile = "static_file"
	EntrypointSourceNone       = "none"
)

// Codes for a problem with the entry points, as the status endpoint reports them.
const (
	// The entry point names a middleware Traefik does not have, so Traefik
	// turns off every router on that entry point.
	EntrypointProblemMissing = "entrypoint_middleware_missing"
	// The entry point names a middleware from the file provider, and the
	// static configuration declares no file provider.
	EntrypointProblemNoFileProvider = "entrypoint_file_provider_missing"
	// Traefik has the middleware but reports it as not working.
	EntrypointProblemError = "entrypoint_middleware_error"
	// A resource's middleware is the very one its entry point already adds,
	// so it is not served a second time.
	EntrypointDuplicate = "entrypoint_duplicate"
	// A resource's middleware is of the same kind as one its entry point
	// already adds (two CrowdSec bouncers, say), so both run.
	EntrypointSameKind = "entrypoint_same_kind"
	// A chain on a resource runs a middleware its entry point already adds,
	// so it runs twice. The chain is still served, since others share it.
	EntrypointInChain = "entrypoint_in_chain"
	// A resource's middleware is one some, not all, of its router's entry
	// points add. It stays on the router.
	EntrypointPartial = "entrypoint_partial"
	// A resource's middleware is one an entry point is said to add, but
	// Traefik has not confirmed it recently. It stays on the router.
	EntrypointUnconfirmed = "entrypoint_unconfirmed"
)

// EntrypointMiddleware is one middleware an entry point adds.
type EntrypointMiddleware struct {
	// Ref is the reference as Traefik resolves it, such as "crowdsec@file".
	Ref string `json:"ref"`
	// Kind is what it does: a plugin's name ("crowdsec") or a built-in type
	// ("ratelimit"), in lower case, or "" when it is not known.
	Kind string `json:"kind"`
	// Status is "enabled", "missing", "error", or "unknown" when only the
	// static file was read.
	Status string `json:"status"`
	// Backend is "unchecked" for a middleware that calls a service of its
	// own, a plugin such as CrowdSec or a ForwardAuth, when Traefik reports
	// it enabled. Enabled says Traefik loaded it, not that it reaches that
	// service: a CrowdSec bouncer whose LAPI cannot be reached stays enabled
	// while it refuses every request.
	Backend string `json:"backend,omitempty"`
}

// BackendUnchecked marks an enabled middleware whose own service Traefik's
// API does not report on.
const BackendUnchecked = "unchecked"

// builtinMiddlewareKinds are Traefik's own HTTP middleware types, in lower
// case as its API reports them, as Traefik v3.8 lists them. A type outside them is a plugin's name.
var builtinMiddlewareKinds = map[string]bool{
	"addprefix": true, "basicauth": true, "buffering": true, "chain": true, "circuitbreaker": true,
	"compress": true, "contenttype": true, "digestauth": true, "encodedcharacters": true, "errors": true, "forwardauth": true,
	"grpcweb": true, "headers": true, "ipallowlist": true, "ipwhitelist": true, "inflightreq": true,
	"passtlsclientcert": true, "ratelimit": true, "redirectregex": true, "redirectscheme": true,
	"replacepath": true, "replacepathregex": true, "retry": true, "stripprefix": true, "stripprefixregex": true,
	"tap": true,
}

// callsOwnBackend is whether a middleware of this kind depends on a service
// Traefik's API says nothing about: a ForwardAuth; a Tap, which can refuse a
// request when its record service cannot be reached; or any plugin, which may
// call one, as CrowdSec calls its LAPI. A plugin is known by its settings, as
// its kind is its key and can match a built-in's. An unknown kind is not
// guessed at.
func callsOwnBackend(kind string, plugin bool) bool {
	return plugin || kind == "forwardauth" || kind == "tap" || (kind != "" && !builtinMiddlewareKinds[kind])
}

// EntrypointInfo is one entry point and the middlewares it adds.
type EntrypointInfo struct {
	Name        string                 `json:"name"`
	Middlewares []EntrypointMiddleware `json:"middlewares"`
}

// EntrypointProblem is something wrong with the entry points' middlewares.
type EntrypointProblem struct {
	Code       string `json:"code"`
	Entrypoint string `json:"entrypoint"`
	Middleware string `json:"middleware"`
	Message    string `json:"message"`
}

// EntrypointSnapshot is what was read, and when.
type EntrypointSnapshot struct {
	Source      string              `json:"source"`
	ReadAt      time.Time           `json:"read_at"`
	Entrypoints []EntrypointInfo    `json:"entrypoints"`
	Problems    []EntrypointProblem `json:"problems"`
	// kinds maps every middleware reference Traefik reported to its kind,
	// so an external middleware's kind can be compared too.
	kinds map[string]string
	// plugins maps every middleware Traefik reported plugin settings for to
	// its plugin key, in lower case. A plugin's kind alone can match a
	// built-in type's.
	plugins map[string]string
	// chains maps every chain Traefik reported to its members, qualified by
	// the chain's provider, so a chain from another provider can be followed.
	chains map[string][]string
	// modules maps a plugin key from the static configuration
	// (experimental.plugins and experimental.localPlugins), in lower case, to
	// the module it loads, without its version. Two keys can load one module.
	modules map[string]string
	// origin is the address of the Traefik API it was read from.
	origin string
}

// Middlewares returns the middlewares the given entry points add, without
// repeats, in entry point order.
func (s *EntrypointSnapshot) Middlewares(entrypoints []string) []EntrypointMiddleware {
	if s == nil {
		return nil
	}
	var out []EntrypointMiddleware
	seen := map[string]bool{}
	for _, name := range entrypoints {
		for _, ep := range s.Entrypoints {
			if ep.Name != strings.TrimSpace(name) {
				continue
			}
			for _, mw := range ep.Middlewares {
				if !seen[mw.Ref] {
					seen[mw.Ref] = true
					out = append(out, mw)
				}
			}
		}
	}
	return out
}

// names returns the entry points the snapshot knows.
func (s *EntrypointSnapshot) names() []string {
	if s == nil {
		return nil
	}
	out := make([]string, 0, len(s.Entrypoints))
	for _, ep := range s.Entrypoints {
		out = append(out, ep.Name)
	}
	return out
}

// KindOf returns the kind of a middleware Traefik reported, by reference.
func (s *EntrypointSnapshot) KindOf(ref string) string {
	if s == nil {
		return ""
	}
	return s.kinds[ref]
}

// PluginOf returns the plugin key, in lower case, of a middleware Traefik
// reported plugin settings for, or "" when it reported none.
func (s *EntrypointSnapshot) PluginOf(ref string) string {
	if s == nil {
		return ""
	}
	return s.plugins[ref]
}

// ChainOf returns the members of a chain Traefik reported, qualified by the
// chain's provider, and whether it reported one.
func (s *EntrypointSnapshot) ChainOf(ref string) ([]string, bool) {
	if s == nil {
		return nil, false
	}
	members, ok := s.chains[ref]
	return members, ok
}

// ModuleOf returns the module a plugin key loads, as the static
// configuration declares it, or "" when that is not known.
func (s *EntrypointSnapshot) ModuleOf(key string) string {
	if s == nil {
		return ""
	}
	return s.modules[strings.ToLower(key)]
}

// QualifyRef returns a middleware reference as Traefik resolves it from a
// router served by provider: a name without "@provider" belongs to the
// router's own provider.
func QualifyRef(ref, provider string) string {
	if strings.Contains(ref, "@") {
		return ref
	}
	return ref + "@" + provider
}

// MiddlewareKind returns the kind of a dynamic middleware definition: the
// plugin's name for a plugin, otherwise its type, in lower case.
func MiddlewareKind(definition map[string]interface{}) string {
	if len(definition) != 1 {
		return ""
	}
	for key, value := range definition {
		if key == "plugin" {
			if plugin, ok := value.(map[string]interface{}); ok && len(plugin) == 1 {
				for name := range plugin {
					return strings.ToLower(name)
				}
			}
			return ""
		}
		return strings.ToLower(key)
	}
	return ""
}

// EntrypointReader keeps the last EntrypointSnapshot and refreshes it in the
// background, so building Traefik's configuration never waits on Traefik's
// API.
type EntrypointReader struct {
	// traefik returns a fetcher for Traefik's API, or nil when none is set.
	traefik func() *TraefikFetcher
	// static reads the static configuration file; a nil map with a nil error
	// means there is no file to read.
	static func() (map[string]interface{}, error)
	// changed is called after a refresh that changed the snapshot.
	changed func()

	mu       sync.RWMutex
	snapshot *EntrypointSnapshot
	task     *backgroundTask
}

// NewEntrypointReader returns a reader. Either source may be nil.
func NewEntrypointReader(traefik func() *TraefikFetcher, static func() (map[string]interface{}, error), changed func()) *EntrypointReader {
	return &EntrypointReader{traefik: traefik, static: static, changed: changed, task: newBackgroundTask(),
		snapshot: &EntrypointSnapshot{Source: EntrypointSourceNone, kinds: map[string]string{}}}
}

// Snapshot returns the last snapshot read. It is never nil.
//
// What one Traefik said its entry points add says nothing about another, so
// once the Traefik address has changed, a read from the old one is returned
// as unconfirmed (no read time) until the new one is read.
func (r *EntrypointReader) Snapshot() *EntrypointSnapshot {
	if r == nil {
		return &EntrypointSnapshot{Source: EntrypointSourceNone}
	}
	r.mu.RLock()
	snapshot := r.snapshot
	r.mu.RUnlock()
	if snapshot.Source == EntrypointSourceTraefikAPI && r.traefikAddress() != snapshot.origin {
		unconfirmed := *snapshot
		unconfirmed.ReadAt = time.Time{}
		return &unconfirmed
	}
	return snapshot
}

// traefikAddress is the address of the Traefik API the reader reads now.
func (r *EntrypointReader) traefikAddress() string {
	if r.traefik == nil {
		return ""
	}
	if fetcher := r.traefik(); fetcher != nil {
		return fetcher.config.URL
	}
	return ""
}

// Start refreshes the snapshot every interval until Stop. Call Refresh once
// before it, so the first configuration Traefik is served already knows what
// the entry points add.
func (r *EntrypointReader) Start(interval time.Duration) {
	if !r.task.begin() {
		return
	}
	defer r.task.finish()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			r.Refresh(context.Background())
		case <-r.task.stopping():
			return
		}
	}
}

// Stop ends Start and waits for a refresh under way.
func (r *EntrypointReader) Stop() {
	r.task.halt("entry point reader")
}

// Refresh reads the sources again and keeps the result.
func (r *EntrypointReader) Refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	next := r.read(ctx)
	r.mu.Lock()
	previous := r.snapshot
	r.snapshot = next
	r.mu.Unlock()
	if r.changed != nil && !sameSnapshot(previous, next) {
		r.changed()
	}
}

// sameSnapshot reports whether two snapshots lead to the same served
// configuration: the same middlewares on the same entry points, and the same
// kinds for the middlewares Traefik reported. Where they were read from and
// the problems found only change the status, which reads the snapshot live,
// so they do not end the configuration cache.
func sameSnapshot(a, b *EntrypointSnapshot) bool {
	if a == nil || b == nil {
		return a == b
	}
	// A read from another Traefik confirms what the first did not.
	if a.origin != b.origin {
		return false
	}
	if !slices.EqualFunc(a.Entrypoints, b.Entrypoints, func(x, y EntrypointInfo) bool {
		return x.Name == y.Name && slices.Equal(x.Middlewares, y.Middlewares)
	}) {
		return false
	}
	// Kinds are only compared against what an entry point adds.
	if len(a.Entrypoints) > 0 && !maps.Equal(a.kinds, b.kinds) {
		return false
	}
	// Which plugins run, and what chains hold, decide the notices about a
	// plugin that runs twice on a router, entry point or not.
	return maps.Equal(a.plugins, b.plugins) && maps.Equal(a.modules, b.modules) &&
		maps.EqualFunc(a.chains, b.chains, slices.Equal[[]string])
}

// staticView is what the static file says.
type staticView struct {
	entrypoints  map[string][]string
	modules      map[string]string
	fileProvider bool
	read         bool
}

func (r *EntrypointReader) readStatic() (staticView, error) {
	view := staticView{entrypoints: map[string][]string{}, modules: map[string]string{}}
	if r.static == nil {
		return view, nil
	}
	config, err := r.static()
	if err != nil || config == nil {
		return view, err
	}
	view.read = true
	if providers, ok := config["providers"].(map[string]interface{}); ok {
		_, view.fileProvider = providers["file"]
	}
	if experimental, ok := config["experimental"].(map[string]interface{}); ok {
		for _, section := range []string{"plugins", "localPlugins"} {
			declared, _ := experimental[section].(map[string]interface{})
			for key, raw := range declared {
				entry, _ := raw.(map[string]interface{})
				module, _ := entry["moduleName"].(string)
				module = strings.ToLower(strings.TrimSpace(strings.Split(module, "@")[0]))
				if module != "" {
					view.modules[strings.ToLower(key)] = module
				}
			}
		}
	}
	entryPoints, _ := config["entryPoints"].(map[string]interface{})
	for name, raw := range entryPoints {
		ep, _ := raw.(map[string]interface{})
		httpSection, _ := ep["http"].(map[string]interface{})
		list, _ := httpSection["middlewares"].([]interface{})
		for _, item := range list {
			if ref, ok := item.(string); ok && strings.TrimSpace(ref) != "" {
				view.entrypoints[name] = append(view.entrypoints[name], strings.TrimSpace(ref))
			}
		}
	}
	return view, nil
}

func (r *EntrypointReader) read(ctx context.Context) *EntrypointSnapshot {
	snapshot := &EntrypointSnapshot{Source: EntrypointSourceNone, ReadAt: time.Now().UTC(), kinds: map[string]string{},
		plugins: map[string]string{}, chains: map[string][]string{}}
	static, staticErr := r.readStatic()
	if staticErr != nil {
		slog.Debug("the static configuration could not be read for entry point middlewares", slog.String("error", staticErr.Error()))
	}
	snapshot.modules = static.modules

	var data *models.FullTraefikData
	if r.traefik != nil {
		if fetcher := r.traefik(); fetcher != nil {
			full, err := fetcher.FetchFullData(ctx)
			if err != nil {
				slog.Debug("Traefik's API could not be read for entry point middlewares", slog.String("error", err.Error()))
			} else if full != nil && full.Entrypoints != nil {
				data = full
				snapshot.origin = fetcher.config.URL
			}
		}
	}

	switch {
	case data != nil:
		snapshot.Source = EntrypointSourceTraefikAPI
		// Without Traefik's middleware list, what an entry point adds is
		// not known to be missing or working.
		listed := !slices.Contains(data.Unread, "http_middlewares")
		known := map[string]models.TraefikMiddleware{}
		plugins := map[string]bool{}
		for _, mw := range data.HTTPMiddlewares {
			ref := QualifyRef(mw.Name, mw.Provider)
			known[ref] = mw
			snapshot.kinds[ref] = strings.ToLower(mw.Type)
			if mw.IsPlugin {
				plugins[ref] = true
				snapshot.plugins[ref] = strings.ToLower(mw.Type)
			}
			if mw.ChainMembers != nil {
				_, provider, _ := strings.Cut(ref, "@")
				members := make([]string, 0, len(mw.ChainMembers))
				for _, member := range mw.ChainMembers {
					members = append(members, QualifyRef(strings.TrimSpace(member), provider))
				}
				snapshot.chains[ref] = members
			}
		}
		for _, ep := range data.Entrypoints {
			info := EntrypointInfo{Name: ep.Name}
			if ep.HTTP != nil {
				for _, ref := range ep.HTTP.Middlewares {
					entry := EntrypointMiddleware{Ref: ref, Status: "enabled"}
					mw, found := known[ref]
					switch {
					case !listed:
						entry.Status = "unknown"
					case !found:
						entry.Status = "missing"
					case mw.Status != "" && mw.Status != "enabled":
						entry.Status = "error"
					}
					entry.Kind = snapshot.kinds[ref]
					if entry.Status == "enabled" && callsOwnBackend(entry.Kind, plugins[ref]) {
						entry.Backend = BackendUnchecked
					}
					info.Middlewares = append(info.Middlewares, entry)
				}
			}
			if len(info.Middlewares) > 0 {
				snapshot.Entrypoints = append(snapshot.Entrypoints, info)
			}
		}
	case static.read:
		snapshot.Source = EntrypointSourceStaticFile
		for _, name := range slices.Sorted(maps.Keys(static.entrypoints)) {
			info := EntrypointInfo{Name: name}
			for _, ref := range static.entrypoints[name] {
				info.Middlewares = append(info.Middlewares, EntrypointMiddleware{Ref: ref, Status: "unknown"})
			}
			snapshot.Entrypoints = append(snapshot.Entrypoints, info)
		}
	}
	slices.SortFunc(snapshot.Entrypoints, func(a, b EntrypointInfo) int { return strings.Compare(a.Name, b.Name) })

	// A static file found next to the configured path can be an old copy,
	// so it never outweighs Traefik reporting the middleware as working.
	for _, ep := range snapshot.Entrypoints {
		for _, mw := range ep.Middlewares {
			_, provider, _ := strings.Cut(mw.Ref, "@")
			switch {
			case provider == "file" && static.read && !static.fileProvider && mw.Status != "enabled":
				snapshot.Problems = append(snapshot.Problems, EntrypointProblem{
					Code: EntrypointProblemNoFileProvider, Entrypoint: ep.Name, Middleware: mw.Ref,
					Message: fmt.Sprintf("The %s entry point adds %s, but Traefik's static configuration declares no file provider, "+
						"so Traefik cannot find it and turns off every router on %s. Add a file provider that defines the middleware; "+
						"it can hold that middleware alone.", ep.Name, mw.Ref, ep.Name),
				})
			case mw.Status == "missing":
				snapshot.Problems = append(snapshot.Problems, EntrypointProblem{
					Code: EntrypointProblemMissing, Entrypoint: ep.Name, Middleware: mw.Ref,
					Message: fmt.Sprintf("The %s entry point adds %s, which Traefik does not have, so Traefik turns off every router on %s. "+
						"Define the middleware in the provider its name ends with, or take it off the entry point.", ep.Name, mw.Ref, ep.Name),
				})
			case mw.Status == "error":
				snapshot.Problems = append(snapshot.Problems, EntrypointProblem{
					Code: EntrypointProblemError, Entrypoint: ep.Name, Middleware: mw.Ref,
					Message: fmt.Sprintf("The %s entry point adds %s, and Traefik reports that middleware as not working. "+
						"Check Traefik's log and the middleware's settings, such as the plugin name it uses.", ep.Name, mw.Ref),
				})
			}
		}
	}
	return snapshot
}
