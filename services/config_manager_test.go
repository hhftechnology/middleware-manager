package services

import (
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

func TestConfigManagerEnsureDefaults(t *testing.T) {
	cm := newTestConfigManager(t)

	if err := cm.EnsureDefaultDataSources("http://pangolin.local", "http://traefik.local"); err != nil {
		t.Fatalf("ensure defaults failed: %v", err)
	}

	sources := cm.GetDataSources()
	if len(sources) < 2 {
		t.Fatalf("expected default data sources to be present, got %d", len(sources))
	}

	if ds := cm.GetActiveSourceName(); ds != "pangolin" {
		t.Fatalf("expected pangolin to remain active, got %s", ds)
	}

	pangolin := sources["pangolin"]
	if pangolin.Type != models.PangolinAPI {
		t.Fatalf("expected pangolin type set, got %s", pangolin.Type)
	}
}

func TestConfigManagerSetActiveDataSource(t *testing.T) {
	cm := newTestConfigManager(t)
	if err := cm.SetActiveDataSource("traefik"); err != nil {
		t.Fatalf("set active failed: %v", err)
	}
	if cm.GetActiveSourceName() != "traefik" {
		t.Fatalf("expected active source to update to traefik")
	}

	if err := cm.SetActiveDataSource("unknown"); err == nil {
		t.Fatalf("expected error for unknown data source")
	}
}

// TestConfigManagerApplyActiveDataSourceOverride covers the ACTIVE_DATA_SOURCE
// override. The empty case is the one that matters most: it is what every
// deployment that does not set the variable gets, and it must leave the choice
// persisted in config.json alone.
func TestConfigManagerApplyActiveDataSourceOverride(t *testing.T) {
	tests := []struct {
		name       string
		start      string
		override   string
		wantActive string
		wantErr    bool
	}{
		{name: "empty override keeps the persisted source", start: "traefik", override: "", wantActive: "traefik"},
		{name: "override switches the source", start: "pangolin", override: "traefik", wantActive: "traefik"},
		{name: "override matching the persisted source is a no-op", start: "traefik", override: "traefik", wantActive: "traefik"},
		{name: "unknown source is refused", start: "pangolin", override: "nope", wantActive: "pangolin", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cm := newTestConfigManager(t)
			if err := cm.SetActiveDataSource(tt.start); err != nil {
				t.Fatalf("SetActiveDataSource(%q) error = %v", tt.start, err)
			}

			err := cm.ApplyActiveDataSourceOverride(tt.override)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ApplyActiveDataSourceOverride(%q) error = %v, wantErr = %v", tt.override, err, tt.wantErr)
			}
			if got := cm.GetActiveSourceName(); got != tt.wantActive {
				t.Errorf("GetActiveSourceName() = %q, want %q", got, tt.wantActive)
			}
		})
	}
}
