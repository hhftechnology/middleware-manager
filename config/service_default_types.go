package config

// processLoadBalancerService handles loadBalancer service special processing
func processLoadBalancerService(config *map[string]interface{}) {
	// Process servers array
	if servers, ok := (*config)["servers"].([]interface{}); ok {
		for i, server := range servers {
			if serverMap, ok := server.(map[string]interface{}); ok {
				// Process URL if present
				if url, ok := serverMap["url"].(string); ok && url != "" {
					serverMap["url"] = url
				}

				// Process address if present
				if address, ok := serverMap["address"].(string); ok && address != "" {
					serverMap["address"] = address
				}

				// Process weight if present
				if weight, ok := serverMap["weight"].(float64); ok {
					if weight == float64(int(weight)) {
						serverMap["weight"] = int(weight)
					}
				}

				// Process tls flag if present
				if tls, ok := serverMap["tls"].(bool); ok {
					serverMap["tls"] = tls
				}

				// Process preservePath if present
				if preservePath, ok := serverMap["preservePath"].(bool); ok {
					serverMap["preservePath"] = preservePath
				}

				servers[i] = serverMap
			}
		}
	}

	// Process healthCheck if present
	if healthCheck, ok := (*config)["healthCheck"].(map[string]interface{}); ok {
		// Process path
		if path, ok := healthCheck["path"].(string); ok && path != "" {
			healthCheck["path"] = path
		}

		// Process interval
		if interval, ok := healthCheck["interval"].(string); ok && interval != "" {
			healthCheck["interval"] = interval
		}

		// Process timeout
		if timeout, ok := healthCheck["timeout"].(string); ok && timeout != "" {
			healthCheck["timeout"] = timeout
		}

		// Process port
		if port, ok := healthCheck["port"].(float64); ok {
			if port == float64(int(port)) {
				healthCheck["port"] = int(port)
			}
		}

		// Process scheme
		if scheme, ok := healthCheck["scheme"].(string); ok && scheme != "" {
			healthCheck["scheme"] = scheme
		}

		// Process headers
		if headers, ok := healthCheck["headers"].(map[string]interface{}); ok {
			for key, value := range headers {
				if strValue, ok := value.(string); ok {
					headers[key] = strValue
				}
			}
		}
	}

	// Process sticky if present
	if sticky, ok := (*config)["sticky"].(map[string]interface{}); ok {
		// Process cookie if present
		if cookie, ok := sticky["cookie"].(map[string]interface{}); ok {
			// Process name
			if name, ok := cookie["name"].(string); ok && name != "" {
				cookie["name"] = name
			}

			// Process secure flag
			if secure, ok := cookie["secure"].(bool); ok {
				cookie["secure"] = secure
			}

			// Process httpOnly flag
			if httpOnly, ok := cookie["httpOnly"].(bool); ok {
				cookie["httpOnly"] = httpOnly
			}
		}
	}

	// Process passHostHeader flag
	if passHostHeader, ok := (*config)["passHostHeader"].(bool); ok {
		(*config)["passHostHeader"] = passHostHeader
	}

	// Process responseForwarding if present
	if responseForwarding, ok := (*config)["responseForwarding"].(map[string]interface{}); ok {
		// Process flushInterval
		if flushInterval, ok := responseForwarding["flushInterval"].(string); ok && flushInterval != "" {
			responseForwarding["flushInterval"] = flushInterval
		}
	}

	// Process other fields
	*config = preserveTraefikValues(*config).(map[string]interface{})
}

// processWeightedService handles weighted service special processing
func processWeightedService(config *map[string]interface{}) {
	// Process services array
	if services, ok := (*config)["services"].([]interface{}); ok {
		for i, service := range services {
			if serviceMap, ok := service.(map[string]interface{}); ok {
				// Process name
				if name, ok := serviceMap["name"].(string); ok && name != "" {
					serviceMap["name"] = name
				}

				// Process weight
				if weight, ok := serviceMap["weight"].(float64); ok {
					if weight == float64(int(weight)) {
						serviceMap["weight"] = int(weight)
					}
				}

				services[i] = serviceMap
			}
		}
	}

	// Process healthCheck if present
	if healthCheck, ok := (*config)["healthCheck"].(map[string]interface{}); ok {
		// Just ensure it's preserved if empty
		(*config)["healthCheck"] = healthCheck
	}

	// Process sticky if present
	if sticky, ok := (*config)["sticky"].(map[string]interface{}); ok {
		// Process cookie if present
		if cookie, ok := sticky["cookie"].(map[string]interface{}); ok {
			// Process name
			if name, ok := cookie["name"].(string); ok && name != "" {
				cookie["name"] = name
			}

			// Process secure flag
			if secure, ok := cookie["secure"].(bool); ok {
				cookie["secure"] = secure
			}

			// Process httpOnly flag
			if httpOnly, ok := cookie["httpOnly"].(bool); ok {
				cookie["httpOnly"] = httpOnly
			}
		}
	}

	// Process other fields
	*config = preserveTraefikValues(*config).(map[string]interface{})
}

// processMirroringService handles mirroring service special processing
func processMirroringService(config *map[string]interface{}) {
	// Process service name
	if service, ok := (*config)["service"].(string); ok && service != "" {
		(*config)["service"] = service
	}

	// Process mirrors array
	if mirrors, ok := (*config)["mirrors"].([]interface{}); ok {
		for i, mirror := range mirrors {
			if mirrorMap, ok := mirror.(map[string]interface{}); ok {
				// Process name
				if name, ok := mirrorMap["name"].(string); ok && name != "" {
					mirrorMap["name"] = name
				}

				// Process percent
				if percent, ok := mirrorMap["percent"].(float64); ok {
					if percent == float64(int(percent)) {
						mirrorMap["percent"] = int(percent)
					}
				}

				mirrors[i] = mirrorMap
			}
		}
	}

	// Process mirrorBody flag
	if mirrorBody, ok := (*config)["mirrorBody"].(bool); ok {
		(*config)["mirrorBody"] = mirrorBody
	}

	// Process maxBodySize
	if maxBodySize, ok := (*config)["maxBodySize"].(float64); ok {
		if maxBodySize == float64(int(maxBodySize)) {
			(*config)["maxBodySize"] = int(maxBodySize)
		}
	}

	// Process healthCheck if present
	if healthCheck, ok := (*config)["healthCheck"].(map[string]interface{}); ok {
		// Just ensure it's preserved if empty
		(*config)["healthCheck"] = healthCheck
	}

	// Process other fields
	*config = preserveTraefikValues(*config).(map[string]interface{})
}

// processFailoverService handles failover service special processing
func processFailoverService(config *map[string]interface{}) {
	// Process service name
	if service, ok := (*config)["service"].(string); ok && service != "" {
		(*config)["service"] = service
	}

	// Process fallback name
	if fallback, ok := (*config)["fallback"].(string); ok && fallback != "" {
		(*config)["fallback"] = fallback
	}

	// Process healthCheck if present
	if healthCheck, ok := (*config)["healthCheck"].(map[string]interface{}); ok {
		// Just ensure it's preserved if empty
		(*config)["healthCheck"] = healthCheck
	}

	// Process other fields
	*config = preserveTraefikValues(*config).(map[string]interface{})
}
