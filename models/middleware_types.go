package models

// MiddlewareProcessor interface for type-specific processing
type MiddlewareProcessor interface {
	Process(config map[string]interface{}) map[string]interface{}
}
type BufferingProcessor struct{}

// Process implements special handling for buffering middleware
func (p *BufferingProcessor) Process(config map[string]interface{}) map[string]interface{} {
	// Convert byte size fields from float64 to int
	byteFields := []string{
		"maxRequestBodyBytes",
		"memRequestBodyBytes",
		"maxResponseBodyBytes",
		"memResponseBodyBytes",
	}

	for _, field := range byteFields {
		if val, ok := config[field].(float64); ok {
			// Convert to int if it's a whole number
			if val == float64(int64(val)) {
				config[field] = int64(val)
			} else {
				config[field] = val
			}
		}
	}

	// Process other buffering configuration values with general processor
	return preserveTraefikValues(config).(map[string]interface{})
}

// Registry of middleware processors
var middlewareProcessors = map[string]MiddlewareProcessor{
	"headers":          &HeadersProcessor{},
	"basicAuth":        &AuthProcessor{},
	"forwardAuth":      &AuthProcessor{},
	"digestAuth":       &AuthProcessor{},
	"redirectRegex":    &PathProcessor{},
	"redirectScheme":   &PathProcessor{},
	"replacePath":      &PathProcessor{},
	"replacePathRegex": &PathProcessor{},
	"stripPrefix":      &PathProcessor{},
	"stripPrefixRegex": &PathProcessor{},
	"chain":            &ChainProcessor{},
	"plugin":           &PluginProcessor{},
	"rateLimit":        &RateLimitProcessor{},
	"inFlightReq":      &RateLimitProcessor{},
	"ipAllowList":      &IPFilterProcessor{},
	"buffering":        &BufferingProcessor{}, // ADD THIS LINE
	// Add more middleware types as needed
}

// GetProcessor returns the appropriate processor for a middleware type
func GetProcessor(middlewareType string) MiddlewareProcessor {
	if processor, exists := middlewareProcessors[middlewareType]; exists {
		return processor
	}
	return &DefaultProcessor{} // Fallback processor
}

// ProcessMiddlewareConfig processes a middleware configuration based on its type
func ProcessMiddlewareConfig(middlewareType string, config map[string]interface{}) map[string]interface{} {
	processor := GetProcessor(middlewareType)
	return processor.Process(config)
}

// DefaultProcessor is the fallback processor for middleware types without a specific processor
type DefaultProcessor struct{}

// Process handles general middleware configuration processing
func (p *DefaultProcessor) Process(config map[string]interface{}) map[string]interface{} {
	return preserveTraefikValues(config).(map[string]interface{})
}

// HeadersProcessor handles headers middleware specific processing
type HeadersProcessor struct{}

// Process implements special handling for headers middleware
func (p *HeadersProcessor) Process(config map[string]interface{}) map[string]interface{} {
	// Special handling for response headers which might contain empty strings
	if customResponseHeaders, ok := config["customResponseHeaders"].(map[string]interface{}); ok {
		for key, value := range customResponseHeaders {
			// Ensure empty strings are preserved exactly
			if strValue, ok := value.(string); ok {
				customResponseHeaders[key] = strValue
			}
		}
	}

	// Special handling for request headers which might contain empty strings
	if customRequestHeaders, ok := config["customRequestHeaders"].(map[string]interface{}); ok {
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
		if value, ok := config[field].(string); ok {
			// Preserve string exactly, especially if it contains quotes
			config[field] = value
		}
	}

	// Process other header configuration values with general processor
	return preserveTraefikValues(config).(map[string]interface{})
}

// AuthProcessor handles authentication middlewares specific processing
type AuthProcessor struct{}

// Process implements special handling for authentication middlewares
func (p *AuthProcessor) Process(config map[string]interface{}) map[string]interface{} {
	// ForwardAuth middleware special handling
	if address, ok := config["address"].(string); ok {
		// Preserve address URL exactly
		config["address"] = address
	}

	// Process trust settings
	if trustForward, ok := config["trustForwardHeader"].(bool); ok {
		config["trustForwardHeader"] = trustForward
	}

	// Process headers array
	if headers, ok := config["authResponseHeaders"].([]interface{}); ok {
		for i, header := range headers {
			if headerStr, ok := header.(string); ok {
				headers[i] = headerStr
			}
		}
	}

	// BasicAuth/DigestAuth middleware special handling
	// Preserve exact format of users array
	if users, ok := config["users"].([]interface{}); ok {
		for i, user := range users {
			if userStr, ok := user.(string); ok {
				users[i] = userStr
			}
		}
	}

	// Process other auth configuration values with general processor
	return preserveTraefikValues(config).(map[string]interface{})
}

// PathProcessor handles path manipulation middlewares specific processing
type PathProcessor struct{}

// Process implements special handling for path manipulation middlewares
func (p *PathProcessor) Process(config map[string]interface{}) map[string]interface{} {
	// Special handling for regex patterns - these need exact preservation
	if regex, ok := config["regex"].(string); ok {
		// Preserve regex pattern exactly
		config["regex"] = regex
	} else if regexList, ok := config["regex"].([]interface{}); ok {
		// Handle regex arrays (like in stripPrefixRegex)
		for i, r := range regexList {
			if regexStr, ok := r.(string); ok {
				regexList[i] = regexStr
			}
		}
	}

	// Special handling for replacement patterns
	if replacement, ok := config["replacement"].(string); ok {
		// Preserve replacement pattern exactly
		config["replacement"] = replacement
	}

	// Special handling for path values
	if path, ok := config["path"].(string); ok {
		// Preserve path exactly
		config["path"] = path
	}

	// Special handling for prefixes arrays
	if prefixes, ok := config["prefixes"].([]interface{}); ok {
		for i, prefix := range prefixes {
			if prefixStr, ok := prefix.(string); ok {
				prefixes[i] = prefixStr
			}
		}
	}

	// Special handling for scheme
	if scheme, ok := config["scheme"].(string); ok {
		// Preserve scheme exactly
		config["scheme"] = scheme
	}

	// Process boolean options
	if forceSlash, ok := config["forceSlash"].(bool); ok {
		config["forceSlash"] = forceSlash
	}

	if permanent, ok := config["permanent"].(bool); ok {
		config["permanent"] = permanent
	}

	// Process other path manipulation configuration values with general processor
	return preserveTraefikValues(config).(map[string]interface{})
}

// ChainProcessor handles chain middleware specific processing
type ChainProcessor struct{}

// Process implements special handling for chain middleware.
//
// The references in a chain's middlewares list are resolved before they get
// here: which name Traefik will resolve depends on what the middlewares table
// holds, which this package cannot see. The loop that used to stand here
// assigned each reference to itself.
func (p *ChainProcessor) Process(config map[string]interface{}) map[string]interface{} {
	return preserveTraefikValues(config).(map[string]interface{})
}
