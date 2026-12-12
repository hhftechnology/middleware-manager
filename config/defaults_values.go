package config

import (
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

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
				// Ensure numeric values are preserved as numbers
				switch numVal := val.(type) {
				case int:
					v[key] = numVal
				case float64:
					// Keep as float if it has decimal part, otherwise convert to int
					if numVal == float64(int(numVal)) {
						v[key] = int(numVal)
					} else {
						v[key] = numVal
					}
				case string:
					// Try to convert string to number if it looks like one
					if i, err := strconv.Atoi(numVal); err == nil {
						v[key] = i
					} else if f, err := strconv.ParseFloat(numVal, 64); err == nil {
						v[key] = f
					} else {
						v[key] = numVal // Keep as string if not numeric
					}
				default:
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

	case string:
		// Preserve all string values exactly as they are
		return v

	case int, float64, bool:
		// Preserve primitive types as they are
		return v

	default:
		// For any other type, return as is
		return v
	}
}

// preserveStringsInYamlNode ensures that string values, especially empty strings,
// are preserved correctly in the YAML node structure before marshaling
func preserveStringsInYamlNode(node *yaml.Node) {
	if node == nil {
		return
	}

	// Process node based on its kind
	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		// Process all content/items
		for i := range node.Content {
			preserveStringsInYamlNode(node.Content[i])
		}

	case yaml.MappingNode:
		// Process all key-value pairs
		for i := 0; i < len(node.Content); i += 2 {
			// Get key and value
			keyNode := node.Content[i]
			valueNode := node.Content[i+1]

			// Process based on key content
			if keyNode.Value == "Server" || keyNode.Value == "X-Powered-By" ||
				strings.HasPrefix(keyNode.Value, "X-") {
				// These are likely header fields where empty strings are important
				if valueNode.Kind == yaml.ScalarNode && valueNode.Value == "" {
					// Ensure empty strings are properly encoded
					valueNode.Style = yaml.DoubleQuotedStyle
				}
			}

			// Special handling for known fields that need exact string preservation
			if containsSpecialField(keyNode.Value) && valueNode.Kind == yaml.ScalarNode {
				// Use double quotes for these fields to ensure proper encoding
				valueNode.Style = yaml.DoubleQuotedStyle
			}

			// Continue recursion
			preserveStringsInYamlNode(keyNode)
			preserveStringsInYamlNode(valueNode)
		}

	case yaml.ScalarNode:
		// For scalar nodes (including strings), ensure empty strings are properly quoted
		if node.Value == "" {
			node.Style = yaml.DoubleQuotedStyle
		}
	}
}

// containsSpecialField checks if a field name is one that needs special handling
// for correct string value preservation
func containsSpecialField(fieldName string) bool {
	specialFields := []string{
		"key", "token", "secret", "apiKey", "Key", "Token", "Secret", "Password",
		"regex", "replacement", "Regex", "path", "scheme", "url", "address", "Path",
		"prefix", "prefixes", "expression", "rule",
	}

	for _, field := range specialFields {
		if strings.Contains(fieldName, field) {
			return true
		}
	}

	return false
}
