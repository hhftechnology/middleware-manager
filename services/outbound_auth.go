package services

import (
	"net/http"

	"github.com/hhftechnology/middleware-manager/models"
)

// applyDataSourceCredentials puts the credentials a data source is configured
// with on an outbound request.
//
// Every call to an upstream goes through this one function, so a credential
// added to the configuration reaches the config proxy, the watchers' fetchers
// and the connection test alike. A bearer token wins over basic auth where
// both are set, because one Authorization header can carry only one of them
// and a token is the more specific thing to have configured.
func applyDataSourceCredentials(req *http.Request, config models.DataSourceConfig) {
	switch {
	case config.BearerToken != "":
		req.Header.Set("Authorization", "Bearer "+config.BearerToken)
	case config.BasicAuth.Username != "":
		req.SetBasicAuth(config.BasicAuth.Username, config.BasicAuth.Password)
	}
}
