package models

import (
	"net/url"
	"strings"
)

// DataSourceType represents the type of data source
type DataSourceType string

const (
	PangolinAPI DataSourceType = "pangolin"
	TraefikAPI  DataSourceType = "traefik"
)

// DataSourceConfig represents configuration for a data source.
//
// This is the stored shape, secrets included, because it is what gets written
// to config.json. It is never what the API returns: see Public.
type DataSourceConfig struct {
	Type          DataSourceType `json:"type"`
	URL           string         `json:"url"`
	SkipTLSVerify bool           `json:"skip_tls_verify,omitempty"`
	BasicAuth     struct {
		Username string `json:"username"`
		Password string `json:"password"`
	} `json:"basic_auth,omitempty"`
	// BearerToken authenticates against an upstream that asks for one.
	// Pangolin requires it on /api/v1/traefik-config whenever its own
	// traefik.config_token is set, and answers 401 without it.
	BearerToken string `json:"bearer_token,omitempty"`
	// ClearBearerToken, sent with an update, removes the saved bearer token;
	// a blank BearerToken otherwise keeps it. It is never saved.
	ClearBearerToken bool `json:"clear_bearer_token,omitempty"`
	// StaticConfigPath names the static configuration file this Traefik
	// loads, inside the folder of Middleware Manager's own Traefik static
	// configuration. Each Traefik loads its plugin build from its own static
	// configuration, so with several Traefik data sources a revocation is
	// confirmed only on those whose file names HHF Technology's build.
	StaticConfigPath string `json:"static_config_path,omitempty"`
}

// RedactedPassword is the value the API used to return in place of a stored
// password. A client that reads a configuration and sends it back unchanged
// returns this string, so an update carrying it is treated as "no new
// password" rather than as a password made of bullets.
const RedactedPassword = "••••••••"

// PublicDataSourceConfig is the shape the API returns: the configuration
// without its secrets, and one flag per secret saying whether one is stored.
//
// The secrets are write-only on purpose. There is no authentication in front
// of this API (see SECURITY.md), so anything it answers with is readable by
// whoever reaches the port, and an upstream credential handed back is a
// credential to that upstream for the taking.
type PublicDataSourceConfig struct {
	Type          DataSourceType `json:"type"`
	URL           string         `json:"url"`
	SkipTLSVerify bool           `json:"skip_tls_verify,omitempty"`
	BasicAuth     struct {
		Username    string `json:"username"`
		PasswordSet bool   `json:"password_set"`
	} `json:"basic_auth"`
	BearerTokenSet   bool   `json:"bearer_token_set"`
	StaticConfigPath string `json:"static_config_path,omitempty"`
}

// Public returns the configuration with its secrets removed.
//
// Credentials written into the URL itself go too: a URL such as
// https://user:pass@pangolin.example.com carries a password in a field the
// API would otherwise echo back in full.
func (dc DataSourceConfig) Public() PublicDataSourceConfig {
	public := PublicDataSourceConfig{
		Type:             dc.Type,
		URL:              RedactURLCredentials(dc.URL),
		SkipTLSVerify:    dc.SkipTLSVerify,
		BearerTokenSet:   dc.BearerToken != "",
		StaticConfigPath: dc.StaticConfigPath,
	}
	public.BasicAuth.Username = dc.BasicAuth.Username
	public.BasicAuth.PasswordSet = dc.BasicAuth.Password != ""
	return public
}

// PublicDataSources returns the public shape of every source in a set.
func PublicDataSources(sources map[string]DataSourceConfig) map[string]PublicDataSourceConfig {
	public := make(map[string]PublicDataSourceConfig, len(sources))
	for name, source := range sources {
		public[name] = source.Public()
	}
	return public
}

// RedactURLCredentials replaces the user information in a URL with a marker,
// so the URL can be shown or logged without handing over the password in it.
//
// A string that does not parse as a URL is returned as a marker rather than as
// itself: it reached here as a credential-bearing field, and guessing which
// part of it is the secret is not something to do in a log line.
func RedactURLCredentials(raw string) string {
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "[unparsable url]"
	}
	if parsed.User == nil {
		return raw
	}
	parsed.User = url.User("[redacted]")
	return parsed.String()
}

// SystemConfig represents the overall system configuration
type SystemConfig struct {
	ActiveDataSource string                      `json:"active_data_source"`
	DataSources      map[string]DataSourceConfig `json:"data_sources"`
}

// TraefikRouter represents a router configuration from Traefik API
type TraefikRouter struct {
	EntryPoints []string         `json:"entryPoints"`
	Middlewares []string         `json:"middlewares"`
	Service     string           `json:"service"`
	Rule        string           `json:"rule"`
	Priority    int              `json:"priority"`
	TLS         TraefikTLSConfig `json:"tls"`
	Status      string           `json:"status"`
	Name        string           `json:"name"`
	Provider    string           `json:"provider"`
}

// TraefikTLSConfig represents TLS configuration in Traefik
type TraefikTLSConfig struct {
	CertResolver string             `json:"certResolver"`
	Domains      []TraefikTLSDomain `json:"domains"`
}

// TraefikTLSDomain represents a domain in Traefik TLS configuration
type TraefikTLSDomain struct {
	Main string   `json:"main"`
	Sans []string `json:"sans"`
}

// TraefikMiddleware represents a middleware from Traefik API or Pangolin config
type TraefikMiddleware struct {
	Name     string                 `json:"name"`
	Type     string                 `json:"type,omitempty"`
	Provider string                 `json:"provider,omitempty"`
	Status   string                 `json:"status,omitempty"`
	Config   map[string]interface{} `json:"config,omitempty"`
	// IsPlugin is whether Traefik's API reported plugin settings for it.
	// Traefik names a plugin middleware's type after the plugin's key, which
	// can match a built-in's, such as "headers". The settings themselves are
	// not kept, as they can hold credentials, and the flag is never sent.
	IsPlugin bool `json:"-"`
	// ChainMembers are the members of a chain middleware, as Traefik's API
	// reports them, so a chain from another provider can be followed. Never
	// sent.
	ChainMembers []string `json:"-"`
}

// ResourceCollection represents a collection of resources
type ResourceCollection struct {
	Resources []Resource `json:"resources"`
}

// JoinTLSDomains extracts TLS domains into a comma-separated string
func JoinTLSDomains(domains []TraefikTLSDomain) string {
	var result []string
	for _, domain := range domains {
		// Add the main domain if not empty
		if domain.Main != "" {
			result = append(result, domain.Main)
		}

		// Add all the SANs (Subject Alternative Names) from the domain
		if len(domain.Sans) > 0 {
			result = append(result, domain.Sans...)
		}
	}
	return strings.Join(result, ",")
}

// Resource extends the existing resource model with source type
// type Resource struct {
//     ID             string    `json:"id"`
//     Host           string    `json:"host"`
//     ServiceID      string    `json:"service_id"`
//     OrgID          string    `json:"org_id"`
//     SiteID         string    `json:"site_id"`
//     Status         string    `json:"status"`
//     SourceType     string    `json:"source_type"`
//     Entrypoints    string    `json:"entrypoints"`
//     TLSDomains     string    `json:"tls_domains"`
//     TCPEnabled     bool      `json:"tcp_enabled"`
//     TCPEntrypoints string    `json:"tcp_entrypoints"`
//     TCPSNIRule     string    `json:"tcp_sni_rule"`
//     CustomHeaders  string    `json:"custom_headers"`
//     RouterPriority int       `json:"router_priority"`
//     CreatedAt      time.Time `json:"created_at"`
//     UpdatedAt      time.Time `json:"updated_at"`
//     Middlewares    string    `json:"middlewares,omitempty"`
// }
