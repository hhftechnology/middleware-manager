package handlers

import (
	"errors"
	"strings"
)

// SecretKept stands in for a saved secret in every middleware the API
// returns. Sending it back unchanged keeps the saved value; any other value
// replaces it. The real value only leaves through the Traefik provider
// endpoint, which Traefik needs it for.
const SecretKept = "(saved and hidden)"

// secretSuffixes name the settings whose values are secrets, matched against
// the end of the setting name, lowercased and without dashes or underscores:
// crowdsecLapiKey, captchaSecretKey, redisCachePassword, X-Api-Key,
// X-Auth-Token and the like. A name only has to end with one of these;
// captchaSiteKey, which is public, does not.
var secretSuffixes = []string{"password", "secret", "secretkey", "apikey", "lapikey", "token", "privatekey", "bouncerkey"}

// secretHeaders are request and response headers that carry a credential
// whatever their value looks like.
var secretHeaders = map[string]bool{"authorization": true, "proxyauthorization": true, "cookie": true, "setcookie": true}

// headerMaps hold header names and values, so a header name ending in "auth"
// counts as a credential there too.
var headerMaps = map[string]bool{"customrequestheaders": true, "customresponseheaders": true}

// userLists hold "name:hash" entries, of basicAuth and digestAuth. The name
// stays visible; the hash is a secret.
var userLists = map[string]bool{"basicauth": true, "digestauth": true}

// errSecretNotSaved is returned when a request keeps a secret that was never
// saved, so there is nothing to keep.
var errSecretNotSaved = errors.New("a setting keeps a saved secret, but no value is saved for it; type the value")

func normalizeName(name string) string {
	return strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(name))
}

// isSecretSetting reports whether the string at the end of path is a secret.
// path is the chain of keys from the top of the configuration.
func isSecretSetting(path []string) bool {
	if len(path) == 0 {
		return false
	}
	name := normalizeName(path[len(path)-1])
	for _, s := range secretSuffixes {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	if len(path) < 2 || !headerMaps[normalizeName(path[len(path)-2])] {
		return false
	}
	return secretHeaders[name] || strings.HasSuffix(name, "auth")
}

// isUserList reports whether path ends at the users list of basicAuth or
// digestAuth.
func isUserList(path []string) bool {
	n := len(path)
	return n >= 2 && path[n-1] == "users" && userLists[normalizeName(path[n-2])]
}

// splitUser splits a basicAuth or digestAuth entry into what stays visible
// (the name, and the realm for digestAuth, with the colon) and the hash.
func splitUser(entry string) (visible, hash string) {
	i := strings.LastIndex(entry, ":")
	if i < 0 {
		return "", entry
	}
	return entry[:i+1], entry[i+1:]
}

// hideSecrets returns a copy of config with every non-empty secret string
// replaced by SecretKept, and the hash of every basicAuth and digestAuth user
// replaced the same way. config itself is left as it is.
func hideSecrets(config map[string]interface{}) map[string]interface{} {
	hidden, _ := hideValue(nil, config).(map[string]interface{})
	return hidden
}

func hideValue(path []string, v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, child := range t {
			out[k] = hideValue(append(path[:len(path):len(path)], k), child)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(t))
		users := isUserList(path)
		for i, child := range t {
			if s, ok := child.(string); ok && users && s != "" {
				visible, _ := splitUser(s)
				out[i] = visible + SecretKept
				continue
			}
			out[i] = hideValue(path, child)
		}
		return out
	case string:
		if t != "" && isSecretSetting(path) {
			return SecretKept
		}
		return t
	default:
		return v
	}
}

// keepSecrets puts the saved value back wherever incoming holds SecretKept at
// the same place as saved. A basicAuth or digestAuth user whose hash is
// SecretKept gets the saved hash of the user with the same name, wherever it
// stands in the list. It changes incoming in place and fails when a SecretKept
// has no saved value under it.
func keepSecrets(incoming, saved map[string]interface{}) error {
	_, err := keepValue(nil, incoming, saved)
	return err
}

func keepValue(path []string, in, saved interface{}) (interface{}, error) {
	switch t := in.(type) {
	case map[string]interface{}:
		savedMap, _ := saved.(map[string]interface{})
		for k, child := range t {
			kept, err := keepValue(append(path[:len(path):len(path)], k), child, savedMap[k])
			if err != nil {
				return nil, err
			}
			t[k] = kept
		}
		return t, nil
	case []interface{}:
		savedList, _ := saved.([]interface{})
		if isUserList(path) {
			return keepUsers(t, savedList)
		}
		for i, child := range t {
			var savedChild interface{}
			if i < len(savedList) {
				savedChild = savedList[i]
			}
			kept, err := keepValue(path, child, savedChild)
			if err != nil {
				return nil, err
			}
			t[i] = kept
		}
		return t, nil
	case string:
		if t != SecretKept {
			return t, nil
		}
		if s, ok := saved.(string); ok && s != "" && s != SecretKept {
			return s, nil
		}
		return nil, errSecretNotSaved
	default:
		return in, nil
	}
}

// keepUsers restores the hash of each user entry sent with SecretKept from
// the saved entry with the same name.
func keepUsers(in, saved []interface{}) (interface{}, error) {
	for i, child := range in {
		s, ok := child.(string)
		if !ok || !strings.HasSuffix(s, SecretKept) {
			continue
		}
		visible := strings.TrimSuffix(s, SecretKept)
		found := false
		for _, old := range saved {
			o, ok := old.(string)
			if !ok {
				continue
			}
			if v, hash := splitUser(o); v == visible && hash != "" && hash != SecretKept {
				in[i] = o
				found = true
				break
			}
		}
		if !found {
			return nil, errSecretNotSaved
		}
	}
	return in, nil
}
