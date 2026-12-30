package services

// dropEmptyPluginValues removes, at every depth of a plugin configuration,
// each key whose value is null, an empty object or an empty list.
//
// Traefik's HTTP and file providers decode their configuration through
// paerser, which reads an empty object or list as an empty string. A plugin
// field that wants an object then gets "", and Traefik refuses the plugin's
// whole configuration ("'ExternalData' expected a map, got 'string'"), which
// disables every router that uses the middleware. A key left out decodes to
// the field's zero value instead, which is what an empty object meant.
//
// Items of a list are never removed, even when they end up empty: taking a
// rule out of a list would change which requests the rules let through. An
// empty item stays as it is and Traefik refuses it, which keeps the route
// closed rather than open.
func dropEmptyPluginValues(config map[string]interface{}) {
	for key, value := range config {
		if pruneValue(value) {
			delete(config, key)
		}
	}
}

// pruneValue drops the empty keys inside value and reports whether value
// itself is empty, so the key that holds it should go too.
func pruneValue(value interface{}) bool {
	switch v := value.(type) {
	case nil:
		return true
	case map[string]interface{}:
		dropEmptyPluginValues(v)
		return len(v) == 0
	case map[string]string:
		return len(v) == 0
	case []interface{}:
		for _, item := range v {
			if inner, ok := item.(map[string]interface{}); ok {
				dropEmptyPluginValues(inner)
			}
		}
		return len(v) == 0
	case []string:
		return len(v) == 0
	}
	return false
}
