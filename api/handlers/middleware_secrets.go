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
// the end of the lowercased setting name: crowdsecLapiKey, captchaSecretKey,
// redisCachePassword, crowdsecCapiPassword and the like. A name only has to
// end with one of these; captchaSiteKey, which is public, does not.
var secretSuffixes = []string{"password", "secret", "secretkey", "apikey", "lapikey", "token", "privatekey", "bouncerkey"}

// errSecretNotSaved is returned when a request keeps a secret that was never
// saved, so there is nothing to keep.
var errSecretNotSaved = errors.New("a setting keeps a saved secret, but no value is saved for it; type the value")

func isSecretSetting(name string) bool {
	lower := strings.ToLower(name)
	for _, s := range secretSuffixes {
		if strings.HasSuffix(lower, s) {
			return true
		}
	}
	return false
}

// hideSecrets returns a copy of config with every non-empty secret string
// replaced by SecretKept. config itself is left as it is.
func hideSecrets(config map[string]interface{}) map[string]interface{} {
	hidden, _ := hideValue("", config).(map[string]interface{})
	return hidden
}

func hideValue(name string, v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, child := range t {
			out[k] = hideValue(k, child)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, child := range t {
			out[i] = hideValue(name, child)
		}
		return out
	case string:
		if t != "" && isSecretSetting(name) {
			return SecretKept
		}
		return t
	default:
		return v
	}
}

// keepSecrets puts the saved value back wherever incoming holds SecretKept at
// the same place as saved. It changes incoming in place and fails when a
// SecretKept has no saved value under it.
func keepSecrets(incoming, saved map[string]interface{}) error {
	_, err := keepValue(incoming, saved)
	return err
}

func keepValue(in, saved interface{}) (interface{}, error) {
	switch t := in.(type) {
	case map[string]interface{}:
		savedMap, _ := saved.(map[string]interface{})
		for k, child := range t {
			kept, err := keepValue(child, savedMap[k])
			if err != nil {
				return nil, err
			}
			t[k] = kept
		}
		return t, nil
	case []interface{}:
		savedList, _ := saved.([]interface{})
		for i, child := range t {
			var savedChild interface{}
			if i < len(savedList) {
				savedChild = savedList[i]
			}
			kept, err := keepValue(child, savedChild)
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
