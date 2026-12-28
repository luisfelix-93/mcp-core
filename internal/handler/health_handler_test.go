package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/vectorstore"
)

type mockAuthenticator struct {
	err error
}

func (m *mockAuthenticator) Validate(ctx context.Context, token string) (bool, string, error) {
	return true, "tenant-1", nil
}

func (m *mockAuthenticator) AuthorizeToolExecution(ctx context.Context, token string, toolName string, cost float64) (bool, string, error) {
	return true, "{}", nil
}

func (m *mockAuthenticator) ListIntegrations(ctx context.Context, token string) ([]domain.IntegrationInfo, error) {
	return nil, nil
}

func (m *mockAuthenticator) CheckHealth(ctx context.Context) error {
	return m.err
}

type mockVectorStore struct {
	err error
}

func (m *mockVectorStore) SaveDocument(ctx context.Context, doc vectorstore.Document) error {
	return nil
}

func (m *mockVectorStore) SearchSimilar(ctx context.Context, tenantID string, queryEmbedding []float32, limit int) ([]vectorstore.Document, error) {
	return nil, nil
}

func (m *mockVectorStore) AutoMigrate(ctx context.Context) error {
	return nil
}

func (m *mockVectorStore) Ping(ctx context.Context) error {
	return m.err
}

func TestHealthHandler_Liveness(t *testing.T) {
	h := NewHealthHandler(nil, nil, nil)

	req := httptest.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()

	h.Liveness(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status esperado 200 OK, obtido %d", w.Code)
	}

	var resp HealthResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("erro ao deserializar json: %v", err)
	}

	if resp.Status != "UP" {
		t.Errorf("status esperado UP, obtido %s", resp.Status)
	}
}

func TestHealthHandler_Readiness_AllHealthy(t *testing.T) {
	auth := &mockAuthenticator{err: nil}
	vs := &mockVectorStore{err: nil}
	h := NewHealthHandler(auth, vs, nil)

	req := httptest.NewRequest("GET", "/ready", nil)
	w := httptest.NewRecorder()

	h.Readiness(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status esperado 200 OK, obtido %d", w.Code)
	}

	var resp HealthResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("erro ao deserializar json: %v", err)
	}

	if resp.Status != "UP" {
		t.Errorf("status esperado UP, obtido %s", resp.Status)
	}

	if resp.Components["auth_grpc"].Status != "UP" {
		t.Errorf("componente auth_grpc esperado UP, obtido %s", resp.Components["auth_grpc"].Status)
	}

	if resp.Components["pgvector"].Status != "UP" {
		t.Errorf("componente pgvector esperado UP, obtido %s", resp.Components["pgvector"].Status)
	}
}

func TestHealthHandler_Readiness_AuthDown(t *testing.T) {
	auth := &mockAuthenticator{err: errors.New("grpc connection closed")}
	vs := &mockVectorStore{err: nil}
	h := NewHealthHandler(auth, vs, nil)

	req := httptest.NewRequest("GET", "/ready", nil)
	w := httptest.NewRecorder()

	h.Readiness(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status esperado 503 Service Unavailable, obtido %d", w.Code)
	}

	var resp HealthResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("erro ao deserializar json: %v", err)
	}

	if resp.Status != "DOWN" {
		t.Errorf("status esperado DOWN, obtido %s", resp.Status)
	}

	if resp.Components["auth_grpc"].Status != "DOWN" {
		t.Errorf("componente auth_grpc esperado DOWN, obtido %s", resp.Components["auth_grpc"].Status)
	}
}
