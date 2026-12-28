package tools

import (
	"context"
	"mcp-core/internal/domain"
	"testing"
)

// testAuthenticator implementa domain.Authenticator para testes unitários
type testAuthenticator struct {
	authorized bool
	configJSON string
	err        error
}

func (m *testAuthenticator) Validate(ctx context.Context, token string) (bool, string, error) {
	return m.authorized, "test-tenant", m.err
}

func (m *testAuthenticator) AuthorizeToolExecution(ctx context.Context, token string, toolName string, cost float64) (bool, string, error) {
	return m.authorized, m.configJSON, m.err
}

func (m *testAuthenticator) ListIntegrations(ctx context.Context, token string) ([]domain.IntegrationInfo, error) {
	return nil, m.err
}

func (m *testAuthenticator) CheckHealth(ctx context.Context) error {
	return m.err
}

// testContextWithAPIKey adiciona a api_key ao contexto para testes
func testContextWithAPIKey(ctx context.Context) context.Context {
	return context.WithValue(ctx, domain.ApiKeyContextKey, "test-api-key-12345")
}

// --- Datadog Tests ---

func TestDatadogTool_Name(t *testing.T) {
	tool := NewDatadogTool(nil)
	if got := tool.Name(); got != "query_datadog_traces" {
		t.Errorf("Name() = %q, want %q", got, "query_datadog_traces")
	}
}

func TestDatadogTool_GetInputSchema(t *testing.T) {
	tool := NewDatadogTool(nil)
	schema := tool.GetInputSchema()

	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("properties not found in schema")
	}

	for _, field := range []string{"service", "status", "since_minutes", "query"} {
		if _, exists := props[field]; !exists {
			t.Errorf("field %q missing from schema properties", field)
		}
	}

	required, ok := schema["required"].([]string)
	if !ok || len(required) == 0 {
		t.Fatal("required field not set")
	}
	if required[0] != "service" {
		t.Errorf("expected 'service' as required, got %q", required[0])
	}
}

func TestDatadogTool_Execute_MissingService(t *testing.T) {
	auth := &testAuthenticator{authorized: true, configJSON: `{}`}
	tool := NewDatadogTool(auth)

	_, err := tool.Execute(testContextWithAPIKey(context.Background()), map[string]any{})
	if err == nil {
		t.Error("expected error for missing 'service' param")
	}
}

func TestDatadogTool_Execute_MissingConfig(t *testing.T) {
	auth := &testAuthenticator{authorized: true, configJSON: `{"site":"datadoghq.com","api_key":"","app_key":""}`}
	tool := NewDatadogTool(auth)

	_, err := tool.Execute(testContextWithAPIKey(context.Background()), map[string]any{
		"service": "test-svc",
	})
	if err == nil {
		t.Error("expected error for empty api_key")
	}
}

func TestDatadogTool_Description_Quality(t *testing.T) {
	tool := NewDatadogTool(nil)
	desc := tool.Description()
	if len(desc) < 50 {
		t.Error("description too short to guide LLM")
	}
}
