package tools

import (
	"context"
	"testing"
	"time"
)

func TestZabbixTool_Name(t *testing.T) {
	tool := NewZabbixTool(nil)
	if got := tool.Name(); got != "get_zabbix_alerts" {
		t.Errorf("Name() = %q, want %q", got, "get_zabbix_alerts")
	}
}

func TestZabbixTool_GetInputSchema(t *testing.T) {
	tool := NewZabbixTool(nil)
	schema := tool.GetInputSchema()

	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("properties not found in schema")
	}

	for _, field := range []string{"min_severity", "host_group", "limit"} {
		if _, exists := props[field]; !exists {
			t.Errorf("field %q missing from schema properties", field)
		}
	}
}

func TestZabbixTool_Execute_MissingConfig(t *testing.T) {
	auth := &testAuthenticator{authorized: true, configJSON: `{"zabbix_url":"","auth_token":""}`}
	tool := NewZabbixTool(auth)

	_, err := tool.Execute(testContextWithAPIKey(context.Background()), map[string]any{})
	if err == nil {
		t.Error("expected error for empty zabbix_url")
	}
}

func TestZabbixTool_Description_Quality(t *testing.T) {
	tool := NewZabbixTool(nil)
	desc := tool.Description()
	if len(desc) < 50 {
		t.Error("description too short to guide LLM")
	}
}

func TestZabbixTool_SeverityMaps(t *testing.T) {
	expectedSeverities := []string{"0", "1", "2", "3", "4", "5"}
	for _, sev := range expectedSeverities {
		if _, ok := severityNames[sev]; !ok {
			t.Errorf("severity %q missing from severityNames", sev)
		}
		if _, ok := severityIcons[sev]; !ok {
			t.Errorf("severity %q missing from severityIcons", sev)
		}
	}
}

func TestParseInt64(t *testing.T) {
	tests := []struct {
		input    string
		expected int64
	}{
		{"1234567890", 1234567890},
		{"0", 0},
		{"", 0},
	}

	for _, tt := range tests {
		got := parseInt64(tt.input)
		if got != tt.expected {
			t.Errorf("parseInt64(%q) = %d, want %d", tt.input, got, tt.expected)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		name     string
		duration time.Duration
		expected string
	}{
		{"seconds", 30 * time.Second, "30s"},
		{"minutes", 5 * time.Minute, "5m"},
		{"hours", 2*time.Hour + 15*time.Minute, "2h15m"},
		{"days", 25 * time.Hour, "1d1h"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatDuration(tt.duration)
			if got != tt.expected {
				t.Errorf("formatDuration(%v) = %q, want %q", tt.duration, got, tt.expected)
			}
		})
	}
}
