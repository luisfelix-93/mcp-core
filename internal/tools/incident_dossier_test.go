package tools

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// mockTool implementa domain.Tool para testes do IncidentDossierTool
type mockTool struct {
	name   string
	result string
	err    error
	delay  time.Duration
}

func (m *mockTool) Name() string                    { return m.name }
func (m *mockTool) Description() string             { return "mock tool" }
func (m *mockTool) GetInputSchema() map[string]any  { return map[string]any{} }
func (m *mockTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	if m.delay > 0 {
		select {
		case <-time.After(m.delay):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return m.result, m.err
}

func TestIncidentDossierTool_Name(t *testing.T) {
	tool := NewIncidentDossierTool(nil, nil, nil)
	if got := tool.Name(); got != "analyze_incident_context" {
		t.Errorf("Name() = %q, want %q", got, "analyze_incident_context")
	}
}

func TestIncidentDossierTool_GetInputSchema(t *testing.T) {
	tool := NewIncidentDossierTool(nil, nil, nil)
	schema := tool.GetInputSchema()

	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("properties not found in schema")
	}

	for _, field := range []string{"service_name", "time_range_minutes", "optional_query"} {
		if _, exists := props[field]; !exists {
			t.Errorf("field %q missing from schema properties", field)
		}
	}
}

func TestIncidentDossierTool_Execute_MissingServiceName(t *testing.T) {
	tool := NewIncidentDossierTool(nil, nil, nil)
	_, err := tool.Execute(context.Background(), map[string]any{})
	if err == nil {
		t.Error("expected error for missing 'service_name'")
	}
}

func TestIncidentDossierTool_Execute_AllSubToolsSucceed(t *testing.T) {
	lokiMock := &mockTool{name: "loki", result: "[App: api] ERROR: connection timeout"}
	promMock := &mockTool{name: "prometheus", result: "rate(5xx) = 0.15/s"}
	ragMock := &mockTool{name: "rag", result: "Runbook: restart the api-gateway pod"}

	tool := NewIncidentDossierTool(lokiMock, promMock, ragMock)
	result, err := tool.Execute(context.Background(), map[string]any{
		"service_name": "api-gateway",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verificar que o dossiê contém as 3 seções
	if !strings.Contains(result, "Logs Recentes (Loki)") {
		t.Error("dossiê missing Loki section")
	}
	if !strings.Contains(result, "Métricas de Erro (Prometheus)") {
		t.Error("dossiê missing Prometheus section")
	}
	if !strings.Contains(result, "Conhecimento Base (RAG)") {
		t.Error("dossiê missing RAG section")
	}

	// Verificar que o conteúdo das sub-tools está presente
	if !strings.Contains(result, "connection timeout") {
		t.Error("dossiê missing Loki content")
	}
	if !strings.Contains(result, "0.15/s") {
		t.Error("dossiê missing Prometheus content")
	}
	if !strings.Contains(result, "Runbook") {
		t.Error("dossiê missing RAG content")
	}
}

func TestIncidentDossierTool_Execute_PartialFailure(t *testing.T) {
	lokiMock := &mockTool{name: "loki", result: "[App: api] ERROR: timeout"}
	promMock := &mockTool{name: "prometheus", err: fmt.Errorf("integração 'prometheus' requer configuração, mas nenhuma foi encontrada para este tenant")}
	ragMock := &mockTool{name: "rag", result: "Runbook encontrado"}

	tool := NewIncidentDossierTool(lokiMock, promMock, ragMock)
	result, err := tool.Execute(context.Background(), map[string]any{
		"service_name": "payment-service",
	})

	// Não deve retornar erro global — fallback parcial
	if err != nil {
		t.Fatalf("expected partial fallback, got global error: %v", err)
	}

	// A seção Prometheus deve ter aviso de indisponibilidade
	if !strings.Contains(result, "⚠️ Indisponível") {
		t.Error("dossiê missing partial failure warning for Prometheus")
	}

	// As outras seções devem ter conteúdo normal
	if !strings.Contains(result, "timeout") {
		t.Error("dossiê missing Loki content despite Prometheus failure")
	}
	if !strings.Contains(result, "Runbook") {
		t.Error("dossiê missing RAG content despite Prometheus failure")
	}
}

func TestIncidentDossierTool_Execute_AllSubToolsFail(t *testing.T) {
	lokiMock := &mockTool{name: "loki", err: fmt.Errorf("loki unavailable")}
	promMock := &mockTool{name: "prometheus", err: fmt.Errorf("prometheus unavailable")}
	ragMock := &mockTool{name: "rag", err: fmt.Errorf("rag unavailable")}

	tool := NewIncidentDossierTool(lokiMock, promMock, ragMock)
	result, err := tool.Execute(context.Background(), map[string]any{
		"service_name": "broken-service",
	})

	// Deve retornar o dossiê com 3 avisos, sem erro global
	if err != nil {
		t.Fatalf("expected partial fallback, got global error: %v", err)
	}

	// Contar quantos avisos de indisponibilidade aparecem
	count := strings.Count(result, "⚠️ Indisponível")
	if count != 3 {
		t.Errorf("expected 3 unavailable warnings, got %d", count)
	}
}

func TestIncidentDossierTool_Execute_EmptyResults(t *testing.T) {
	lokiMock := &mockTool{name: "loki", result: ""}
	promMock := &mockTool{name: "prometheus", result: ""}
	ragMock := &mockTool{name: "rag", result: ""}

	tool := NewIncidentDossierTool(lokiMock, promMock, ragMock)
	result, err := tool.Execute(context.Background(), map[string]any{
		"service_name": "healthy-service",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Deve exibir "Sem dados encontrados" para cada seção
	count := strings.Count(result, "ℹ️ Sem dados encontrados")
	if count != 3 {
		t.Errorf("expected 3 'no data' messages, got %d", count)
	}
}

func TestIncidentDossierTool_Description_Quality(t *testing.T) {
	tool := NewIncidentDossierTool(nil, nil, nil)
	desc := tool.Description()
	if len(desc) < 50 {
		t.Error("description too short to guide LLM")
	}
	if !strings.Contains(desc, "dossiê") && !strings.Contains(desc, "simultaneamente") {
		t.Error("description should mention concurrent/dossier nature")
	}
}
