package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"mcp-core/internal/infrastructure/vectorclient"
	"mcp-core/internal/infrastructure/vectorstore"
	pb "mcp-core/pkg/pb/auth"
)

// IngestionGRPCHandler implementa o IngestionService definido no proto.
// Responsável por receber documentos via gRPC, gerar embeddings e persistir no pgvector.
type IngestionGRPCHandler struct {
	pb.UnimplementedIngestionServiceServer
	store vectorstore.VectorStore
}

// NewIngestionGRPCHandler cria o handler de ingestão com acesso ao vector store.
func NewIngestionGRPCHandler(store vectorstore.VectorStore) *IngestionGRPCHandler {
	return &IngestionGRPCHandler{store: store}
}

// IngestDocuments recebe documentos do auth-api, gera embeddings via provedor configurado
// pelo tenant, e persiste no pgvector com isolamento por tenant_id.
func (h *IngestionGRPCHandler) IngestDocuments(ctx context.Context, req *pb.IngestDocumentsRequest) (*pb.IngestDocumentsResponse, error) {
	if req.GetTenantId() == "" {
		return nil, fmt.Errorf("tenant_id é obrigatório")
	}
	if len(req.GetDocuments()) == 0 {
		return nil, fmt.Errorf("nenhum documento para ingerir")
	}

	// Configurar o cliente de embeddings com as credenciais do tenant
	embCfg := req.GetEmbeddingConfig()
	if embCfg == nil || embCfg.GetApiKey() == "" {
		return nil, fmt.Errorf("configuração do provedor de embeddings é obrigatória (api_key)")
	}

	client := vectorclient.NewOpenAICompatibleClient(vectorclient.Config{
		BaseURL:   embCfg.GetBaseUrl(),
		APIKey:    embCfg.GetApiKey(),
		ModelName: embCfg.GetModelName(),
	})

	var results []*pb.IngestResult
	var totalIngested, totalFailed int32

	for _, doc := range req.GetDocuments() {
		result := &pb.IngestResult{
			SourceId: doc.GetSourceId(),
		}

		// Gerar embedding do conteúdo do documento
		embedding, err := client.GetEmbedding(ctx, doc.GetContent())
		if err != nil {
			result.Success = false
			result.ErrorMessage = fmt.Sprintf("falha ao gerar embedding: %v", err)
			results = append(results, result)
			totalFailed++
			fmt.Printf("[Ingestion] ❌ Erro ao gerar embedding para doc '%s': %v\n", doc.GetSourceId(), err)
			continue
		}

		// Montar metadados (incluindo source_url se fornecida)
		metadata := make(map[string]interface{})
		if doc.GetMetadataJson() != "" {
			if err := json.Unmarshal([]byte(doc.GetMetadataJson()), &metadata); err != nil {
				fmt.Printf("[Ingestion] ⚠️ Metadados JSON inválidos para doc '%s', usando vazio: %v\n", doc.GetSourceId(), err)
			}
		}
		if doc.GetSourceUrl() != "" {
			metadata["source_url"] = doc.GetSourceUrl()
		}

		// Persistir no pgvector
		vsDoc := vectorstore.Document{
			TenantID:   req.GetTenantId(),
			SourceType: doc.GetSourceType(),
			SourceID:   doc.GetSourceId(),
			Title:      doc.GetTitle(),
			Content:    doc.GetContent(),
			Embedding:  embedding,
			Metadata:   metadata,
		}

		if err := h.store.SaveDocument(ctx, vsDoc); err != nil {
			result.Success = false
			result.ErrorMessage = fmt.Sprintf("falha ao salvar no pgvector: %v", err)
			results = append(results, result)
			totalFailed++
			fmt.Printf("[Ingestion] ❌ Erro ao salvar doc '%s' no pgvector: %v\n", doc.GetSourceId(), err)
			continue
		}

		result.Success = true
		results = append(results, result)
		totalIngested++
		fmt.Printf("[Ingestion] ✅ Doc '%s' (%s) ingerido com sucesso para tenant %s\n",
			doc.GetTitle(), doc.GetSourceType(), req.GetTenantId())
	}

	fmt.Printf("[Ingestion] Resumo: %d ingeridos, %d falharam (tenant: %s)\n",
		totalIngested, totalFailed, req.GetTenantId())

	return &pb.IngestDocumentsResponse{
		TotalIngested: totalIngested,
		TotalFailed:   totalFailed,
		Results:       results,
	}, nil
}
