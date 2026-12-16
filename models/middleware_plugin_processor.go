package models

import (
	"strings"
)

// PluginProcessor handles plugin middleware specific processing
type PluginProcessor struct{}

// Process implements special handling for plugin middleware
func (p *PluginProcessor) Process(config map[string]interface{}) map[string]interface{} {
	// Process plugins (including CrowdSec)
	for _, pluginCfg := range config {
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

			// Process remaining fields with general processor
			preserveTraefikValues(pluginConfig)
		}
	}

	// Process the entire config with general processor
	return preserveTraefikValues(config).(map[string]interface{})
}

// preserveTraefikValues ensures all values in Traefik configurations are properly handled
// This handles special cases in different middleware types and ensures precise value preservation
func preserveTraefikValues(data interface{}) interface{} {
	if data == nil {
		return nil
	}

	switch v := data.(type) {
	case map[string]interface{}:
		// Process each key-value pair in the map
		for key, val := range v {
			// Process values based on key names that might need special handling
			switch {
			// URL or path related fields
			case key == "path" || key == "url" || key == "address" || strings.HasSuffix(key, "Path"):
				// Ensure path strings keep their exact format
				if strVal, ok := val.(string); ok && strVal != "" {
					// Keep exact string formatting
					v[key] = strVal
				} else {
					v[key] = preserveTraefikValues(val)
				}

			// Regex and replacement patterns
			case key == "regex" || key == "replacement" || strings.HasSuffix(key, "Regex"):
				// Ensure regex patterns are preserved exactly
				if strVal, ok := val.(string); ok && strVal != "" {
					// Keep exact string formatting with special characters
					v[key] = strVal
				} else {
					v[key] = preserveTraefikValues(val)
				}

			// API keys and security tokens
			case key == "key" || key == "token" || key == "secret" ||
				strings.Contains(key, "Key") || strings.Contains(key, "Token") ||
				strings.Contains(key, "Secret") || strings.Contains(key, "Password"):
				// Ensure API keys and tokens are preserved exactly
				if strVal, ok := val.(string); ok {
					// Always preserve keys/tokens exactly as-is, even if empty
					v[key] = strVal
				} else {
					v[key] = preserveTraefikValues(val)
				}

			// Empty header values (common in security headers middleware)
			case key == "Server" || key == "X-Powered-By" || strings.HasPrefix(key, "X-"):
				// Empty string values are often used to remove headers
				if strVal, ok := val.(string); ok {
					// Preserve empty strings exactly
					v[key] = strVal
				} else {
					v[key] = preserveTraefikValues(val)
				}

			// IP addresses and networks
			case key == "ip" || key == "clientIP" || strings.Contains(key, "IP") ||
				key == "sourceRange" || key == "excludedIPs":
				// IP addresses often need exact formatting
				v[key] = preserveTraefikValues(val)

			// Boolean flags that control behavior
			case strings.HasPrefix(key, "is") || strings.HasPrefix(key, "has") ||
				strings.HasPrefix(key, "enable") || strings.HasSuffix(key, "enabled") ||
				strings.HasSuffix(key, "Enabled") || key == "permanent" || key == "forceSlash":
				// Ensure boolean values are preserved as actual booleans
				if boolVal, ok := val.(bool); ok {
					v[key] = boolVal
				} else if strVal, ok := val.(string); ok {
					// Convert string "true"/"false" to actual boolean if needed
					switch strVal {
					case "true":
						v[key] = true
					case "false":
						v[key] = false
					default:
						v[key] = strVal // Keep as is if not a boolean string
					}
				} else {
					v[key] = preserveTraefikValues(val)
				}

			// Integer values like timeouts, ports, limits
			case key == "amount" || key == "burst" || key == "port" ||
				strings.HasSuffix(key, "Seconds") || strings.HasSuffix(key, "Limit") ||
				strings.HasSuffix(key, "Timeout") || strings.HasSuffix(key, "Size") ||
				key == "depth" || key == "priority" || key == "statusCode" ||
				key == "attempts" || key == "responseCode":
				// Handle float64 to int conversion for whole numbers, common in JSON unmarshaling
				if f, ok := val.(float64); ok && f == float64(int(f)) {
					v[key] = int(f)
				} else {
					v[key] = preserveTraefikValues(val)
				}

			// Default handling for other keys
			default:
				v[key] = preserveTraefikValues(val)
			}
		}
		return v

	case []interface{}:
		// Process each element in the array
		for i, item := range v {
			v[i] = preserveTraefikValues(item)
		}
		return v

	case string, int, float64, bool:
		// Preserve primitive types as they are
		return v

	default:
		// For any other type, return as is
		return v
	}
}
