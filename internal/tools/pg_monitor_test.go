package tools

import (
	"testing"
)

func TestPGMonitorToolName(t *testing.T) {
	tool := NewPGMonitorTool(nil)
	if tool.Name() != "monitor_postgres" {
		t.Errorf("expected 'monitor_postgres', got '%s'", tool.Name())
	}
}

func TestPGMonitorToolDescription(t *testing.T) {
	tool := NewPGMonitorTool(nil)
	desc := tool.Description()
	if desc == "" {
		t.Error("expected non-empty description")
	}
}

func TestPGMonitorToolInputSchema(t *testing.T) {
	tool := NewPGMonitorTool(nil)
	schema := tool.GetInputSchema()

	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("expected properties in schema")
	}

	// Verify "check" field exists with enum
	checkProp, ok := props["check"].(map[string]any)
	if !ok {
		t.Fatal("expected 'check' property in schema")
	}
	enumVal, ok := checkProp["enum"].([]string)
	if !ok {
		t.Fatal("expected enum in check property")
	}
	if len(enumVal) < 12 {
		t.Errorf("expected at least 12 enum values (12 checks + 'all'), got %d", len(enumVal))
	}

	// Verify "database_alias" field exists
	if _, ok := props["database_alias"]; !ok {
		t.Error("expected 'database_alias' property in schema")
	}

	// Verify "output_format" field exists
	if _, ok := props["output_format"]; !ok {
		t.Error("expected 'output_format' property in schema")
	}

	// Verify required fields
	required, ok := schema["required"].([]string)
	if !ok {
		t.Fatal("expected 'required' in schema")
	}
	foundCheck := false
	for _, r := range required {
		if r == "check" {
			foundCheck = true
		}
	}
	if !foundCheck {
		t.Error("expected 'check' in required fields")
	}
}

func TestResolveDatabaseURL_LegacySingle(t *testing.T) {
	config := PGMonitorConfig{
		DatabaseURL: "postgres://user:pass@host/db",
	}

	url, alias, err := resolveDatabaseURL(config, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if url != "postgres://user:pass@host/db" {
		t.Errorf("unexpected url: %s", url)
	}
	if alias != "default" {
		t.Errorf("expected alias 'default', got '%s'", alias)
	}
}

func TestResolveDatabaseURL_MultiWithDefault(t *testing.T) {
	config := PGMonitorConfig{
		Databases: []PGDatabase{
			{Alias: "neon-prod", DatabaseURL: "postgres://neon"},
			{Alias: "supabase-dev", DatabaseURL: "postgres://supabase"},
		},
		DefaultAlias: "supabase-dev",
	}

	url, alias, err := resolveDatabaseURL(config, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if url != "postgres://supabase" {
		t.Errorf("expected supabase URL, got '%s'", url)
	}
	if alias != "supabase-dev" {
		t.Errorf("expected alias 'supabase-dev', got '%s'", alias)
	}
}

func TestResolveDatabaseURL_ExplicitAlias(t *testing.T) {
	config := PGMonitorConfig{
		Databases: []PGDatabase{
			{Alias: "neon-prod", DatabaseURL: "postgres://neon"},
			{Alias: "supabase-dev", DatabaseURL: "postgres://supabase"},
		},
		DefaultAlias: "supabase-dev",
	}

	url, alias, err := resolveDatabaseURL(config, "neon-prod")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if url != "postgres://neon" {
		t.Errorf("expected neon URL, got '%s'", url)
	}
	if alias != "neon-prod" {
		t.Errorf("expected alias 'neon-prod', got '%s'", alias)
	}
}

func TestResolveDatabaseURL_AliasNotFound(t *testing.T) {
	config := PGMonitorConfig{
		Databases: []PGDatabase{
			{Alias: "neon-prod", DatabaseURL: "postgres://neon"},
		},
	}

	_, _, err := resolveDatabaseURL(config, "nonexistent")
	if err == nil {
		t.Error("expected error for nonexistent alias")
	}
}

func TestResolveDatabaseURL_NoDatabases(t *testing.T) {
	config := PGMonitorConfig{}

	_, _, err := resolveDatabaseURL(config, "")
	if err == nil {
		t.Error("expected error when no databases configured")
	}
}

func TestResolveDatabaseURL_NoDefaultUsesFirst(t *testing.T) {
	config := PGMonitorConfig{
		Databases: []PGDatabase{
			{Alias: "first", DatabaseURL: "postgres://first"},
			{Alias: "second", DatabaseURL: "postgres://second"},
		},
	}

	url, alias, err := resolveDatabaseURL(config, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if url != "postgres://first" {
		t.Errorf("expected first URL, got '%s'", url)
	}
	if alias != "first" {
		t.Errorf("expected alias 'first', got '%s'", alias)
	}
}

func TestResolveDatabaseURL_CaseInsensitiveAlias(t *testing.T) {
	config := PGMonitorConfig{
		Databases: []PGDatabase{
			{Alias: "Neon-Prod", DatabaseURL: "postgres://neon"},
		},
	}

	url, _, err := resolveDatabaseURL(config, "neon-prod")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if url != "postgres://neon" {
		t.Errorf("expected neon URL, got '%s'", url)
	}
}
