package vectorstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Document representa um trecho de conhecimento vetorizado no banco.
type Document struct {
	ID         string                 `json:"id"`
	TenantID   string                 `json:"tenant_id"`
	SourceType string                 `json:"source_type"` // 'jira' ou 'wiki'
	SourceID   string                 `json:"source_id"`   // ticket ID ou wiki path
	Title      string                 `json:"title"`
	Content    string                 `json:"content"`
	Embedding  []float32              `json:"embedding,omitempty"`
	Distance   float64                `json:"distance,omitempty"`
	Metadata   map[string]interface{} `json:"metadata,omitempty"`
}

// VectorStore define o contrato para persistência e busca vetorial no pgvector.
type VectorStore interface {
	SaveDocument(ctx context.Context, doc Document) error
	SearchSimilar(ctx context.Context, tenantID string, queryEmbedding []float32, limit int) ([]Document, error)
	AutoMigrate(ctx context.Context) error
	Ping(ctx context.Context) error
}

type postgresVectorStore struct {
	db *sql.DB
}

// NewPostgresVectorStore cria uma nova instância do repositório vetorial no Postgres.
func NewPostgresVectorStore(db *sql.DB) VectorStore {
	return &postgresVectorStore{db: db}
}

func (s *postgresVectorStore) Ping(ctx context.Context) error {
	if s.db == nil {
		return fmt.Errorf("database connection is nil")
	}
	return s.db.PingContext(ctx)
}

// AutoMigrate provisiona automaticamente as tabelas e extensões do pgvector se necessário.
func (s *postgresVectorStore) AutoMigrate(ctx context.Context) error {
	// 1. Habilitar a extensão vetorial
	_, err := s.db.ExecContext(ctx, "CREATE EXTENSION IF NOT EXISTS vector;")
	if err != nil {
		return fmt.Errorf("falha ao habilitar extensao vector: %w", err)
	}

	// 2. Criar a tabela de trechos de conhecimento
	createTableSQL := `
	CREATE TABLE IF NOT EXISTS tenant_knowledge_embeddings (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		tenant_id UUID NOT NULL,
		source_type VARCHAR(50) NOT NULL,
		source_id VARCHAR(255) NOT NULL,
		title TEXT NOT NULL,
		content TEXT NOT NULL,
		embedding VECTOR(1536),
		metadata JSONB,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);`
	_, err = s.db.ExecContext(ctx, createTableSQL)
	if err != nil {
		return fmt.Errorf("falha ao criar tabela tenant_knowledge_embeddings: %w", err)
	}

	// 3. Criar índice HNSW vetorial para similaridade de cosseno
	createIndexSQL := `
	CREATE INDEX IF NOT EXISTS tenant_knowledge_embeddings_hnsw_idx 
	ON tenant_knowledge_embeddings USING hnsw (embedding vector_cosine_ops);`
	_, err = s.db.ExecContext(ctx, createIndexSQL)
	if err != nil {
		return fmt.Errorf("falha ao criar indice HNSW vetorial: %w", err)
	}

	return nil
}

// SaveDocument insere ou atualiza um chunk de conhecimento vetorizado no banco.
func (s *postgresVectorStore) SaveDocument(ctx context.Context, doc Document) error {
	if doc.TenantID == "" || doc.Content == "" || len(doc.Embedding) == 0 {
		return fmt.Errorf("tenant_id, content e embedding sao obrigatorios")
	}

	vecStr := formatVector(doc.Embedding)

	metadataJSON, err := json.Marshal(doc.Metadata)
	if err != nil {
		return fmt.Errorf("falha ao serializar metadados: %w", err)
	}

	insertSQL := `
	INSERT INTO tenant_knowledge_embeddings (tenant_id, source_type, source_id, title, content, embedding, metadata)
	VALUES ($1, $2, $3, $4, $5, $6, $7)`

	_, err = s.db.ExecContext(ctx, insertSQL,
		doc.TenantID,
		doc.SourceType,
		doc.SourceID,
		doc.Title,
		doc.Content,
		vecStr,
		metadataJSON,
	)
	if err != nil {
		return fmt.Errorf("falha ao inserir documento vetorial: %w", err)
	}

	return nil
}

// SearchSimilar faz a busca de K-vizinhos mais próximos (KNN) usando similaridade de cosseno no pgvector.
func (s *postgresVectorStore) SearchSimilar(ctx context.Context, tenantID string, queryEmbedding []float32, limit int) ([]Document, error) {
	if tenantID == "" || len(queryEmbedding) == 0 {
		return nil, fmt.Errorf("tenant_id e queryEmbedding sao obrigatorios")
	}
	if limit <= 0 {
		limit = 3
	}

	vecStr := formatVector(queryEmbedding)

	// Utiliza o operador de similaridade de cosseno (<=>) do pgvector
	searchSQL := `
	SELECT id, source_type, source_id, title, content, metadata, (embedding <=> $1) as distance
	FROM tenant_knowledge_embeddings
	WHERE tenant_id = $2
	ORDER BY distance ASC
	LIMIT $3`

	rows, err := s.db.QueryContext(ctx, searchSQL, vecStr, tenantID, limit)
	if err != nil {
		return nil, fmt.Errorf("falha ao executar query vetorial: %w", err)
	}
	defer rows.Close()

	var docs []Document
	for rows.Next() {
		var doc Document
		var metadataJSON []byte
		doc.TenantID = tenantID

		err := rows.Scan(
			&doc.ID,
			&doc.SourceType,
			&doc.SourceID,
			&doc.Title,
			&doc.Content,
			&metadataJSON,
			&doc.Distance,
		)
		if err != nil {
			return nil, fmt.Errorf("falha ao ler linha do banco: %w", err)
		}

		if len(metadataJSON) > 0 {
			var meta map[string]interface{}
			if err := json.Unmarshal(metadataJSON, &meta); err == nil {
				doc.Metadata = meta
			}
		}

		docs = append(docs, doc)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("erro durante iteracao de linhas: %w", err)
	}

	return docs, nil
}

// formatVector converte um slice de float32 no formato textual esperado pelo pgvector "[0.1,0.2,0.3...]"
func formatVector(v []float32) string {
	if len(v) == 0 {
		return "[]"
	}
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, f := range v {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(strconv.FormatFloat(float64(f), 'f', -1, 32))
	}
	buf.WriteByte(']')
	return buf.String()
}

// parseVector converte a resposta textual do pgvector "[0.1,0.2,0.3...]" em um slice de float32
func parseVector(s string) ([]float32, error) {
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil, fmt.Errorf("formato vetorial invalido: %s", s)
	}
	s = s[1 : len(s)-1] // remove os colchetes
	if s == "" {
		return []float32{}, nil
	}
	parts := strings.Split(s, ",")
	res := make([]float32, len(parts))
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 32)
		if err != nil {
			return nil, fmt.Errorf("falha ao parsear elemento vetorial na posicao %d: %w", i, err)
		}
		res[i] = float32(f)
	}
	return res, nil
}
