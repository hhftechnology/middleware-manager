package models

// RateLimitProcessor handles rate limiting middlewares specific processing
type RateLimitProcessor struct{}

// Process implements special handling for rate limiting middlewares
func (p *RateLimitProcessor) Process(config map[string]interface{}) map[string]interface{} {
	// Process numeric values
	if average, ok := config["average"].(float64); ok {
		// Convert to int if it's a whole number
		if average == float64(int(average)) {
			config["average"] = int(average)
		} else {
			config["average"] = average
		}
	}

	if burst, ok := config["burst"].(float64); ok {
		// Convert to int if it's a whole number
		if burst == float64(int(burst)) {
			config["burst"] = int(burst)
		} else {
			config["burst"] = burst
		}
	}

	if amount, ok := config["amount"].(float64); ok {
		// Convert to int if it's a whole number
		if amount == float64(int(amount)) {
			config["amount"] = int(amount)
		} else {
			config["amount"] = amount
		}
	}

	// Process sourceCriterion for inFlightReq
	if sourceCriterion, ok := config["sourceCriterion"].(map[string]interface{}); ok {
		// Process IP strategy
		if ipStrategy, ok := sourceCriterion["ipStrategy"].(map[string]interface{}); ok {
			// Process depth
			if depth, ok := ipStrategy["depth"].(float64); ok {
				ipStrategy["depth"] = int(depth)
			}

			// Process excluded IPs
			if excludedIPs, ok := ipStrategy["excludedIPs"].([]interface{}); ok {
				for i, ip := range excludedIPs {
					if ipStr, ok := ip.(string); ok {
						excludedIPs[i] = ipStr
					}
				}
			}
		}

		// Process requestHost boolean
		if requestHost, ok := sourceCriterion["requestHost"].(bool); ok {
			sourceCriterion["requestHost"] = requestHost
		}
	}

	// Process other rate limiting configuration values with general processor
	return preserveTraefikValues(config).(map[string]interface{})
}

// IPFilterProcessor handles IP filtering middlewares specific processing
type IPFilterProcessor struct{}

// Process implements special handling for IP filtering middlewares
func (p *IPFilterProcessor) Process(config map[string]interface{}) map[string]interface{} {
	// Process sourceRange IPs
	if sourceRange, ok := config["sourceRange"].([]interface{}); ok {
		for i, range_ := range sourceRange {
			if rangeStr, ok := range_.(string); ok {
				// Preserve IP CIDR notation exactly
				sourceRange[i] = rangeStr
			}
		}
	}

	// Process other IP filtering configuration values with general processor
	return preserveTraefikValues(config).(map[string]interface{})
}
