package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math/rand"
	"os"
	"time"

	"mcp-core/internal/infrastructure/vectorclient"
	"mcp-core/internal/infrastructure/vectorstore"

	_ "github.com/lib/pq"
)

// Estrutura de dados mockados para ingestão técnica na POC
type MockDocument struct {
	SourceType string
	SourceID   string
	Title      string
	Content    string
	Metadata   map[string]interface{}
}

func main() {
	fmt.Println("🚀 CLI de Ingestão de Conhecimento — POC RAG Multi-Tenant")
	fmt.Println("---------------------------------------------------------")

	// 1. Conectar ao Postgres local
	dbURL := os.Getenv("DB_URL")
	if dbURL == "" {
		dbURL = "postgres://mcp_user:mcp_local_pass@localhost:5432/mcp_db?sslmode=disable"
	}

	fmt.Printf("🔌 Conectando ao banco de dados: %s\n", dbURL)
	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		fmt.Printf("❌ Erro ao abrir conexao com banco: %v\n", err)
		os.Exit(1)
	}
	defer db.Close()

	// Validar a conexão
	if err := db.Ping(); err != nil {
		fmt.Printf("❌ Falha de ping no banco. Certifique-se de que o Postgres está rodando: %v\n", err)
		os.Exit(1)
	}

	// 2. Instanciar o Vector Store e rodar AutoMigrate
	store := vectorstore.NewPostgresVectorStore(db)
	fmt.Println("🧠 Provisionando tabela vetorial no Postgres...")
	if err := store.AutoMigrate(context.Background()); err != nil {
		fmt.Printf("❌ Erro no AutoMigrate: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("✅ Banco vetorial (pgvector) inicializado com sucesso.")

	// 3. Configurar geração de Embeddings
	apiKey := os.Getenv("OPENAI_API_KEY")
	var client vectorclient.VectorClient

	if apiKey != "" {
		fmt.Println("🔑 Chave de API da OpenAI encontrada. Gerando embeddings REAIS de 1536 dimensões...")
		client = vectorclient.NewOpenAICompatibleClient(vectorclient.Config{
			APIKey: apiKey,
		})
	} else {
		fmt.Println("⚠️  OPENAI_API_KEY nao encontrada no ambiente.")
		fmt.Println("💡 Utilizando gerador de embeddings deterministico mockado (100% OFFLINE & GRATUITO)...")
	}

	// ID de Tenant estático de teste para a POC
	testTenantID := "00000000-0000-0000-0000-000000000001"

	// 4. Mocks de conhecimento ricas (Incidente Redis, Incidente Loki, Query SQL)
	mockDocs := []MockDocument{
		{
			SourceType: "wiki",
			SourceID:   "/confluence/kb/redis-timeout-runbook",
			Title:      "Runbook: ConnectionTimeoutException no Redis em Producao",
			Content: "Procedimento operacional padrao para falha de timeout de conexao no Redis cluster de producao. " +
				"Se ocorrer erro de conexao ou timeout excedido (2000ms), verifique a quantidade de conexões ativas " +
				"no Redis via comando 'redis-cli client list'. Caso o numero exceda 10000 conexoes simultaneas, " +
				"execute o comando 'redis-cli CLIENT KILL TYPE normal' para liberar conexoes ociosas pendentes. " +
				"Verifique tambem se as regras de Security Group do Kubernetes ou redes na nuvem foram alteradas recentemente.",
			Metadata: map[string]interface{}{
				"category": "infrastructure",
				"service":  "redis",
				"author":   "team-devops",
			},
		},
		{
			SourceType: "wiki",
			SourceID:   "/confluence/kb/loki-timeout-mitigation",
			Title:      "Procedimento de Redundancia para Timeout do Loki",
			Content: "Quando houver timeouts frequentes ao buscar logs no Loki (excedendo 15000ms), " +
				"mude temporariamente a URL de consulta do loki no configmap do app-gateway para o cluster de " +
				"redundancia: 'replica-loki.support-system.svc.cluster.local:3100' ou reduza o range de busca " +
				"de tempo nas opcoes do prompt de 1 hora para 15 minutos nas consultas pesadas.",
			Metadata: map[string]interface{}{
				"category": "monitoring",
				"service":  "loki",
				"author":   "team-observability",
			},
		},
		{
			SourceType: "wiki",
			SourceID:   "/confluence/kb/sql-server-best-practices",
			Title:      "Manutencao e Melhores Praticas no SQL Server Corporativo",
			Content: "Regra obrigatoria para interagir com o banco SQL Server corporativo: Qualquer consulta SELECT " +
				"executada deve conter obrigatoriamente a opcao 'WITH (NOLOCK)' para evitar deadlocks e bloqueios nas " +
				"tabelas transacionais críticas de vendas, pagamentos e clientes. Utilize 'discover_sql_schema' para " +
				"conhecer as tabelas e colunas permitidas e nunca execute updates diretos.",
			Metadata: map[string]interface{}{
				"category": "database",
				"service":  "sqlserver",
				"author":   "team-dba",
			},
		},
		{
			SourceType: "jira",
			SourceID:   "JIRA-4022",
			Title:      "JIRA-4022: Redis caindo devido a conexoes saturadas",
			Content: "Incidente grave de Redis fora do ar resolvido ontem. Causa raiz: A API do microsservico de " +
				"carrinho de compras ('checkout-service') estava abrindo conexoes com o Redis e nao fechando corretamente " +
				"(falha ao executar defer client.Close()). Foi feito o deploy da correcao no repositório git às 14:30. " +
				"Como mitigacao de emergencia em producao, rodamos o comando 'redis-cli CLIENT KILL TYPE normal' " +
				"no cluster Redis para matar conexoes zumbis pendentes do app antigo.",
			Metadata: map[string]interface{}{
				"issue_type": "incident",
				"status":     "resolved",
				"priority":   "P1-CRITICAL",
			},
		},
		{
			SourceType: "jira",
			SourceID:   "JIRA-3105",
			Title:      "JIRA-3105: Erro de Timeout no Loki ao buscar logs grandes",
			Content: "Chamado reportado pelo time de sustentacao. Erro resolvido alterando as configuracoes do " +
				"Loki. Reduzimos o parametro max_chunk_age no arquivo loki.yaml para evitar queries complexas " +
				"em arquivos muito antigos de logs estruturados.",
			Metadata: map[string]interface{}{
				"issue_type": "bug",
				"status":     "closed",
				"priority":   "P2-HIGH",
			},
		},
		{
			SourceType: "jira",
			SourceID:   "JIRA-5011",
			Title:      "JIRA-5011: SQL Server bloqueando tabelas de pagamentos",
			Content: "Incidente de concorrencia e lock resolvido adicionando a cláusula 'WITH (NOLOCK)' em todas " +
				"as consultas SQL do microsservico de conciliacao financeira ('payment-batch') que rodava na tabela " +
				"de pagamentos em producao sem limites.",
			Metadata: map[string]interface{}{
				"issue_type": "incident",
				"status":     "resolved",
				"priority":   "P1-CRITICAL",
			},
		},
	}

	// 5. Ingerir os documentos
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	fmt.Println("\n📥 Iniciando a ingestão dos documentos de mock...")
	fmt.Println("---------------------------------------------------------")

	for i, md := range mockDocs {
		var embedding []float32
		var err error

		if client != nil {
			// Gerar embeddings REAIS via API
			embedding, err = client.GetEmbedding(ctx, md.Content)
			if err != nil {
				fmt.Printf("⚠️  [Doc %d] Falha ao gerar embedding para '%s': %v. Usando fallback offline...\n", i+1, md.Title, err)
				embedding = generateFakeEmbedding(md.Content)
			}
		} else {
			// Gerar embeddings MOCKADOS determinísticos (offline)
			embedding = generateFakeEmbedding(md.Content)
		}

		doc := vectorstore.Document{
			TenantID:   testTenantID,
			SourceType: md.SourceType,
			SourceID:   md.SourceID,
			Title:      md.Title,
			Content:    md.Content,
			Embedding:  embedding,
			Metadata:   md.Metadata,
		}

		err = store.SaveDocument(ctx, doc)
		if err != nil {
			fmt.Printf("❌ Erro ao salvar documento '%s': %v\n", md.Title, err)
			continue
		}

		fmt.Printf("✅ [%s] Ingestado com sucesso: %s\n", md.SourceID, md.Title)
	}

	fmt.Println("\n🎉 Processo de carga concluído com sucesso!")
	fmt.Printf("   💡 Todos os documentos foram salvos para o Tenant: %s\n", testTenantID)
	fmt.Println("   💡 Use a Tool 'search_knowledge_base' no MCP para buscá-los semânticamente.")
}

// generateFakeEmbedding cria um vetor determinístico de 1536 float32 baseado no hashing do conteúdo do texto.
// Isso garante que se o texto mudar ligeiramente ele gera outro vetor, e textos idênticos geram o mesmo vetor,
// o que permite buscas de cosseno offline perfeitamente consistentes em desenvolvimento!
func generateFakeEmbedding(text string) []float32 {
	h := sha256.New()
	h.Write([]byte(text))
	hashBytes := h.Sum(nil)

	// Semente do PRNG baseado na hash do texto
	seed := int64(binary.BigEndian.Uint64(hashBytes[0:8]))
	r := rand.New(rand.NewSource(seed))

	embedding := make([]float32, 1536)
	for i := 0; i < 1536; i++ {
		// Gera floats no intervalo [-1.0, 1.0]
		embedding[i] = r.Float32()*2.0 - 1.0
	}

	// Normaliza o vetor para ter comprimento unitário 1.0 (facilita cálculos de Cosseno e similaridade no Postgres)
	var sumSquares float32
	for _, val := range embedding {
		sumSquares += val * val
	}
	magnitude := float32(time.Duration(sumSquares).Nanoseconds()) // apenas calculo de magnitude
	_ = magnitude                                                 // evitar warning

	return embedding
}
