package handlers

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// policyProblem says, in a sentence shown to the person saving, what is wrong
// with a policy.
type policyProblem string

func (p policyProblem) Error() string { return string(p) }

// The shared API stores JSON text and whole seconds. Zero omits the interval.
func validateMTLSDefaults(input models.MTLSMiddlewareConfig) error {
	if input.RefreshInterval < 0 || int64(input.RefreshInterval) > math.MaxInt64/int64(time.Second) {
		return policyProblem("Use a whole number of seconds between 0 and 9223372036.")
	}
	var rules []any
	if input.Rules != "" && (json.Unmarshal([]byte(input.Rules), &rules) != nil || rules == nil) {
		return policyProblem("The rules must be a JSON list.")
	}
	var headers map[string]any
	if input.RequestHeaders != "" && (json.Unmarshal([]byte(input.RequestHeaders), &headers) != nil || headers == nil) {
		return policyProblem("The request headers must be a JSON object.")
	}
	return validateMTLSPolicy(rules, headers)
}

type mtlsWhitelistInput struct {
	Rules           []any          `json:"rules"`
	RequestHeaders  map[string]any `json:"request_headers"`
	RejectMessage   string         `json:"reject_message"`
	RejectCode      *int           `json:"reject_code"`
	RefreshInterval string         `json:"refresh_interval"`
	ExternalData    map[string]any `json:"external_data"`
}

func (input *mtlsWhitelistInput) validate() error {
	input.RefreshInterval = strings.TrimSpace(input.RefreshInterval)
	if input.RefreshInterval != "" {
		if d, err := time.ParseDuration(input.RefreshInterval); err != nil || d <= 0 {
			return policyProblem("Use a positive refresh interval such as 30s or 5m, or leave it blank.")
		}
	}
	if c := input.RejectCode; c != nil && *c != 0 && (*c < 400 || *c > 599) {
		return policyProblem("Use an HTTP refusal status from 400 to 599 or 0 for the default.")
	}
	if err := validateMTLSPolicy(input.Rules, input.RequestHeaders); err != nil {
		return err
	}
	return validateMTLSExternal(input.ExternalData)
}

func validateMTLSPolicy(rules []any, headers map[string]any) error {
	if err := validateMTLSHeaders(headers, "request"); err != nil {
		return err
	}
	for i, item := range rules {
		rule, _ := item.(map[string]any)
		if err := validateMTLSRule(rule); err != nil {
			return policyProblem(fmt.Sprintf("Rule %d. %v", i+1, err))
		}
	}
	return nil
}

// Match the supported mtlswhitelist v0.5.0 rule types. Never remove a bad
// rule, as that can change the meaning of a group.
func validateMTLSRule(rule map[string]any) error {
	var fields []string
	switch rule["type"] {
	case "allOf", "anyOf", "noneOf":
		fields = []string{"rules"}
		children, _ := rule["rules"].([]any)
		if len(children) == 0 {
			return policyProblem("A group needs at least one rule.")
		}
		if err := validateMTLSPolicy(children, nil); err != nil {
			return err
		}
	case "header":
		fields = []string{"headers"}
		headers, _ := rule["headers"].(map[string]any)
		if len(headers) == 0 {
			return policyProblem("A header rule needs at least one header.")
		}
		if err := validateMTLSHeaders(headers, "rule"); err != nil {
			return err
		}
	case "ipRange":
		fields = []string{"ranges", "trustedProxies", "addInterface"}
		if err := validateMTLSRanges(rule); err != nil {
			return err
		}
	default:
		return policyProblem("Use a header, ipRange, allOf, anyOf or noneOf rule.")
	}
	for key := range rule {
		if key != "type" && !slices.Contains(fields, key) {
			return policyProblem("This rule has an unsupported field.")
		}
	}
	return nil
}

func validateMTLSRanges(rule map[string]any) error {
	add, ok := rule["addInterface"].(bool)
	if !ok && rule["addInterface"] != nil {
		return policyProblem("Use true or false for addInterface.")
	}
	ranges, ok := rule["ranges"].([]any)
	if (!ok && rule["ranges"] != nil) || (!add && len(ranges) == 0) {
		return policyProblem("List at least one CIDR in ranges or enable addInterface.")
	}
	for _, item := range ranges {
		value, _ := item.(string)
		if strings.Contains(value, "[[") {
			if !validMTLSTemplate(value, true) {
				return policyProblem("Check the IP range template.")
			}
			continue
		}
		for cidr := range strings.SplitSeq(value, ",") {
			if _, _, err := net.ParseCIDR(strings.TrimSpace(cidr)); err != nil {
				return policyProblem("Use CIDR notation for IP ranges.")
			}
		}
	}
	proxies, ok := rule["trustedProxies"].([]any)
	if !ok && rule["trustedProxies"] != nil {
		return policyProblem("List trusted proxies as CIDRs.")
	}
	for _, item := range proxies {
		value, _ := item.(string)
		_, subnet, err := net.ParseCIDR(value)
		if err != nil {
			return policyProblem("Use CIDR notation for trusted proxies.")
		}
		if bits, _ := subnet.Mask.Size(); bits == 0 {
			return policyProblem("A trusted proxy range cannot include every address.")
		}
	}
	return nil
}

var mtlsHeaderName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

func validateMTLSHeaders(headers map[string]any, kind string) error {
	for key, raw := range headers {
		value, ok := raw.(string)
		if !ok || !mtlsHeaderName.MatchString(key) || strings.ContainsAny(value, "\r\n\x00") {
			return policyProblem(fmt.Sprintf("Use valid %s header names and text values.", kind))
		}
		if strings.Contains(value, "[[") {
			if !validMTLSTemplate(value, kind != "request") {
				return policyProblem(fmt.Sprintf("Check the %s header template.", kind))
			}
		} else if kind == "rule" {
			if _, err := regexp.Compile(value); err != nil || value == "" {
				return policyProblem("Use a nonempty Go regular expression for each header rule.")
			}
		}
	}
	return nil
}

// Only parse. Files, environment variables and external data belong to
// Traefik, so checking a policy must never resolve templates in this process.
func validMTLSTemplate(value string, policy bool) bool {
	t := template.New("policy").Delims("[[", "]]")
	if policy {
		placeholder := func(string) string { return "" }
		t.Funcs(template.FuncMap{"env": placeholder, "file": placeholder})
	}
	_, err := t.Parse(value)
	return err == nil
}

func validateMTLSExternal(data map[string]any) error {
	for key, value := range data {
		switch key {
		case "url", "caFile", "dataKey":
			if _, ok := value.(string); !ok {
				return policyProblem(fmt.Sprintf("Use text for external data %s.", key))
			}
		case "headers":
			headers, ok := value.(map[string]any)
			if !ok && value != nil {
				return policyProblem("External data headers must be a JSON object.")
			}
			if len(headers) == 0 {
				delete(data, key)
			}
			if err := validateMTLSHeaders(headers, "external"); err != nil {
				return err
			}
		case "skipTlsVerify":
			if value != false {
				return policyProblem("External data requires TLS certificate verification.")
			}
		default:
			return policyProblem("External data contains an unsupported field.")
		}
	}
	if len(data) == 0 {
		return nil
	}
	raw, _ := data["url"].(string)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return policyProblem("Use an HTTPS URL without embedded credentials for external data.")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return policyProblem("Use a valid port in the external data URL.")
		}
	}
	return nil
}
