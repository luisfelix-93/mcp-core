package vectorclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetEmbedding_Success(t *testing.T) {
	// Arrange (Preparar)
	expectedEmbedding := []float32{0.1, 0.2, 0.3}

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Validar método e cabeçalhos
		if r.Method != "POST" {
			t.Errorf("esperava método POST, recebeu %s", r.Method)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("esperava Content-Type application/json, recebeu %s", r.Header.Get("Content-Type"))
		}
		if r.Header.Get("Authorization") != "Bearer test-api-key" {
			t.Errorf("esperava Bearer test-api-key, recebeu %s", r.Header.Get("Authorization"))
		}

		// Validar payload de entrada
		var reqPayload embeddingRequest
		if err := json.NewDecoder(r.Body).Decode(&reqPayload); err != nil {
			t.Fatalf("erro ao deserializar payload no mock: %v", err)
		}
		if reqPayload.Input != "teste de busca semântica" {
			t.Errorf("esperava input 'teste de busca semântica', recebeu '%s'", reqPayload.Input)
		}

		// Enviar resposta mockada de sucesso
		respPayload := embeddingResponse{}
		respPayload.Data = append(respPayload.Data, struct {
			Embedding []float32 `json:"embedding"`
			Index     int       `json:"index"`
		}{
			Embedding: expectedEmbedding,
			Index:     0,
		})
		respPayload.Model = "text-embedding-3-small"

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(respPayload)
	}))
	defer mockServer.Close()

	client := NewOpenAICompatibleClient(Config{
		BaseURL:   mockServer.URL,
		APIKey:    "test-api-key",
		ModelName: "text-embedding-3-small",
	})

	// Act (Executar)
	embedding, err := client.GetEmbedding(context.Background(), "teste de busca semântica")

	// Assert (Validar)
	if err != nil {
		t.Fatalf("esperava sucesso, obteve erro: %v", err)
	}
	if len(embedding) != len(expectedEmbedding) {
		t.Fatalf("tamanho de embedding incorreto. Esperava %d, obteve %d", len(expectedEmbedding), len(embedding))
	}
	for i, v := range embedding {
		if v != expectedEmbedding[i] {
			t.Errorf("valor na posição %d incorreto. Esperava %f, obteve %f", i, expectedEmbedding[i], v)
		}
	}
}

func TestGetEmbedding_APIError(t *testing.T) {
	// Arrange
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		
		errResp := apiErrorResponse{}
		errResp.Error.Message = "modelo inexistente ou inválido"
		errResp.Error.Code = "invalid_model"
		json.NewEncoder(w).Encode(errResp)
	}))
	defer mockServer.Close()

	client := NewOpenAICompatibleClient(Config{
		BaseURL: mockServer.URL,
	})

	// Act
	_, err := client.GetEmbedding(context.Background(), "input")

	// Assert
	if err == nil {
		t.Fatal("esperava erro ao falhar a API, obteve nil")
	}
	expectedErrMsg := "erro na API de Embeddings (status 400): modelo inexistente ou inválido (code: invalid_model)"
	if err.Error() != expectedErrMsg {
		t.Errorf("mensagem de erro incorreta.\nEsperava: %s\nObteve: %s", expectedErrMsg, err.Error())
	}
}

func TestGetEmbedding_EmptyInput(t *testing.T) {
	client := NewOpenAICompatibleClient(Config{})
	_, err := client.GetEmbedding(context.Background(), "")
	if err == nil {
		t.Fatal("esperava erro para entrada vazia, obteve nil")
	}
}
