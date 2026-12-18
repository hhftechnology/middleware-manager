package services

import (
	"log/slog"
	"net/http"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

// applyDataSourceCredentials puts the credentials a data source is configured
// with on an outbound request.
//
// Every call to an upstream goes through this one function, so a credential
// added to the configuration reaches the config proxy, the watchers' fetchers
// and the connection test alike. A bearer token wins over basic auth where
// both are set, because one Authorization header can carry only one of them
// and a token is the more specific thing to have configured.
//
// Credentials go only where util.CredentialsSafeOver allows: over plain http
// to a public address they are left off, and the upstream refuses the request
// rather than a password crossing the network in clear text.
func applyDataSourceCredentials(req *http.Request, config models.DataSourceConfig) {
	if config.BearerToken == "" && config.BasicAuth.Username == "" {
		return
	}
	if !util.CredentialsSafeOver(req.URL) {
		slog.Warn("a data source's credentials were not sent, because its address is plain http to a public host; use https", "host", req.URL.Hostname())
		return
	}
	switch {
	case config.BearerToken != "":
		req.Header.Set("Authorization", "Bearer "+config.BearerToken)
	case config.BasicAuth.Username != "":
		req.SetBasicAuth(config.BasicAuth.Username, config.BasicAuth.Password)
	}
}
