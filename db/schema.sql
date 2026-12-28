-- Migrations de Banco de Dados — POC RAG Multi-Tenant (pgvector)
-- Este script provisiona as estruturas vetoriais necessárias no banco de dados.

-- 1. Habilitar a extensão vetorial do pgvector
CREATE EXTENSION IF NOT EXISTS vector;

-- 2. Criar a tabela de trechos (chunks) de conhecimento isolada por Tenant
CREATE TABLE IF NOT EXISTS tenant_knowledge_embeddings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    source_type VARCHAR(50) NOT NULL, -- 'jira' ou 'wiki'
    source_id VARCHAR(255) NOT NULL,   -- ex: ID do ticket ou caminho do Wiki
    title TEXT NOT NULL,               -- título do recurso (ex: "Configuração do Redis")
    content TEXT NOT NULL,             -- conteúdo em texto plano do chunk
    embedding VECTOR(1536),           -- dimensões para modelos OpenAI (text-embedding-3-small) / Vertex AI
    metadata JSONB,                    -- metadados adicionais flexíveis
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- 3. Criar índice HNSW vetorial para consultas de similaridade de cosseno ultra-rápidas
-- O operador <=> representa a similaridade de cosseno no pgvector
CREATE INDEX IF NOT EXISTS tenant_knowledge_embeddings_hnsw_idx 
ON tenant_knowledge_embeddings USING hnsw (embedding vector_cosine_ops);
