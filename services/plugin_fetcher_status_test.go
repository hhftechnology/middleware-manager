package services

import (
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

func crowdsecMiddleware(name, status string) models.TraefikMiddleware {
	return models.TraefikMiddleware{Name: name, Provider: "file", Type: "crowdsec", Status: status,
		Config: map[string]interface{}{"plugin": map[string]interface{}{"crowdsec": map[string]interface{}{}}}}
}

// TestAPluginNoneOfWhoseMiddlewaresWorksIsNotEnabled covers a plugin
// middleware Traefik could not build: the plugin is not shown as enabled,
// even where the overview lists it as loaded, and its usage still counts.
func TestAPluginNoneOfWhoseMiddlewaresWorksIsNotEnabled(t *testing.T) {
	f := NewPluginFetcher(models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://traefik.example.test"})
	overview := &models.TraefikPluginOverview{}
	overview.Plugins.Enabled = []string{"crowdsec"}

	broken := f.buildPluginResponses([]models.TraefikMiddleware{crowdsecMiddleware("crowdsec@file", "disabled")}, overview)
	if len(broken) != 1 || broken[0].Status != "error" || broken[0].UsageCount != 1 {
		t.Errorf("with its one middleware disabled, crowdsec = %+v, want error with its usage counted", broken)
	}

	one := f.buildPluginResponses([]models.TraefikMiddleware{
		crowdsecMiddleware("crowdsec@file", "disabled"), crowdsecMiddleware("crowdsec@http", "enabled"),
	}, overview)
	if len(one) != 1 || one[0].Status != "enabled" || one[0].UsageCount != 2 {
		t.Errorf("with one middleware working, crowdsec = %+v, want enabled with both counted", one)
	}
}
