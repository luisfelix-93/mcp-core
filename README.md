# 🧠 MCP Core - Motor de Execução do Support MCP Server

Módulo central e motor de execução do ecossistema **Support MCP Server**. O sistema implementa a especificação completa do **Model Context Protocol (MCP)** e atua como a ponte inteligente entre modelos de linguagem (LLMs como Claude, GPT-4, Gemini) e a infraestrutura de diagnóstico (logs, métricas, bancos de dados e base de conhecimento semântica).

---

## 📑 Índice

- [Visão Geral e Propósito](#-visão-geral-e-propósito)
- [Arquitetura do Sistema](#-arquitetura-do-sistema)
- [Protocolos e Transportes MCP](#-protocolos-e-transportes-mcp)
- [Catálogo de Ferramentas (Tools)](#-catálogo-de-ferramentas-tools)
- [Base de Conhecimento Semântica (RAG / pgvector)](#-base-de-conhecimento-semântica-rag--pgvector)
- [Circuit Breakers & Resiliência](#-circuit-breakers--resiliência)
- [Rastreabilidade Distribuída (OpenTelemetry)](#-rastreabilidade-distribuída-opentelemetry)
- [Sessões Distribuídas (Redis)](#-sessões-distribuídas-redis)
- [Structured Logging (`log/slog`)](#-structured-logging-logslog)
- [Segurança Zero-Trust e Auditoria](#-segurança-zero-trust-e-auditoria)
- [Variáveis de Ambiente](#-variáveis-de-ambiente)
- [Como Executar](#-como-executar)
- [Testes e Validação](#-testes-e-validação)
- [Alinhamento com o Roadmap](#-alinhamento-com-o-roadmap)
- [Documentação Técnica](#-documentação-técnica)

---

## 🎯 Visão Geral e Propósito

Projetado especificamente para **Analistas de Suporte (Níveis 1 e 2)**, **SREs** e **Engenheiros de Software**, o `mcp-core` empodera agentes autônomos de IA para diagnosticar incidentes e bugs em segundos, sem a necessidade de intervenção humana manual em múltiplos consoles e ferramentas.

### Capacidades Centrais:

- 🔍 **Consulta de Logs Centralizados**: LogQL no Grafana Loki e arquivos locais/SSH com detecção inteligente de stacktraces.
- 📈 **Métricas de Infraestrutura**: Consultas instantâneas e temporais PromQL no Prometheus.
- 🎯 **Tracing de APM & Erros (Datadog)**: Busca de spans e traces com erros 5xx e exceptions via Datadog Trace Search API v2.
- 🚨 **Alertas de Infraestrutura (Zabbix)**: Coleta de triggers e alertas de alta severidade/desastre via JSON-RPC.
- 🌐 **Tracing Distribuído (OpenTelemetry)**: Rastreamento ponta a ponta em backends Jaeger e Grafana Tempo.
- 📋 **Meta-Tool Dossiê de Incidente**: Diagnóstico cruzado unificado agregando Logs (Loki), Métricas (Prometheus) e Runbooks (RAG) em 1 único roundtrip com execução concorrente.
- 🗄️ **Inspeção de Dados SQL Segura**: Descoberta de schema e execução de queries SELECT com guardrails estritos e mascaramento de PII (LGPD).
- 🧠 **RAG Multi-Tenant (pgvector)**: Busca semântica por similaridade de cosseno em runbooks, documentações e post-mortems passados.
- ⚡ **Descoberta Dinâmica de Integrações**: Informa à LLM exatamente quais ferramentas e integrações estão ativas para o tenant autenticado.

---

## 🏗️ Arquitetura do Sistema

O projeto adota uma arquitetura limpa e modular em Go:

```text
mcp-core/
├── cmd/
│   └── mcp-server/
│       └── main.go                         # Ponto de entrada, DI, bootstrapping de pools e servidores
├── internal/
│   ├── domain/
│   │   ├── engine.go                       # Interfaces Tool, Engine, Authenticator, SessionStore
│   │   └── messages.go                     # Estruturas JSON-RPC e MCP Spec
│   ├── usecase/
│   │   └── engine.go                       # MCPEngine: registro de tools, roteamento e execução
│   ├── tools/                              # Implementações concretas das ferramentas (com OTel spans e Circuit Breakers)
│   │   ├── loki.go                         # query_loki_logs (+ circuit breaker + OTel span)
│   │   ├── prometheus.go                   # query_prometheus (+ circuit breaker + OTel span)
│   │   ├── datadog.go                      # query_datadog_traces (+ circuit breaker + OTel span) [Fase 3]
│   │   ├── zabbix.go                       # get_zabbix_alerts (+ circuit breaker + OTel span) [Fase 3]
│   │   ├── otel_traces.go                  # query_otel_traces (+ circuit breaker + OTel span) [Fase 3]
│   │   ├── incident_dossier.go             # analyze_incident_context (Meta-Tool agregadora) [Fase 3]
│   │   ├── log_analyzer.go                 # analyze_log_file
│   │   ├── list_integrations.go            # list_integrations (Tool Discovery)
│   │   ├── sql_schema_discovery.go         # discover_sql_schema (+ circuit breaker)
│   │   ├── sql_query.go                    # query_sql_server (+ circuit breaker + OTel span)
│   │   └── rag.go                          # search_knowledge_base (+ OTel span)
│   ├── handler/                            # Adaptadores de transporte e entrada
│   │   ├── streamable.go                   # Streamable HTTP Handler (MCP 2025-03-26) + OTel root span
│   │   ├── sse.go                          # SSE Handler (MCP 2024-11-05)
│   │   ├── stdio.go                        # Stdio Handler (CLI / IDEs)
│   │   └── ingestion_grpc.go               # Ingestion gRPC Handler (porta 50052)
│   └── infrastructure/
│       ├── grpcclient/
│       │   ├── auth_client.go              # Cliente gRPC de autenticação (+ circuit breaker)
│       │   └── audit_logger.go             # Logger de auditoria transparente de chamadas MCP
│       ├── resilience/                     # Pacote de resiliência (Fase 4)
│       │   ├── circuitbreaker.go           # Factory NewCircuitBreaker (sony/gobreaker)
│       │   └── http_client.go              # ResilientHTTPClient com CB + otelhttp transport
│       ├── telemetry/
│       │   └── telemetry.go                # InitTracer() — OTLP gRPC exporter + W3C propagation
│       ├── session/
│       │   ├── session_store.go            # Interface e implementação in-memory de sessões
│       │   └── redis_session_store.go      # Sessões distribuídas via Redis (Fase 2)
│       ├── vectorstore/
│       │   └── postgres_vector_store.go    # Motor vetorial PostgreSQL com pgvector (<=>)
│       └── logreader/
│           ├── parser.go                   # Extração de metadados e contagem de severidade
│           ├── local_reader.go             # Leitura segura de logs locais com wildcard
│           └── ssh_reader.go               # Leitura e streaming remoto via SSH
```

---

## 📡 Protocolos e Transportes MCP

O `mcp-core` suporta três modalidades de transporte para máxima compatibilidade:

| Transporte | Endpoint / Canal | Especificação MCP | Caso de Uso |
| :--- | :--- | :--- | :--- |
| **Streamable HTTP** | `POST http://localhost:7000/mcp` | MCP 2025-03-26 | Clientes modernos e interfaces web remotas |
| **Legacy SSE** | `GET http://localhost:7000/sse` + `/message` | MCP 2024-11-05 | Clientes legados com Server-Sent Events |
| **Stdio** | `stdin` / `stdout` | MCP Standard | Integração local direta em IDEs (VS Code, Cursor, Claude Desktop) |

Além dos transportes MCP, o serviço expõe:
- 📥 **Ingestion Service gRPC (`:50052`)**: Ingestão e vetorização de documentos recebidos do `auth-api`.
- 🩺 **Health & Readiness (`:7000/health`, `:7000/ready`)**: Verificação de integridade para Kubernetes.

---

## 🛠️ Catálogo de Ferramentas (Tools)

### 1. `list_integrations` (Tool Discovery)
- **Finalidade**: Lista as integrações e ferramentas ativas configuradas para o Tenant no `auth-api`.
- **Uso pela IA**: Chamada inicial do agente para identificar se pode consultar Loki, Prometheus, SQL Server ou RAG.

### 2. `query_loki_logs`
- **Finalidade**: Consulta logs estruturados no Grafana Loki.
- **Parâmetros**: `query` (LogQL, ex: `{app="checkout"} |= "error"`), `limit` (max linhas), `minutes` (janela de tempo).
- **Credenciais**: Obtidas dinamicamente via gRPC `auth-api` por tenant.

### 3. `query_prometheus`
- **Finalidade**: Executa consultas instantâneas e temporais PromQL no Prometheus.
- **Parâmetros**: `query` (PromQL, ex: `rate(http_requests_total{status=~"5.."}[5m])`), `query_type` (`instant` ou `range`), `minutes`, `step`.

### 4. `analyze_log_file`
- **Finalidade**: Análise profunda de arquivos de log locais ou via **SSH Remoto**.
- **Parâmetros**: `log_path` (suporta wildcards como `*.log`), `max_lines`, `tail_mode`, `filter_level`.
- **Diferencial**: Detecção inteligente de stacktraces multi-linhas e sumarização de erros sem estourar o contexto da IA.
- **Segurança**: Regex rigoroso contra *Command Injection* e *Path Traversal*.

### 5. `discover_sql_schema`
- **Finalidade**: Mapeia schemas, tabelas, colunas, tipos de dados e chaves em instâncias Microsoft SQL Server.
- **LGPD & PII Awareness**: Colunas sensíveis (CPF, CNPJ, Email, etc.) são identificadas e marcadas com `is_pii: true` para alertar a LLM antes da query.

### 6. `query_sql_server`
- **Finalidade**: Execução de queries `SELECT` read-only no SQL Server de produção.
- **Guardrails Estritos**:
  - ✅ Apenas comandos `SELECT` permitidos (bloqueio de `UPDATE`, `DELETE`, `DROP`, `EXEC`, etc.).
  - ✅ Injeção automática de `WITH (NOLOCK)` em todas as tabelas.
  - ✅ Força `TOP N` (máximo 500 linhas) caso a consulta não limite resultados.
  - ✅ Injeção de `OPTION (MAXDOP 1)` para limitar uso de CPU.
  - ✅ Whitelist de tabelas configurada por tenant no `auth-api`.
  - ✅ Mascaramento automático de dados PII nos resultados retornados.

### 7. `discover_postgres_schema` & `query_postgres`
- **Finalidade**: Inspeção de schema e execução de queries `SELECT` read-only em instâncias **PostgreSQL**.
- **Guardrails & Conexão**:
  - ✅ Transação estritamente em modo `READ ONLY` e `statement_timeout = 10000;`.
  - ✅ Injeção automática de `LIMIT N` (padrão 100, máximo 500).
  - ✅ Suporte flexível a URL de conexão (`connection_url` / `database_url`) ou IP/Host + credenciais separadas.
  - ✅ Mascaramento automático de dados sensíveis PII/LGPD (CPF, CNPJ, Email, Telefone, Cartões).

### 8. `discover_mysql_schema` & `query_mysql`
- **Finalidade**: Inspeção de schema e execução de queries `SELECT` read-only em instâncias **MySQL**.
- **Guardrails & Conexão**:
  - ✅ Sessão em modo `TRANSACTION READ ONLY;` e `max_execution_time=10000;`.
  - ✅ Injeção automática de `LIMIT N` (máximo 500).
  - ✅ Suporte flexível a DSN/URL (`connection_url` / `database_url`) ou IP/Host + credenciais separadas.
  - ✅ Tratamento de backticks, isolamento de tabelas de sistema e proteção PII/LGPD.

### 9. `search_knowledge_base` (RAG)
- **Finalidade**: Busca semântica na base de conhecimento vetorial do tenant.
- **Parâmetros**: `query` (texto em linguagem natural), `limit` (top K resultados), `min_similarity` (score de corte).
- **Tecnologia**: Similaridade de cosseno via extensão `pgvector` (`<=>`).

### 8. `query_datadog_traces` (Fase 3)
- **Finalidade**: Consulta traces e spans de APM via Datadog Trace Search API v2 para identificar exceções, spans lentos e erros 5xx.
- **Parâmetros**: `service` (obrigatório), `status` (`error`/`ok`), `since_minutes`, `query` (filtros adicionais Datadog).
- **Resumo Estruturado**: Formata saída em árvore resumida de traces para economia de tokens no contexto da LLM.

### 9. `get_zabbix_alerts` (Fase 3)
- **Finalidade**: Busca triggers e alertas de infraestrutura no Zabbix (API JSON-RPC) com severidade configurável.
- **Parâmetros**: `min_severity` (2=Warning, 3=Average, 4=High, 5=Disaster), `host_group`, `limit`.
- **Autenticação**: Suporte a Bearer token (Zabbix 6.4+) e fallback legado via auth header/payload.

### 10. `query_otel_traces` (Fase 3)
- **Finalidade**: Consulta traces distribuídos em coletores e backends OpenTelemetry compatíveis com a API REST do Jaeger ou Grafana Tempo.
- **Parâmetros**: `service`, `operation`, `tags` (ex: `error=true`), `trace_id` (busca direta), `since_minutes`, `limit`.

### 11. `analyze_incident_context` (Meta-Tool — Fase 3)
- **Finalidade**: Orquestrador de diagnóstico rápido que dispara consultas concorrentes (`sync.WaitGroup` com timeout global de 10s) para:
  1. **Loki**: Erros recentes nos logs da aplicação.
  2. **Prometheus**: Taxa de erros 5xx e volumetria de requisições.
  3. **RAG**: Procedimentos operacionais, runbooks e incidentes passados.
- **Dossiê Unificado**: Agrega os dados em um relatório consolidado com fallback gracioso caso alguma integração não esteja configurada no tenant.

---

## 🧠 Base de Conhecimento Semântica (RAG / pgvector)

O `mcp-core` integra um motor vetorial nativo em PostgreSQL:
- **Tabela**: `knowledge_documents` com coluna `embedding vector(1536)` (ou dimensão configurável).
- **Isolamento**: Filtro obrigatório por `tenant_id` em todas as buscas vetoriais.
- **Auto-Migrate**: Criação automática da extensão `vector` e dos índices `ivfflat` ou `hnsw` na inicialização do serviço.
- **Ingestão gRPC**: Receptor de chunks e embeddings processados pelo `auth-api`.

---

## ⚡ Circuit Breakers & Resiliência

Implementado na **Fase 4 do Roadmap**, o `mcp-core` protege todos os clientes externos com **circuit breakers** usando a biblioteca [`sony/gobreaker`](https://github.com/sony/gobreaker):

### Comportamento do Circuit Breaker

| Parâmetro | Valor Padrão | Descrição |
| :--- | :--- | :--- |
| **MaxConsecutiveFailures** | 3 | Número de falhas consecutivas para abrir o circuito |
| **Timeout (Open → Half-Open)** | 30s | Tempo para tentar reconexão após abertura |
| **Detecção de falha HTTP** | Status ≥ 500 | Respostas 5xx contam como falha |

### Clientes Protegidos

| Cliente | Arquivo | Tipo de Proteção |
| :--- | :--- | :--- |
| **Loki HTTP** | [`tools/loki.go`](internal/tools/loki.go) | `ResilientHTTPClient` — falha imediata se Loki estiver fora |
| **Prometheus HTTP** | [`tools/prometheus.go`](internal/tools/prometheus.go) | `ResilientHTTPClient` — falha imediata se Prometheus estiver fora |
| **Datadog APM** | [`tools/datadog.go`](internal/tools/datadog.go) | `ResilientHTTPClient` — proteção na Trace Search API v2 |
| **Zabbix API** | [`tools/zabbix.go`](internal/tools/zabbix.go) | `ResilientHTTPClient` — proteção no JSON-RPC de triggers |
| **OpenTelemetry Backend** | [`tools/otel_traces.go`](internal/tools/otel_traces.go) | `ResilientHTTPClient` — proteção em consultas Jaeger/Tempo |
| **SQL Server** | [`infrastructure/sqlclient/connection.go`](internal/infrastructure/sqlclient/connection.go) | Circuit breaker por host/porta |
| **Auth gRPC** | [`infrastructure/grpcclient/auth_client.go`](internal/infrastructure/grpcclient/auth_client.go) | CB em todas as operações (`Validate`, `Authorize`, `Log`) |

Quando o circuito está **aberto**, a ferramenta retorna imediatamente uma mensagem amigável para a LLM informando a indisponibilidade temporária do serviço, sem consumir timeouts de 30s.

---

## 🔍 Rastreabilidade Distribuída (OpenTelemetry)

Implementado na **Fase 4 do Roadmap**, o `mcp-core` incorpora rastreabilidade distribuída completa usando **OpenTelemetry** com propagação W3C `traceparent`:

### Instrumentação

| Camada | Tipo | Span / Atributos |
| :--- | :--- | :--- |
| **Streamable HTTP Handler** | Span raiz | `mcp.request` — `mcp.method`, `mcp.tenant_id`, `mcp.session_id`, `mcp.tool_name` |
| **Tool: Loki** | Child span | `tool.loki.query` — `tool.query`, `tool.limit`, `tool.since_minutes` |
| **Tool: Prometheus** | Child span | `tool.prometheus.query` — `tool.query`, `tool.since_minutes`, `tool.step` |
| **Tool: Datadog** | Child span | `tool.datadog.query_traces` — `tool.service`, `tool.status`, `tool.since_minutes` |
| **Tool: Zabbix** | Child span | `tool.zabbix.get_alerts` — `tool.min_severity`, `tool.host_group`, `tool.limit` |
| **Tool: OTel Traces** | Child span | `tool.otel_traces.query` — `tool.service`, `tool.operation`, `tool.trace_id` |
| **Tool: Incident Dossier** | Child span | `tool.incident_dossier.analyze` — `tool.service_name`, `tool.time_range_minutes` |
| **Tool: SQL Query** | Child span | `tool.sql.query` — `tool.query`, `tool.max_rows` |
| **Tool: RAG** | Child span | `tool.rag.search` — `tool.query`, `tool.limit` |
| **HTTP Client** | Transport | `otelhttp.NewTransport` — propagação automática de `traceparent` |
| **gRPC Client (Auth)** | Stats handler | `otelgrpc.NewClientHandler()` — spans de chamadas gRPC |
| **gRPC Server (Ingestion)** | Stats handler | `otelgrpc.NewServerHandler()` — spans de ingestão |

### Exporter e Backend

- **Exporter**: OTLP gRPC (`otlptracegrpc`)
- **Backend**: Jaeger (all-in-one) com receiver OTLP na porta `4317` e UI na porta `16686`
- **Propagação**: W3C TraceContext + Baggage (composited propagator)
- **Variável de ambiente**: `OTEL_EXPORTER_OTLP_ENDPOINT` (default: `jaeger:4317`)

### Fluxo de um Trace Completo

```
mcp-core (mcp.request) → tool.loki.query → otelhttp (Loki HTTP) → auth-api (gRPC authorize)
```

Todos os spans são correlacionados pelo mesmo `trace_id`, permitindo rastrear uma requisição MCP desde o handler HTTP até as chamadas externas no Jaeger UI.

---

## ⚡ Sessões Distribuídas (Redis)

Implementado como parte da **Fase 2 do Roadmap** ([PLAN-mcp-performance](../docs/PLAN-mcp-performance.md)), o `mcp-core` desacoplou totalmente o gerenciamento de sessões do protocolo Streamable HTTP, migrando de um `map[string]*StreamableSession` local em memória para uma arquitetura distribuída via Redis com fallback automático.

### Contrato `domain.SessionStore`

O repositório de sessões é abstraído pela interface `SessionStore` definida em [`domain/session.go`](internal/domain/session.go):

```go
type SessionStore interface {
    CreateSession(ctx context.Context, session *Session, ttl time.Duration) error
    GetSession(ctx context.Context, sessionID string) (*Session, error)
    TouchSession(ctx context.Context, sessionID string, ttl time.Duration) error
    DeleteSession(ctx context.Context, sessionID string) error
}
```

### Implementações Disponíveis

| Implementação | Arquivo | Uso |
| :--- | :--- | :--- |
| **`RedisSessionStore`** | [`infrastructure/session/redis_session_store.go`](internal/infrastructure/session/redis_session_store.go) | Produção — sessões distribuídas com TTL auto-renovável |
| **`MemorySessionStore`** | [`infrastructure/session/redis_session_store.go`](internal/infrastructure/session/redis_session_store.go) | Testes e desenvolvimento local sem Redis |

### Esquema de Chaves Redis e TTL

| Chave Redis | Tipo | TTL | Descrição |
| :--- | :--- | :--- | :--- |
| `mcp:session:{session_id}` | Hash/JSON | **30 minutos** | Dados da sessão Streamable (`tenant_id`, `api_key`, `created_at`, `last_seen`) |

### Comportamento de Fallback e Resiliência

O `RedisSessionStore` implementa **fallback automático transparente** para armazenamento em memória:

- Se o `*redis.Client` for `nil` (Redis indisponível no boot), todas as operações delegam silenciosamente para o `MemorySessionStore` interno.
- Se uma operação de escrita/leitura no Redis falhar em runtime, o store registra um warning via `slog.Warn` e delega ao fallback sem retornar erro ao chamador.
- A cada request, `TouchSession` renova o TTL da sessão no Redis, evitando expiração de sessões ativas durante investigações longas de diagnóstico.

### Benefícios Alcançados

1. **Escalabilidade horizontal** do `mcp-core` em múltiplos pods Kubernetes sem necessidade de sticky sessions ou afinidade de IP.
2. **Persistência de sessão** entre reinicializações de containers — uma sessão criada no Pod A sobrevive ao restart e é recuperada pelo Pod B.
3. **Zero downtime** em caso de falha do Redis — o fallback in-memory garante continuidade do serviço (com a limitação de afinidade de pod durante a indisponibilidade).

---

## 📝 Structured Logging (`log/slog`)

Implementado na **Fase 2** ([PLAN-mcp-performance - T.4.1 e T.4.2](../docs/PLAN-mcp-performance.md)), todo o sistema de logs do `mcp-core` foi migrado de chamadas `fmt.Printf` / `log.Println` para o pacote padrão `log/slog` do Go:

- **Formato JSON** em produção para ingestão direta em stacks de observabilidade (Grafana Loki, Elasticsearch).
- **Formato Text** colorido em desenvolvimento local para legibilidade.
- **Campos contextuais obrigatórios** em todos os logs de caminhos críticos:
  - `tenant_id` — identificação do tenant da requisição.
  - `session_id` — ID da sessão MCP Streamable ativa.
  - `tool_name` — nome da ferramenta executada.
  - `duration_ms` — latência total de execução da tool.

---

## 🔒 Segurança Zero-Trust e Auditoria

1. **Autorização Dinâmica**: Nenhuma credencial de banco ou observabilidade é gravada no `mcp-core`. A cada requisição, as credenciais são solicitadas ao `auth-api` via gRPC e mantidas em memória apenas pelo tempo de execução.
2. **Auditoria Transparente**: O interceptor `MCPAuditLogger` envia assincronamente os dados de cada chamada MCP (`tenant_id`, `tool_name`, `status`, `duration_ms`, `input_args`) para persistência no `auth-api`.
3. **Isolamento de Processos**: Comandos SSH e leituras de arquivos são sanitizados contra caracteres de escape e argumentos perigosos.

---

## ⚙️ Variáveis de Ambiente

| Variável              | Descrição                                                 | Valor Padrão                                                                 |
|-----------------------|-----------------------------------------------------------|------------------------------------------------------------------------------|
| `AUTH_API_HOST`       | Host do serviço `auth-api` (gRPC)                        | `localhost`                                                                  |
| `AUTH_API_PORT`       | Porta gRPC do `auth-api`                                  | `50051`                                                                      |
| `DB_URL`              | Conexão PostgreSQL com `pgvector`                         | `postgres://mcp_user:mcp_local_pass@localhost:5432/mcp_db?sslmode=disable`   |
| `REDIS_ADDR`          | Endereço do Redis para sessões distribuídas               | `localhost:6379`                                                             |
| `REDIS_PASSWORD`      | Senha do Redis                                            | `""`                                                                         |
| `INGESTION_GRPC_ADDR` | Endereço de escuta do servidor gRPC de Ingestão RAG       | `:50052`                                                                     |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Endpoint do coletor OTLP para tracing (Jaeger/Tempo) | `jaeger:4317`                                                        |

---

## 🚀 Como Executar

### 1. Dependências
```bash
go mod tidy
```

### 2. Execução Local
```bash
cd mcp-core
go run cmd/mcp-server/main.go
```

Saída esperada:
```text
🔗 Conectando ao Auth gRPC em: localhost:50051
🔌 Conectando ao Postgres: postgres://...
🧠 Executando AutoMigrate no banco de dados vetorial...
✅ Banco de dados vetorial (pgvector) inicializado com sucesso!
📥 Ingestion Service (gRPC) ouvindo em :50052...
🚀 Servidor MCP rodando na porta 7000 ...
  → Streamable HTTP: http://localhost:7000/mcp
  → Legacy SSE:      http://localhost:7000/sse
  → Ingestion gRPC:  :50052
```

---

## 🧪 Testes e Validação

```bash
# Executar todos os testes com detecção de concorrência/race
go test ./... -race -v
```

---

## 🗺️ Alinhamento com o Roadmap

Conforme detalhado no [ROADMAP-backend.md](../ROADMAP-backend.md) e no plano de execução [PLAN-mcp-performance.md](../docs/PLAN-mcp-performance.md):

- ✅ **Fase 1 (Segurança & Deep Health Probes)** — Concluída:
  - **Deep Readiness Probe**: Endpoint `/ready` implementado em [`handler/health_handler.go`](internal/handler/health_handler.go), validando ativamente o canal gRPC do `auth-api` (`auth.CheckHealth`), conectividade Postgres pgvector (`vectorStore.Ping`) e Redis com respostas HTTP 200/503 e payload JSON estruturado.
  - **Liveness Probe**: Endpoint `/health` para validação de ciclo de vida do processo em orquestradores Kubernetes.
- ✅ **Fase 2 (Performance, Sessões Distribuídas & Structured Logging)** — Concluída:
  - **T.1.3**: Dependência `github.com/redis/go-redis/v9` adicionada ao `go.mod`.
  - **T.3.1**: Interface `domain.SessionStore` criada em [`domain/session.go`](internal/domain/session.go) com contrato `CreateSession`, `GetSession`, `TouchSession`, `DeleteSession`.
  - **T.3.2**: Implementação `RedisSessionStore` em [`infrastructure/session/redis_session_store.go`](internal/infrastructure/session/redis_session_store.go) com fallback automático para `MemorySessionStore`, renovação de TTL via `TouchSession` e serialização JSON.
  - **T.3.3**: `StreamableHTTPHandler` refatorado em [`handler/streamable.go`](internal/handler/streamable.go) para receber `domain.SessionStore` via injeção de dependência, eliminando o mapa local `map[string]*StreamableSession`.
  - **T.4.1**: Logger global `slog` configurado com handler JSON (produção) e Text (desenvolvimento).
  - **T.4.2**: Todas as chamadas `fmt.Printf` e `log.Println` migradas para `slog.InfoContext`, `slog.WarnContext` e `slog.ErrorContext` com campos contextuais (`tenant_id`, `session_id`, `tool_name`, `duration_ms`).
- ✅ **Fase 3 (Expansão do Catálogo de Ferramentas & Cognição Ativa)** — Concluída:
  - **T.3.1 (`query_datadog_traces`)**: Struct `DatadogTool` em [`tools/datadog.go`](internal/tools/datadog.go) com busca via Datadog Trace Search API v2 (`POST /api/v2/spans/events/search`), extração de spans com erro e exceções, formatação em árvore resumida para otimização de contexto e integração com Circuit Breaker + OTel span (`tool.datadog.query_traces`).
  - **T.3.2 (`get_zabbix_alerts`)**: Struct `ZabbixTool` em [`tools/zabbix.go`](internal/tools/zabbix.go) com chamadas JSON-RPC (`trigger.get`), suporte a autenticação Bearer (Zabbix 6.4+) e fallback legado, formatação com host, severidade e duração, e integração com Circuit Breaker + OTel span (`tool.zabbix.get_alerts`).
  - **T.3.3 (`query_otel_traces`)**: Struct `OTelTracesTool` em [`tools/otel_traces.go`](internal/tools/otel_traces.go) compatível com Jaeger REST API e Grafana Tempo API, com busca por serviço, operação, tags e por `traceID` direto, e integração com Circuit Breaker + OTel span (`tool.otel_traces.query`).
  - **T.3.4 (`analyze_incident_context`)**: Struct `IncidentDossierTool` em [`tools/incident_dossier.go`](internal/tools/incident_dossier.go) agregando Loki (logs de erros), Prometheus (taxa de erro 5xx) e RAG (runbooks históricos) em um **Dossiê Unificado de Incidente**, com execução concorrente via goroutines e `sync.WaitGroup`, timeout global de 10s e fallback gracioso para ferramentas não configuradas.
  - **T.3.5 (Registro & Wiring)**: Registro das 4 novas ferramentas no engine MCP no `main.go`.
  - **Testes Unitários**: Cobertura completa com mocks HTTP/JSON-RPC em `datadog_test.go`, `zabbix_test.go`, `otel_traces_test.go` e `incident_dossier_test.go`.
- ✅ **Fase 4 (Resiliência, Rastreabilidade & Governança)** — Concluída:
  - **Circuit Breakers (`sony/gobreaker`)**: Pacote `infrastructure/resilience/` com `ResilientHTTPClient`. Proteção em Loki, Prometheus, SQL Server e Auth gRPC Client com fail-fast após 3 falhas consecutivas.
  - **OpenTelemetry (Tracing W3C)**: Pacote `infrastructure/telemetry/` com `InitTracer()` (OTLP gRPC exporter). Span raiz `mcp.request` no Streamable Handler. Child spans nas ferramentas individuais. Propagação automática de `traceparent` via `otelhttp.NewTransport`.
  - **Middlewares OTel**: `otelgrpc.NewClientHandler()` no cliente gRPC Auth. `otelgrpc.NewServerHandler()` no servidor gRPC de Ingestão. `otelhttp.NewHandler()` no mux HTTP.
  - **Testes unitários**: Circuit breaker (abertura → half-open → fechamento) e `ResilientHTTPClient` com detecção de 5xx.

---

## 📚 Documentação Técnica

- [Arquitetura do Sistema](./docs/ARCHITECTURE.md)
- [Integração SSH Remota](./docs/SSH_INTEGRATION.md)
- [Integração SQL Server & Guardrails](./docs/SQL_SERVER_INTEGRATION.md)
- [Especificação da API MCP](./docs/API_SPEC.md)
- [Roadmap Geral do Backend](../ROADMAP-backend.md)

---

## 📄 Licença

MIT

