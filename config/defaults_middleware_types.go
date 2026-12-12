package config

import (
	"fmt"
	"strings"
)

// processHeadersMiddleware handles the headers middleware special processing
func processHeadersMiddleware(config *map[string]interface{}) {
	// Special handling for response headers which might contain empty strings
	if customResponseHeaders, ok := (*config)["customResponseHeaders"].(map[string]interface{}); ok {
		for key, value := range customResponseHeaders {
			// Ensure empty strings are preserved exactly
			if strValue, ok := value.(string); ok {
				customResponseHeaders[key] = strValue
			}
		}
	}

	// Special handling for request headers which might contain empty strings
	if customRequestHeaders, ok := (*config)["customRequestHeaders"].(map[string]interface{}); ok {
		for key, value := range customRequestHeaders {
			// Ensure empty strings are preserved exactly
			if strValue, ok := value.(string); ok {
				customRequestHeaders[key] = strValue
			}
		}
	}

	// Process header fields that are often quoted strings
	specialStringFields := []string{
		"customFrameOptionsValue", "contentSecurityPolicy",
		"referrerPolicy", "permissionsPolicy",
	}

	for _, field := range specialStringFields {
		if value, ok := (*config)[field].(string); ok {
			// Preserve string exactly, especially if it contains quotes
			(*config)[field] = value
		}
	}

	// Process other header configuration values
	*config = preserveTraefikValues(*config).(map[string]interface{})
}

// processChainingMiddleware handles chain middleware special processing
func processChainingMiddleware(config *map[string]interface{}) {
	if middlewares, ok := (*config)["middlewares"].([]interface{}); ok {
		for i, middleware := range middlewares {
			if middlewareStr, ok := middleware.(string); ok {
				// If this is not already a fully qualified middleware reference
				if !strings.Contains(middlewareStr, "@") {
					// Assume it's from our file provider
					middlewares[i] = fmt.Sprintf("%s@file", middlewareStr)
				}
			}
		}
		(*config)["middlewares"] = middlewares
	}

	// Process other chain configuration values
	*config = preserveTraefikValues(*config).(map[string]interface{})
}

// processPathMiddleware handles path manipulation middlewares
func processPathMiddleware(config *map[string]interface{}, middlewareType string) {
	// Special handling for regex patterns - these need exact preservation
	if regex, ok := (*config)["regex"].(string); ok {
		// Preserve regex pattern exactly
		(*config)["regex"] = regex
	} else if regexList, ok := (*config)["regex"].([]interface{}); ok {
		// Handle regex arrays (like in stripPrefixRegex)
		for i, r := range regexList {
			if regexStr, ok := r.(string); ok {
				regexList[i] = regexStr
			}
		}
	}

	// Special handling for replacement patterns
	if replacement, ok := (*config)["replacement"].(string); ok {
		// Preserve replacement pattern exactly
		(*config)["replacement"] = replacement
	}

	// Special handling for path values
	if path, ok := (*config)["path"].(string); ok {
		// Preserve path exactly
		(*config)["path"] = path
	}

	// Special handling for prefixes arrays
	if prefixes, ok := (*config)["prefixes"].([]interface{}); ok {
		for i, prefix := range prefixes {
			if prefixStr, ok := prefix.(string); ok {
				prefixes[i] = prefixStr
			}
		}
	}

	// Special handling for scheme
	if scheme, ok := (*config)["scheme"].(string); ok {
		// Preserve scheme exactly
		(*config)["scheme"] = scheme
	}

	// Process boolean options
	if forceSlash, ok := (*config)["forceSlash"].(bool); ok {
		(*config)["forceSlash"] = forceSlash
	}

	if permanent, ok := (*config)["permanent"].(bool); ok {
		(*config)["permanent"] = permanent
	}

	// Process other path manipulation configuration values
	*config = preserveTraefikValues(*config).(map[string]interface{})
}

// processAuthMiddleware handles authentication middleware special processing
func processAuthMiddleware(config *map[string]interface{}, middlewareType string) {
	// ForwardAuth middleware special handling
	if middlewareType == "forwardAuth" {
		if address, ok := (*config)["address"].(string); ok {
			// Preserve address URL exactly
			(*config)["address"] = address
		}

		// Process trust settings
		if trustForward, ok := (*config)["trustForwardHeader"].(bool); ok {
			(*config)["trustForwardHeader"] = trustForward
		}

		// Process headers array
		if headers, ok := (*config)["authResponseHeaders"].([]interface{}); ok {
			for i, header := range headers {
				if headerStr, ok := header.(string); ok {
					headers[i] = headerStr
				}
			}
		}
	}

	// BasicAuth/DigestAuth middleware special handling
	if middlewareType == "basicAuth" || middlewareType == "digestAuth" {
		// Preserve exact format of users array
		if users, ok := (*config)["users"].([]interface{}); ok {
			for i, user := range users {
				if userStr, ok := user.(string); ok {
					users[i] = userStr
				}
			}
		}
	}

	// Process other auth configuration values
	*config = preserveTraefikValues(*config).(map[string]interface{})
}

// processPluginMiddleware handles plugin middleware special processing
func processPluginMiddleware(config *map[string]interface{}) {
	// Process plugins (including CrowdSec)
	for _, pluginCfg := range *config {
		if pluginConfig, ok := pluginCfg.(map[string]interface{}); ok {
			// Process special fields in plugin configurations

			// Process API keys and secrets - must be preserved exactly
			keyFields := []string{
				"crowdsecLapiKey", "apiKey", "token", "secret", "password",
				"key", "accessKey", "secretKey", "captchaSiteKey", "captchaSecretKey",
			}

			for _, field := range keyFields {
				if val, exists := pluginConfig[field]; exists {
					if strVal, ok := val.(string); ok {
						// Ensure keys are preserved exactly as-is
						pluginConfig[field] = strVal
					}
				}
			}

			// Process boolean options
			boolFields := []string{
				"enabled", "failureBlock", "unreachableBlock", "insecureVerify",
				"allowLocalRequests", "logLocalRequests", "logAllowedRequests",
				"logApiRequests", "silentStartUp", "forceMonthlyUpdate",
				"allowUnknownCountries", "blackListMode", "addCountryHeader",
			}

			for _, field := range boolFields {
				for configKey, val := range pluginConfig {
					if strings.Contains(configKey, field) {
						if boolVal, ok := val.(bool); ok {
							pluginConfig[configKey] = boolVal
						}
					}
				}
			}

			// Process arrays
			arrayFields := []string{
				"forwardedHeadersTrustedIPs", "clientTrustedIPs", "countries",
			}

			for _, field := range arrayFields {
				for configKey, val := range pluginConfig {
					if strings.Contains(configKey, field) {
						if arrayVal, ok := val.([]interface{}); ok {
							for i, item := range arrayVal {
								if strItem, ok := item.(string); ok {
									arrayVal[i] = strItem
								}
							}
						}
					}
				}
			}

			// preserveTraefikValues rewrites the map it is given in place, so
			// the call matters and its return value does not: assigning it to
			// this local changed nothing, and the whole config is processed
			// again below in any case.
			preserveTraefikValues(pluginConfig)
		}
	}

	// Process the entire config
	*config = preserveTraefikValues(*config).(map[string]interface{})
}
