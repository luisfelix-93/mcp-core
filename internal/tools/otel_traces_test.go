package tools

import (
	"context"
	"testing"
)

func TestOTelTracesTool_Name(t *testing.T) {
	tool := NewOTelTracesTool(nil)
	if got := tool.Name(); got != "query_otel_traces" {
		t.Errorf("Name() = %q, want %q", got, "query_otel_traces")
	}
}

func TestOTelTracesTool_GetInputSchema(t *testing.T) {
	tool := NewOTelTracesTool(nil)
	schema := tool.GetInputSchema()

	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("properties not found in schema")
	}

	for _, field := range []string{"service", "operation", "tags", "since_minutes", "limit", "trace_id"} {
		if _, exists := props[field]; !exists {
			t.Errorf("field %q missing from schema properties", field)
		}
	}
}

func TestOTelTracesTool_Execute_MissingServiceAndTraceID(t *testing.T) {
	auth := &testAuthenticator{authorized: true, configJSON: `{"traces_url":"http://localhost:16686","backend":"jaeger"}`}
	tool := NewOTelTracesTool(auth)

	_, err := tool.Execute(testContextWithAPIKey(context.Background()), map[string]any{})
	if err == nil {
		t.Error("expected error when both service and trace_id are missing")
	}
}

func TestOTelTracesTool_Execute_UnsupportedBackend(t *testing.T) {
	auth := &testAuthenticator{authorized: true, configJSON: `{"traces_url":"http://localhost:16686","backend":"zipkin"}`}
	tool := NewOTelTracesTool(auth)

	_, err := tool.Execute(testContextWithAPIKey(context.Background()), map[string]any{
		"service": "test-svc",
	})
	if err == nil {
		t.Error("expected error for unsupported backend 'zipkin'")
	}
}

func TestOTelTracesTool_Execute_EmptyTracesURL(t *testing.T) {
	auth := &testAuthenticator{authorized: true, configJSON: `{"traces_url":"","backend":"jaeger"}`}
	tool := NewOTelTracesTool(auth)

	_, err := tool.Execute(testContextWithAPIKey(context.Background()), map[string]any{
		"service": "test-svc",
	})
	if err == nil {
		t.Error("expected error for empty traces_url")
	}
}

func TestOTelTracesTool_Description_Quality(t *testing.T) {
	tool := NewOTelTracesTool(nil)
	desc := tool.Description()
	if len(desc) < 50 {
		t.Error("description too short to guide LLM")
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		input    string
		maxLen   int
		expected string
	}{
		{"short", 10, "short"},
		{"this is a longer string", 10, "this is a ..."},
		{"exact", 5, "exact"},
		{"", 10, ""},
	}

	for _, tt := range tests {
		got := truncate(tt.input, tt.maxLen)
		if got != tt.expected {
			t.Errorf("truncate(%q, %d) = %q, want %q", tt.input, tt.maxLen, got, tt.expected)
		}
	}
}
