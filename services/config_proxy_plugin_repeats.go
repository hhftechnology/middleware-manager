package services

import (
	"fmt"
	"strings"
)

// RepeatedPlugin is the code of a notice that a router runs two or more
// middlewares of the same plugin, such as "crowdsec" from Middleware Manager
// and crowdsec@file. Traefik runs each of them on every request. Both are
// served: two instances can be meant, each with settings of its own.
const RepeatedPlugin = "repeated_plugin"

// pluginInstance is one middleware a router runs that is known to be a
// plugin.
type pluginInstance struct {
	// Ref is the middleware as Traefik resolves it.
	Ref string
	// Key is the plugin key it names, in lower case.
	Key string
	// Plugin is what identifies the plugin: the module the key loads when
	// the static configuration says, otherwise the key.
	Plugin string
	// Entrypoints are the entry points that add it, for one the router
	// inherits; empty for one on the router.
	Entrypoints []string
	// Via names the chains in between, outermost first.
	Via []string
	// SameKindChecked is whether the entry point check compares it with
	// what the entry points add, by kind, and warns when they match: it is
	// assigned here, directly or through a chain made here.
	SameKindChecked bool
}

// pluginWalk lists the plugin middlewares a router runs, following chains
// made here and chains Traefik reported from other providers.
type pluginWalk struct {
	middlewares map[string]interface{}
	snapshot    *EntrypointSnapshot
	out         []pluginInstance
	// seen holds the chains already followed, per kind of path, so a chain
	// that names itself again cannot loop.
	seen map[string]bool
}

// visit follows one reference. entrypoints is set for a middleware an entry
// point adds; checked says the entry point check sees it.
func (w *pluginWalk) visit(ref string, via, entrypoints []string, checked bool) {
	if local, own := strings.CutSuffix(ref, "@http"); own {
		if definition, found := w.middlewares[local].(map[string]interface{}); found {
			if chain, nested := definition["chain"].(map[string]interface{}); nested {
				members, _ := stringList(chain["middlewares"])
				w.follow(ref, members, "http", via, entrypoints, checked)
				return
			}
			if key := pluginKeyOf(definition); key != "" {
				w.add(ref, key, via, entrypoints, checked)
			}
			return
		}
	}
	if members, chain := w.snapshot.ChainOf(ref); chain {
		// The entry point check does not look inside another provider's
		// chain.
		w.follow(ref, members, "", via, entrypoints, false)
		return
	}
	if key := w.snapshot.PluginOf(ref); key != "" {
		w.add(ref, key, via, entrypoints, checked)
	}
}

func (w *pluginWalk) follow(chainRef string, members []string, provider string, via, entrypoints []string, checked bool) {
	mark := fmt.Sprintf("%s %t %t", chainRef, len(entrypoints) > 0, checked)
	if w.seen[mark] {
		return
	}
	w.seen[mark] = true
	inner := append(via[:len(via):len(via)], chainRef)
	for _, member := range members {
		if provider != "" {
			member = QualifyRef(member, provider)
		}
		w.visit(member, inner, entrypoints, checked)
	}
}

func (w *pluginWalk) add(ref, key string, via, entrypoints []string, checked bool) {
	plugin := key
	if module := w.snapshot.ModuleOf(key); module != "" {
		plugin = module
	}
	w.out = append(w.out, pluginInstance{Ref: ref, Key: key, Plugin: plugin, Entrypoints: entrypoints, Via: via, SameKindChecked: checked})
}

// pluginKeyOf returns the plugin key a middleware made here names, in lower
// case, or "" when it is not a plugin.
func pluginKeyOf(definition map[string]interface{}) string {
	if len(definition) != 1 {
		return ""
	}
	plugin, ok := definition["plugin"].(map[string]interface{})
	if !ok || len(plugin) != 1 {
		return ""
	}
	for key := range plugin {
		return strings.ToLower(key)
	}
	return ""
}

// routerPluginInstances lists the plugin middlewares a router runs, in the
// order Traefik runs them: what its entry points add, then its own list.
// assigned holds the references assigned here that the entry point check
// compares by kind; a chain among them is followed by that check too, when it
// is made here.
func routerPluginInstances(middlewares map[string]interface{}, snapshot *EntrypointSnapshot, entrypoints, routerRefs []string,
	assigned map[string]bool) []pluginInstance {
	walk := &pluginWalk{middlewares: middlewares, snapshot: snapshot, seen: map[string]bool{}}
	if len(entrypoints) == 0 {
		entrypoints = snapshot.names()
	}
	addedBy := map[string][]string{}
	var order []string
	for _, name := range entrypoints {
		for _, mw := range snapshot.Middlewares([]string{name}) {
			if _, listed := addedBy[mw.Ref]; !listed {
				order = append(order, mw.Ref)
			}
			addedBy[mw.Ref] = append(addedBy[mw.Ref], strings.TrimSpace(name))
		}
	}
	for _, ref := range order {
		walk.visit(ref, nil, addedBy[ref], false)
	}
	for _, name := range routerRefs {
		ref := QualifyRef(name, "http")
		walk.visit(ref, nil, nil, assigned[ref])
	}
	return walk.out
}

// warnAboutRepeatedPlugins warns once for each plugin a router runs as two or
// more different middlewares, across providers, through chains and with what
// its entry points add. Nothing is left out: the same middleware named twice
// is handled where it always was, and two middlewares of one plugin can be
// meant, with settings of their own. A plugin is told by its key or, when the
// static configuration says, by the module the key loads, never by the
// middleware's name. A repeat the entry point check already reports, a
// middleware assigned here of the same kind as one the entry point adds, gets
// no second notice.
func warnAboutRepeatedPlugins(state *mergeState, resourceID, routerKey string, instances []pluginInstance) {
	type refInfo struct {
		first     pluginInstance
		key       string
		inherited bool
		checked   bool
	}
	groups := map[string][]*refInfo{}
	var plugins []string
	byRef := map[string]map[string]*refInfo{}
	for _, inst := range instances {
		if byRef[inst.Plugin] == nil {
			byRef[inst.Plugin] = map[string]*refInfo{}
			plugins = append(plugins, inst.Plugin)
		}
		info := byRef[inst.Plugin][inst.Ref]
		if info == nil {
			info = &refInfo{first: inst, key: inst.Key}
			byRef[inst.Plugin][inst.Ref] = info
			groups[inst.Plugin] = append(groups[inst.Plugin], info)
		}
		if len(inst.Entrypoints) > 0 {
			info.inherited = true
		} else if inst.SameKindChecked {
			info.checked = true
		}
	}
	for _, plugin := range plugins {
		refs := groups[plugin]
		if len(refs) < 2 {
			continue
		}
		reported := func(a, b *refInfo) bool {
			return a.inherited && b.checked && a.key == b.key
		}
		fresh := false
		for i := range refs {
			for j := i + 1; j < len(refs); j++ {
				if !reported(refs[i], refs[j]) && !reported(refs[j], refs[i]) {
					fresh = true
				}
			}
		}
		if !fresh {
			continue
		}
		names := make([]string, len(refs))
		for i, info := range refs {
			names[i] = describePluginInstance(state, info.first)
		}
		label := "the " + refs[0].key + " plugin"
		if plugin != refs[0].key {
			label += " (" + plugin + ")"
		}
		message := fmt.Sprintf("This router runs %s %s, as %s. Each is a middleware of its own, so each one handles every request. "+
			"Nothing was removed: if they are meant to run together, such as with different settings, leave them; otherwise remove one.",
			label, timesWord(len(refs)), joinNames(names))
		middleware := refs[0].first.Ref
		for _, info := range refs {
			if !info.inherited {
				middleware = info.first.Ref
				break
			}
		}
		state.warn(ProxyWarning{ResourceID: resourceID, Router: routerKey, Middleware: middleware, Code: RepeatedPlugin, Message: message})
	}
}

// describePluginInstance names a middleware for a notice, with where it
// comes from.
func describePluginInstance(state *mergeState, inst pluginInstance) string {
	name := inst.Ref
	if local, own := strings.CutSuffix(inst.Ref, "@http"); own {
		name = state.nameOf(local)
	}
	var notes []string
	if len(inst.Entrypoints) > 0 {
		notes = append(notes, "added by the entry point "+strings.Join(inst.Entrypoints, " and "))
	}
	if len(inst.Via) > 0 {
		via := make([]string, len(inst.Via))
		for i, chain := range inst.Via {
			via[i] = chain
			if local, own := strings.CutSuffix(chain, "@http"); own {
				via[i] = state.nameOf(local)
			}
		}
		notes = append(notes, "through "+strings.Join(via, ", then "))
	}
	if len(notes) == 0 {
		return name
	}
	return name + " (" + strings.Join(notes, ", ") + ")"
}

func timesWord(n int) string {
	switch n {
	case 2:
		return "twice"
	case 3:
		return "three times"
	default:
		return fmt.Sprintf("%d times", n)
	}
}

func joinNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
