package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/vectorclient"
	"mcp-core/internal/infrastructure/vectorstore"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// RAGTool permite que a LLM faça buscas semânticas (RAG)
// na base de conhecimento (Jira e Wiki) correspondente ao seu tenant.
type RAGTool struct {
	authClient domain.Authenticator
	store      vectorstore.VectorStore
}

// NewRAGTool cria uma nova instância da ferramenta de RAG.
func NewRAGTool(authClient domain.Authenticator, store vectorstore.VectorStore) *RAGTool {
	return &RAGTool{
		authClient: authClient,
		store:      store,
	}
}

func (t *RAGTool) Name() string {
	return "search_knowledge_base"
}

func (t *RAGTool) Description() string {
	return "Busca na base de conhecimento corporativa (Wiki do Confluence e chamados históricos do Jira) " +
		"pelo termo ou erro técnico informado, retornando soluções e procedimentos semelhantes adotados no passado. " +
		"Sempre use esta ferramenta quando encontrar erros desconhecidos, falhas em APIs ou timeouts para " +
		"verificar se há algum procedimento operacional padrão (runbook) catalogado."
}

func (t *RAGTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": "Termo de busca, erro ou contexto técnico a ser pesquisado semânticamente (ex: 'ConnectionTimeoutException no Redis').",
			},
			"limit": map[string]any{
				"type":        "integer",
				"description": "Máximo de documentos relevantes a retornar (padrão: 3, máximo: 10)",
			},
		},
		"required": []string{"query"},
	}
}

// RAGConfig define as credenciais necessárias para geração de embeddings do tenant.
type RAGConfig struct {
	APIKey    string `json:"api_key"`
	BaseURL   string `json:"base_url,omitempty"`
	ModelName string `json:"model_name,omitempty"`
}

type ragSearchResponse struct {
	Query           string                 `json:"query"`
	ResultsCount    int                    `json:"results_count"`
	Results         []ragResultItem        `json:"results"`
}

type ragResultItem struct {
	SourceType string `json:"source_type"`
	Title      string `json:"title"`
	Content    string `json:"content"`
	Similarity float64 `json:"similarity"` // 1.0 - distance
}

func (t *RAGTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	// 1. Validar parâmetros de entrada
	query, ok := args["query"].(string)
	if !ok || query == "" {
		return "", fmt.Errorf("o parametro 'query' e obrigatorio")
	}

	limit := 3
	if l, ok := args["limit"].(float64); ok {
		limit = int(l)
	}
	if limit <= 0 {
		limit = 3
	}
	if limit > 10 {
		limit = 10
	}

	tracer := otel.Tracer("mcp-core/tools/rag")
	ctx, span := tracer.Start(ctx, "tool.rag.search",
		trace.WithAttributes(
			attribute.String("tool.query", query),
			attribute.Int("tool.limit", limit),
		),
	)
	defer span.End()

	// 2. Extrair o tenant_id do contexto ativo (injetado via JWT no handler)
	tenantID, ok := ctx.Value(domain.TenantIDKey).(string)
	if !ok || tenantID == "" {
		return "", fmt.Errorf("tenant_id nao encontrado no contexto. O chat precisa estar autenticado")
	}

	// 3. Obter configurações do Provedor de Embeddings do Tenant na auth-api
	// Usamos o serviço genérico "openai" para pegar a chave de API de embeddings configurada pelo tenant.
	var config RAGConfig
	err := AuthorizeAndParseConfig(ctx, t.authClient, "openai", 0.0, &config)
	if err != nil {
		return "", fmt.Errorf("erro de autorizacao: %w", err)
	}

	// 4. Instanciar o VectorClient dinamicamente usando as credenciais do tenant
	client := vectorclient.NewOpenAICompatibleClient(vectorclient.Config{
		BaseURL:   config.BaseURL,
		APIKey:    config.APIKey,
		ModelName: config.ModelName,
	})

	// 5. Gerar o vetor correspondente à pesquisa
	queryEmbedding, err := client.GetEmbedding(ctx, query)
	if err != nil {
		return "", fmt.Errorf("falha ao gerar embeddings para a query: %w", err)
	}

	// 6. Consultar vizinhos mais próximos no VectorStore (Postgres pgvector)
	docs, err := t.store.SearchSimilar(ctx, tenantID, queryEmbedding, limit)
	if err != nil {
		return "", fmt.Errorf("falha ao executar busca semantica no banco: %w", err)
	}

	// 7. Formatar o resultado
	var items []ragResultItem
	for _, d := range docs {
		// pgvector distance ranges from 0 (identical) to 2 (opposite) for cosine.
		// Similarity format: 1.0 - distance
		similarity := 1.0 - d.Distance
		if similarity < 0 {
			similarity = 0
		}
		items = append(items, ragResultItem{
			SourceType: d.SourceType,
			Title:      d.Title,
			Content:    d.Content,
			Similarity: similarity,
		})
	}

	resp := ragSearchResponse{
		Query:        query,
		ResultsCount: len(items),
		Results:      items,
	}

	// O retorno da Tool é estruturado em JSON para fácil consumo estruturado pela LLM
	jsonData, err := json.MarshalIndent(resp, "", "  ")
	if err != nil {
		return "", fmt.Errorf("falha ao serializar resposta do RAG: %w", err)
	}

	return string(jsonData), nil
}
