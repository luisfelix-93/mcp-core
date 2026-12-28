package vectorclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// VectorClient define a interface para geração de embeddings vetoriais.
type VectorClient interface {
	GetEmbedding(ctx context.Context, text string) ([]float32, error)
}

// Config define as configurações para o OpenAICompatibleClient.
type Config struct {
	BaseURL    string // ex: "https://api.openai.com/v1" ou URL da Vertex AI / local mock
	APIKey     string // chave de API correspondente
	ModelName  string // ex: "text-embedding-3-small" ou "text-embedding-004"
	HTTPClient *http.Client
}

type openaiCompatibleClient struct {
	cfg Config
}

// NewOpenAICompatibleClient cria uma implementação compatível com API da OpenAI para embeddings.
func NewOpenAICompatibleClient(cfg Config) VectorClient {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.openai.com/v1"
	}
	if cfg.ModelName == "" {
		cfg.ModelName = "text-embedding-3-small"
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{
			Timeout: 15 * time.Second,
		}
	}
	return &openaiCompatibleClient{cfg: cfg}
}

// OpenAI embedding request payload
type embeddingRequest struct {
	Input string `json:"input"`
	Model string `json:"model"`
}

// OpenAI embedding response payload
type embeddingResponse struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
		Index     int       `json:"index"`
	} `json:"data"`
	Model string `json:"model"`
	Usage struct {
		PromptTokens int `json:"prompt_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
}

type apiErrorResponse struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    string `json:"code"`
	} `json:"error"`
}

// GetEmbedding gera o vetor numérico (embedding) correspondente ao texto de entrada.
func (c *openaiCompatibleClient) GetEmbedding(ctx context.Context, text string) ([]float32, error) {
	if text == "" {
		return nil, fmt.Errorf("o texto de entrada não pode ser vazio")
	}

	payload := embeddingRequest{
		Input: text,
		Model: c.cfg.ModelName,
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("falha ao serializar payload: %w", err)
	}

	reqURL := fmt.Sprintf("%s/embeddings", c.cfg.BaseURL)
	req, err := http.NewRequestWithContext(ctx, "POST", reqURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("falha ao criar requisição HTTP: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.cfg.APIKey))
	}

	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("falha ao executar requisição HTTP: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		var apiErr apiErrorResponse
		if err := json.NewDecoder(resp.Body).Decode(&apiErr); err == nil && apiErr.Error.Message != "" {
			return nil, fmt.Errorf("erro na API de Embeddings (status %d): %s (code: %s)", resp.StatusCode, apiErr.Error.Message, apiErr.Error.Code)
		}
		return nil, fmt.Errorf("erro inesperado na API de Embeddings (status HTTP %d)", resp.StatusCode)
	}

	var embeddingResp embeddingResponse
	if err := json.NewDecoder(resp.Body).Decode(&embeddingResp); err != nil {
		return nil, fmt.Errorf("falha ao deserializar resposta da API: %w", err)
	}

	if len(embeddingResp.Data) == 0 {
		return nil, fmt.Errorf("resposta da API retornou array de dados vazio")
	}

	return embeddingResp.Data[0].Embedding, nil
}
