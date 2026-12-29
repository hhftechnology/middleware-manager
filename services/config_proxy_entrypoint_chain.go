package services

import (
	"fmt"
	"strings"
)

// chainMember is a middleware a chain made here runs, reached through any
// chains made here in between.
type chainMember struct {
	// Ref is the member as Traefik resolves it from this provider.
	Ref string
	// Kind is the member's kind, when it is known.
	Kind string
	// Via names the chains in between, outermost first.
	Via []string
}

// chainMembers lists what a chain made here runs, depth first. A chain made
// here inside it is followed once, so a chain that names itself again cannot
// loop; its members are listed in its place. Nothing is listed for a
// middleware that is not a chain.
func chainMembers(middlewares map[string]interface{}, snapshot *EntrypointSnapshot, name string) []chainMember {
	var out []chainMember
	seen := map[string]bool{name: true}
	var walk func(current string, via []string)
	walk = func(current string, via []string) {
		definition, _ := middlewares[current].(map[string]interface{})
		chain, _ := definition["chain"].(map[string]interface{})
		members, _ := stringList(chain["middlewares"])
		for _, member := range members {
			ref := QualifyRef(member, "http")
			local, own := strings.CutSuffix(ref, "@http")
			if own {
				if def, found := middlewares[local].(map[string]interface{}); found {
					if _, nested := def["chain"]; nested {
						if !seen[local] {
							seen[local] = true
							walk(local, append(via[:len(via):len(via)], local))
						}
						continue
					}
					out = append(out, chainMember{Ref: ref, Kind: MiddlewareKind(def), Via: via})
					continue
				}
			}
			out = append(out, chainMember{Ref: ref, Kind: snapshot.KindOf(ref), Via: via})
		}
	}
	walk(name, nil)
	return out
}

// warnAboutEntrypointMiddlewaresInChain warns once for each middleware the
// router's entry point adds that the chain runs again, or that the chain
// runs one of the same kind as. The chain is shared with other routers, so it
// is served whole: leaving a member out would change it everywhere.
// confirmed reports whether Traefik confirmed that every entry point of the
// router adds a middleware; otherwise the warning says it may run twice.
func warnAboutEntrypointMiddlewaresInChain(state *mergeState, resourceID, routerKey, chainRef string,
	members []chainMember, added []EntrypointMiddleware, confirmed func(ref string) bool) {
	warned := map[string]bool{}
	for _, mw := range added {
		for _, member := range members {
			code := ""
			switch {
			case member.Ref == mw.Ref:
				code = EntrypointInChain
			case member.Kind != "" && member.Kind == mw.Kind:
				code = EntrypointSameKind
			default:
				continue
			}
			if warned[code+" "+mw.Ref] {
				continue
			}
			warned[code+" "+mw.Ref] = true
			through := ""
			if len(member.Via) > 0 {
				via := make([]string, len(member.Via))
				for i, name := range member.Via {
					via[i] = state.nameOf(name)
				}
				through = " (through " + strings.Join(via, ", then ") + ")"
			}
			chain, name := state.nameOf(strings.TrimSuffix(chainRef, "@http")), member.Ref
			if local, own := strings.CutSuffix(member.Ref, "@http"); own {
				name = state.nameOf(local)
			}
			var message string
			switch {
			case code == EntrypointSameKind && confirmed(mw.Ref):
				message = fmt.Sprintf("The entry point already adds %s, and the chain %s runs %s, of the same kind%s, so both run on this router. "+
					"Remove one unless running both is what you want.", mw.Ref, chain, name, through)
			case code == EntrypointSameKind:
				message = fmt.Sprintf("An entry point of this router is said to add %s, and the chain %s runs %s, of the same kind%s. "+
					"Traefik has not confirmed just now that the entry point adds it and that it works; if it does, both may run on this router.",
					mw.Ref, chain, name, through)
			case confirmed(mw.Ref):
				message = fmt.Sprintf("The entry point already adds %s, and the chain %s runs it too%s, so it runs twice on this router. "+
					"Take %s out of the chain, or leave the chain off routers on this entry point.", mw.Ref, chain, through, mw.Ref)
			default:
				message = fmt.Sprintf("An entry point of this router is said to add %s, and the chain %s runs it too%s. "+
					"Traefik has not confirmed just now that the entry point adds it and that it works; if it does, it may run twice on this router.",
					mw.Ref, chain, through)
			}
			state.warn(ProxyWarning{ResourceID: resourceID, Router: routerKey, Middleware: chainRef, Code: code, Message: message})
		}
	}
}
