package services

import (
	"slices"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// TestMergeRuntimeUsage checks what Pangolin serves and what Traefik runs
// are put together by name, each middleware once.
func TestMergeRuntimeUsage(t *testing.T) {
	served := []models.PluginResponse{
		{Name: "crowdsec", Status: "referenced", UsedBy: []string{"crowdsec"}, UsageCount: 1},
		{Name: "badger", Status: "referenced", UsedBy: []string{"badger"}, UsageCount: 1},
	}
	running := []models.PluginResponse{
		{Name: "crowdsec", Status: "enabled", Version: "v1.4.4", UsedBy: []string{"crowdsec@http", "crowdsec@file"}, UsageCount: 2},
		{Name: "geoblock", Status: "enabled", UsedBy: nil},
	}
	got := mergeRuntimeUsage(served, running)
	byName := map[string]models.PluginResponse{}
	for _, plugin := range got {
		byName[plugin.Name] = plugin
	}
	if len(got) != 3 {
		t.Fatalf("merged %d plugins, want 3: %+v", len(got), got)
	}
	if c := byName["crowdsec"]; c.UsageCount != 2 || !slices.Equal(c.UsedBy, []string{"crowdsec@file", "crowdsec@http"}) || c.Status != "enabled" || c.Version != "v1.4.4" {
		t.Errorf("crowdsec = %+v, want each middleware once, enabled", c)
	}
	if b := byName["badger"]; b.UsageCount != 1 || !slices.Equal(b.UsedBy, []string{"badger@http"}) || b.Status != "referenced" {
		t.Errorf("badger = %+v, want Pangolin's middleware as Traefik names it, status kept", b)
	}
	if g := byName["geoblock"]; g.UsageCount != 0 || g.UsedBy == nil {
		t.Errorf("geoblock = %+v, want listed with no usage", g)
	}
	if served[0].UsedBy[0] != "crowdsec" {
		t.Errorf("the served list was changed: %v", served[0].UsedBy)
	}
}
