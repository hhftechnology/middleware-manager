package services

import (
	"encoding/json"
)

// detectMiddlewareType determines the middleware type from its config
func detectMiddlewareType(config map[string]interface{}) string {
	// Check for known middleware type keys
	typeKeys := []string{
		"basicAuth", "digestAuth", "forwardAuth",
		"ipAllowList",
		"rateLimit", "headers",
		"stripPrefix", "stripPrefixRegex",
		"addPrefix", "redirectRegex", "redirectScheme",
		"replacePath", "replacePathRegex",
		"chain", "plugin",
		"buffering", "circuitBreaker", "compress",
		"contentType", "errors", "grpcWeb",
		"inFlightReq", "passTLSClientCert", "retry",
	}

	for _, key := range typeKeys {
		if _, exists := config[key]; exists {
			return key
		}
	}

	return "unknown"
}

// convertToLoadBalancer converts interface{} to LoadBalancer struct
func convertToLoadBalancer(data interface{}) *struct {
	Servers []struct {
		URL     string `json:"url,omitempty"`
		Address string `json:"address,omitempty"`
		Weight  *int   `json:"weight,omitempty"`
	} `json:"servers,omitempty"`
	PassHostHeader *bool       `json:"passHostHeader,omitempty"`
	Sticky         interface{} `json:"sticky,omitempty"`
	HealthCheck    interface{} `json:"healthCheck,omitempty"`
} {
	if data == nil {
		return nil
	}

	jsonData, err := json.Marshal(data)
	if err != nil {
		return nil
	}

	var lb struct {
		Servers []struct {
			URL     string `json:"url,omitempty"`
			Address string `json:"address,omitempty"`
			Weight  *int   `json:"weight,omitempty"`
		} `json:"servers,omitempty"`
		PassHostHeader *bool       `json:"passHostHeader,omitempty"`
		Sticky         interface{} `json:"sticky,omitempty"`
		HealthCheck    interface{} `json:"healthCheck,omitempty"`
	}

	if err := json.Unmarshal(jsonData, &lb); err != nil {
		return nil
	}

	return &lb
}

// convertToWeighted converts interface{} to Weighted struct
func convertToWeighted(data interface{}) *struct {
	Services []struct {
		Name   string `json:"name"`
		Weight int    `json:"weight"`
	} `json:"services,omitempty"`
	Sticky      interface{} `json:"sticky,omitempty"`
	HealthCheck interface{} `json:"healthCheck,omitempty"`
} {
	if data == nil {
		return nil
	}

	jsonData, err := json.Marshal(data)
	if err != nil {
		return nil
	}

	var w struct {
		Services []struct {
			Name   string `json:"name"`
			Weight int    `json:"weight"`
		} `json:"services,omitempty"`
		Sticky      interface{} `json:"sticky,omitempty"`
		HealthCheck interface{} `json:"healthCheck,omitempty"`
	}

	if err := json.Unmarshal(jsonData, &w); err != nil {
		return nil
	}

	return &w
}

// convertToMirroring converts interface{} to Mirroring struct
func convertToMirroring(data interface{}) *struct {
	Service string `json:"service"`
	Mirrors []struct {
		Name    string `json:"name"`
		Percent int    `json:"percent"`
	} `json:"mirrors,omitempty"`
	MaxBodySize *int        `json:"maxBodySize,omitempty"`
	MirrorBody  *bool       `json:"mirrorBody,omitempty"`
	HealthCheck interface{} `json:"healthCheck,omitempty"`
} {
	if data == nil {
		return nil
	}

	jsonData, err := json.Marshal(data)
	if err != nil {
		return nil
	}

	var m struct {
		Service string `json:"service"`
		Mirrors []struct {
			Name    string `json:"name"`
			Percent int    `json:"percent"`
		} `json:"mirrors,omitempty"`
		MaxBodySize *int        `json:"maxBodySize,omitempty"`
		MirrorBody  *bool       `json:"mirrorBody,omitempty"`
		HealthCheck interface{} `json:"healthCheck,omitempty"`
	}

	if err := json.Unmarshal(jsonData, &m); err != nil {
		return nil
	}

	return &m
}

// convertToFailover converts interface{} to Failover struct
func convertToFailover(data interface{}) *struct {
	Service     string      `json:"service"`
	Fallback    string      `json:"fallback"`
	HealthCheck interface{} `json:"healthCheck,omitempty"`
} {
	if data == nil {
		return nil
	}

	jsonData, err := json.Marshal(data)
	if err != nil {
		return nil
	}

	var fo struct {
		Service     string      `json:"service"`
		Fallback    string      `json:"fallback"`
		HealthCheck interface{} `json:"healthCheck,omitempty"`
	}

	if err := json.Unmarshal(jsonData, &fo); err != nil {
		return nil
	}

	return &fo
}
