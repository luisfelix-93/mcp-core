# PLAN: SQL Server Read-Only MCP Tool

## Visão Geral

Implementar duas novas ferramentas MCP (`discover_sql_schema` e `query_sql_server`) no `mcp-core` que permitem à LLM consultar dados em um **SQL Server de produção** de forma **somente-leitura**, **segura** e **em conformidade com LGPD**. O design segue a abordagem **Hybrid** (schema discovery + queries com guardrails pesados).

```
┌──────────────┐    MCP (SSE/Stdio)    ┌──────────────┐    gRPC     ┌──────────────┐
│  IDE Agent   │ ──────────────────────>│   mcp-core   │ ──────────>│   auth-api   │
│ (Claude, etc)│ <──────────────────────│  (Go Server) │ <──────────│  (Tenant DB) │
└──────────────┘   Resultado (masked)   └──────┬───────┘  SQLConfig  └──────────────┘
                                               │            + whitelist
                                               ▼            + PII rules
                                    ┌─────────────────────┐
                                    │  SQL Server (Prod)   │
                                    │  READ UNCOMMITTED    │
                                    │  db_datareader only  │
                                    └─────────────────────┘
```

## Tipo de Projeto
**BACKEND / MCP TOOLING** (Golang)

---

## ✅ Decisões Confirmadas pelo Usuário

| # | Decisão | Resposta do Usuário |
|---|---------|---------------------|
| 1 | **Escopo de tabelas** | **Whitelist via auth-api** — a config retorna `allowed_tables` |
| 2 | **Formato de output** | **Ambos** — LLM escolhe via parâmetro `output_format` (JSON ou Markdown) |
| 3 | **Stored Procedures** | **Somente SELECT** nesta fase |
| 4 | **Múltiplos bancos** | **Sim** — tenant configura N databases, auth-api envia as credenciais do banco correto |
| 5 | **LGPD/PII** | **Imprescindível** — pipeline de mascaramento obrigatório antes de retornar dados à LLM |

---

## Critérios de Sucesso

| # | Critério | Métrica |
|---|----------|---------|
| 1 | Tools registradas e funcionais | `tools/list` retorna `discover_sql_schema` e `query_sql_server` |
| 2 | Schema discovery retorna metadados | Colunas, tipos, índices, row count estimado |
| 3 | Query execution com guardrails | NOLOCK injetado, TOP N forçado, timeout respeitado |
| 4 | Bloqueio de comandos non-SELECT | UPDATE/DELETE/DROP/etc rejeitados antes de chegar ao banco |
| 5 | **Whitelist de tabelas** | Query em tabela fora da whitelist é **rejeitada** |
| 6 | **LGPD: PII mascarada** | CPF, email, telefone, nomes mascarados no resultado |
| 7 | Integração auth-api | Config SQL + whitelist + PII rules obtidas via `AuthorizeAndParseConfig` |
| 8 | Zero impacto em produção | MAXDOP 1, READ UNCOMMITTED, timeout 10s, max 2 conexões |
| 9 | Output dual | LLM escolhe JSON ou Markdown table |

## Stack Tecnológico

| Componente | Tecnologia | Justificativa |
|------------|------------|---------------|
| Linguagem | **Go 1.25** | Consistência com `mcp-core` existente |
| Driver SQL | **`github.com/microsoft/go-mssqldb`** | Driver oficial Microsoft para Go, suporte TLS, SQL Auth |
| Protocolo MCP | **JSON-RPC** (SSE + Stdio + Streamable HTTP) | Infra já implementada em `internal/handler` |
| Auth | **gRPC** via `auth-api` | Padrão `AuthorizeAndParseConfig` existente |

---

## Contrato auth-api: Integração `sql_server`

O `auth-api` deve retornar o seguinte JSON quando `toolName = "sql_server"`:

```json
{
  "sql_host": "10.0.1.50",
  "sql_port": 1433,
  "sql_database": "ERP_Production",
  "sql_user": "mcp_readonly",
  "sql_pass": "***",
  "allowed_tables": [
    "dbo.Orders",
    "dbo.OrderItems",
    "dbo.Products",
    "dbo.Logs",
    "audit.EventLog"
  ],
  "pii_columns": [
    "cpf", "cnpj", "email", "telefone", "phone",
    "nome", "name", "endereco", "address",
    "rg", "cep", "zip_code"
  ]
}
```

### Campos:

| Campo | Tipo | Obrigatório | Descrição |
|-------|------|-------------|-----------|
| `sql_host` | string | ✅ | Host ou IP do SQL Server |
| `sql_port` | int | ✅ | Porta (default 1433) |
| `sql_database` | string | ✅ | Nome do database alvo |
| `sql_user` | string | ✅ | Usuário SQL (deve ter apenas `db_datareader`) |
| `sql_pass` | string | ✅ | Senha do usuário SQL |
| `allowed_tables` | []string | ✅ | Lista de tabelas permitidas (formato `schema.table`) |
| `pii_columns` | []string | ❌ | Override de nomes de colunas PII (complementa detecção automática) |

> **Multi-database:** Quando o tenant tiver acesso a N databases, o `auth-api` será responsável por rotear as credenciais do banco correto. O MCP sempre recebe o config de **um** database por chamada. A lógica de seleção de database ficará no `auth-api` em fase futura.

---

## Estrutura de Arquivos

```
mcp-core/
├── internal/
│   ├── domain/
│   │   ├── mcp.go                         # (existente) Interface Tool
│   │   └── auth.go                        # (existente) Interface Authenticator
│   ├── tools/
│   │   ├── loki.go                        # (existente)
│   │   ├── config_parser.go               # (existente) AuthorizeAndParseConfig
│   │   ├── sql_schema_discovery.go        # 🆕 Tool: discover_sql_schema
│   │   └── sql_query.go                   # 🆕 Tool: query_sql_server
│   ├── infrastructure/
│   │   ├── grpcclient/
│   │   │   └── auth_client.go             # (existente)
│   │   └── sqlclient/
│   │       ├── connection.go              # 🆕 Connection manager (pool, timeouts)
│   │       ├── sanitizer.go               # 🆕 SQL sanitizer (guardrail pipeline)
│   │       ├── sanitizer_test.go          # 🆕 Testes do sanitizer
│   │       ├── pii_masker.go              # 🆕 LGPD: PII masking pipeline
│   │       └── pii_masker_test.go         # 🆕 Testes do PII masker
│   ├── usecase/
│   │   └── engine.go                      # (existente) Registro de tools
│   └── handler/                           # (existente, sem alterações)
├── cmd/
│   └── mcp-server/
│       └── main.go                        # (modificar) Registrar novas tools
├── docs/
│   └── SQL_SERVER_INTEGRATION.md          # 🆕 Documentação do contrato auth-api
└── go.mod                                 # (modificar) Adicionar go-mssqldb
```

---

## Tarefas (Task Breakdown)

### Fase 1: Fundação — Sanitizer + Connection + PII Masker

#### TASK-1.1: SQL Sanitizer (Guardrail Pipeline)
- **Agent:** `backend-specialist`
- **Skills:** `clean-code`, `database-design`
- **Prioridade:** P0 (Bloqueio para tudo)
- **Deps:** Nenhuma

**OUTPUT →** `internal/infrastructure/sqlclient/sanitizer.go`

```go
type SanitizeResult struct {
    Query       string
    WasModified bool
    Warnings    []string
}

// Sanitize valida e injeta guardrails de produção
func Sanitize(rawSQL string, maxRows int, allowedTables []string) (*SanitizeResult, error)
```

**Pipeline de Sanitização (em ordem):**

| Step | Guardrail | Ação |
|------|-----------|------|
| 1 | **Statement Whitelist** | Só aceita `SELECT` (após trim/upper). Rejeita `UPDATE`, `DELETE`, `INSERT`, `DROP`, `ALTER`, `EXEC`, `EXECUTE`, `TRUNCATE`, `MERGE`, `CREATE`, `GRANT`, `REVOKE` |
| 2 | **Multi-statement Block** | Rejeita se contiver `;` |
| 3 | **Dangerous Keywords** | Rejeita se contiver `xp_`, `sp_`, `OPENROWSET`, `OPENDATASOURCE`, `INTO`, `WAITFOR` |
| 4 | **Table Whitelist** | Extrai nomes de tabelas do `FROM`/`JOIN` e valida contra `allowedTables`. Rejeita se qualquer tabela não estiver na whitelist |
| 5 | **TOP N Injection** | Se query não contém `TOP`, injeta `TOP {maxRows}` após `SELECT` |
| 6 | **NOLOCK Hint** | Injeta `WITH (NOLOCK)` após cada tabela no `FROM`/`JOIN` |
| 7 | **Execution Hints** | Appenda `OPTION (MAXDOP 1)` ao final |

- **VERIFY →** `sanitizer_test.go` com table-driven tests:
  - ✅ `SELECT * FROM dbo.Orders` (na whitelist) → aceita
  - ✅ `SELECT TOP 10 ...` → aceita, não duplica TOP
  - ❌ `SELECT * FROM dbo.Secrets` (fora da whitelist) → rejeita
  - ❌ `UPDATE Orders SET ...` → rejeita
  - ❌ `SELECT ...; DROP TABLE ...` → rejeita
  - ❌ `EXEC sp_executesql ...` → rejeita
  - ❌ `SELECT * FROM OPENROWSET(...)` → rejeita
  - ✅ `SELECT o.Id FROM dbo.Orders o JOIN dbo.Items i ON ...` → valida ambas tabelas
  - ✅ CTE: `WITH cte AS (SELECT ... FROM dbo.Orders) SELECT ...` → aceita

---

#### TASK-1.2: PII Masker (LGPD Compliance)
- **Agent:** `backend-specialist`
- **Skills:** `clean-code`, `database-design`
- **Prioridade:** P0
- **Deps:** Nenhuma (paralelo com TASK-1.1)

**OUTPUT →** `internal/infrastructure/sqlclient/pii_masker.go`

```go
type PIIMaskerConfig struct {
    // Nomes de colunas configurados pelo tenant como PII
    ConfiguredPIIColumns []string
}

type PIIMasker struct {
    config PIIMaskerConfig
}

func NewPIIMasker(config PIIMaskerConfig) *PIIMasker

// MaskResults percorre os resultados e mascara valores de colunas PII
func (m *PIIMasker) MaskResults(rows []map[string]any, columns []string) []map[string]any
```

**Estratégia de detecção em 2 camadas:**

| Camada | Método | Exemplos |
|--------|--------|----------|
| 1. **Column-name heuristic** | Match case-insensitive em nomes de colunas conhecidos como PII | `cpf`, `cnpj`, `email`, `telefone`, `phone`, `celular`, `nome`, `name`, `sobrenome`, `last_name`, `first_name`, `endereco`, `address`, `rg`, `cep`, `zip_code`, `birth_date`, `data_nascimento`, `senha`, `password` |
| 2. **Tenant override** | Lista `pii_columns` do config auth-api | Qualquer nome customizado que o tenant definir |

**Regras de mascaramento:**

| Tipo | Antes | Depois |
|------|-------|--------|
| CPF | `123.456.789-00` | `***.***.789-**` |
| CNPJ | `12.345.678/0001-00` | `**.***.678/****-**` |
| Email | `joao@empresa.com` | `j***@e*****.com` |
| Telefone | `(11) 98765-4321` | `(11) ****-4321` |
| Nome | `João da Silva` | `J*** da S****` |
| Genérico (fallback) | `qualquer valor` | `***MASKED***` |

> **Princípio:** Na dúvida, mascara. É preferível mascarar um dado não-sensível do que expor um dado sensível.

- **VERIFY →** `pii_masker_test.go` com table-driven tests:
  - ✅ Coluna `cpf` → valor mascarado no formato `***.***.789-**`
  - ✅ Coluna `email` → `j***@e*****.com`
  - ✅ Coluna `nome_completo` → detectado por heurística (`nome`)
  - ✅ Coluna `custom_field` no `pii_columns` do tenant → mascarado
  - ✅ Coluna `OrderId` → NÃO mascarado (não é PII)
  - ✅ Coluna com valor `nil` → permanece `nil`

---

#### TASK-1.3: SQL Connection Manager
- **Agent:** `backend-specialist`
- **Skills:** `clean-code`, `database-design`
- **Prioridade:** P0
- **Deps:** Nenhuma (paralelo com TASK-1.1, 1.2)

**OUTPUT →** `internal/infrastructure/sqlclient/connection.go`

```go
type SQLServerConfig struct {
    Host          string   `json:"sql_host"`
    Port          int      `json:"sql_port"`
    Database      string   `json:"sql_database"`
    Username      string   `json:"sql_user"`
    Password      string   `json:"sql_pass"`
    AllowedTables []string `json:"allowed_tables"`
    PIIColumns    []string `json:"pii_columns"`
}

type SQLClient struct {
    config SQLServerConfig
}

func NewSQLClient(config SQLServerConfig) *SQLClient

// Connect cria uma conexão efêmera com guardrails
func (c *SQLClient) Connect(ctx context.Context) (*sql.DB, error)

// QueryRows executa query sanitizada e retorna resultados
func (c *SQLClient) QueryRows(ctx context.Context, query string) ([]map[string]any, []string, error)
// Retorna: rows, columnNames, error

// QuerySchema consulta sys.columns/sys.indexes para metadados
func (c *SQLClient) QuerySchema(ctx context.Context, tableName string, schemaName string) (*TableSchema, error)

// ListTables lista tabelas do banco filtradas pela whitelist
func (c *SQLClient) ListTables(ctx context.Context, allowedTables []string) ([]TableInfo, error)
```

**Connection String Guardrails:**
```
sqlserver://user:pass@host:port?database=db
    &connection+timeout=5
    &dial+timeout=5
    &encrypt=true
    &TrustServerCertificate=true
    &app+name=mcp-readonly
    &pool+size=2
```

- **VERIFY →** Compila sem erro, connection string bem formada

---

#### TASK-1.4: Adicionar dependência `go-mssqldb`
- **Agent:** `backend-specialist`
- **Prioridade:** P0
- **Deps:** Nenhuma
- **OUTPUT →** `go get github.com/microsoft/go-mssqldb`
- **VERIFY →** `go mod tidy` sem erros

---

### Fase 2: Tools MCP — Schema Discovery + Query Execution

#### TASK-2.1: Tool `discover_sql_schema`
- **Agent:** `backend-specialist`
- **Skills:** `mcp-builder`, `clean-code`
- **Prioridade:** P1
- **Deps:** TASK-1.3, TASK-1.4

**OUTPUT →** `internal/tools/sql_schema_discovery.go` implementando `domain.Tool`

```go
Name()        → "discover_sql_schema"
Description() → "Descobre o schema de uma tabela ou view no SQL Server.
                 Retorna colunas, tipos de dados, índices e contagem estimada de linhas.
                 Use ANTES de executar queries para saber os nomes exatos das colunas.
                 Quando nenhuma tabela for informada, lista todas as tabelas permitidas.
                 NOTA: Colunas marcadas como PII terão seus valores mascarados nos resultados
                 do query_sql_server — use essa informação ao interpretar resultados."

GetInputSchema() → {
    "table_name":    string  (opcional — se omitido, lista tabelas permitidas)
    "schema_name":   string  (opcional, default "dbo")
    "output_format": string  (opcional: "json" | "markdown", default "json")
}
```

**Queries internas (ultra-leves, leem apenas `sys.*`):**

1. **Listar tabelas** (filtra pela whitelist do config):
```sql
SELECT s.name AS schema_name, t.name AS table_name,
       p.rows AS row_count_estimate
FROM sys.tables t
INNER JOIN sys.schemas s ON t.schema_id = s.schema_id
INNER JOIN sys.partitions p ON t.object_id = p.object_id AND p.index_id IN (0,1)
WHERE s.name + '.' + t.name IN (@allowed_list)
ORDER BY s.name, t.name
```

2. **Detalhe de tabela** (colunas + índices + marcação PII):
```sql
-- Colunas
SELECT c.name, ty.name AS type_name, c.max_length, c.is_nullable, c.is_identity
FROM sys.columns c
INNER JOIN sys.types ty ON c.user_type_id = ty.user_type_id
WHERE c.object_id = OBJECT_ID(@schema + '.' + @table)
ORDER BY c.column_id

-- Índices (top 10)
SELECT TOP 10 i.name, i.type_desc, i.is_unique, i.is_primary_key,
       STRING_AGG(col.name, ', ') AS columns
FROM sys.indexes i
INNER JOIN sys.index_columns ic ON i.object_id = ic.object_id AND i.index_id = ic.index_id
INNER JOIN sys.columns col ON ic.object_id = col.object_id AND ic.column_id = col.column_id
WHERE i.object_id = OBJECT_ID(@schema + '.' + @table) AND i.name IS NOT NULL
GROUP BY i.name, i.type_desc, i.is_unique, i.is_primary_key
```

> A tool **marca colunas PII** na resposta para que a LLM saiba quais colunas terão valores mascarados.

**Formato de saída JSON:**
```json
{
  "table": "Orders",
  "schema": "dbo",
  "estimated_rows": 1250000,
  "columns": [
    {"name": "OrderId", "type": "int", "nullable": false, "identity": true, "is_pii": false},
    {"name": "CustomerName", "type": "varchar(200)", "nullable": true, "identity": false, "is_pii": true},
    {"name": "Email", "type": "varchar(100)", "nullable": true, "identity": false, "is_pii": true},
    {"name": "Status", "type": "varchar(50)", "nullable": true, "identity": false, "is_pii": false}
  ],
  "indexes": [
    {"name": "PK_Orders", "type": "CLUSTERED", "unique": true, "primary": true, "columns": "OrderId"}
  ],
  "pii_notice": "Colunas marcadas com is_pii=true terão valores mascarados nos resultados de query_sql_server."
}
```

**Formato de saída Markdown:**
```markdown
## 📊 Schema: dbo.Orders (~1.250.000 linhas)

### Colunas
| Nome | Tipo | Nullable | Identity | PII |
|------|------|----------|----------|-----|
| OrderId | int | ❌ | ✅ | - |
| CustomerName | varchar(200) | ✅ | ❌ | 🔒 |
| Email | varchar(100) | ✅ | ❌ | 🔒 |
| Status | varchar(50) | ✅ | ❌ | - |

### Índices
| Nome | Tipo | Unique | PK | Colunas |
|------|------|--------|----|---------|
| PK_Orders | CLUSTERED | ✅ | ✅ | OrderId |

> ⚠️ Colunas com 🔒 (PII) terão valores mascarados no query_sql_server.
```

- **VERIFY →** Compila, tabelas fora da whitelist não aparecem, colunas PII marcadas

---

#### TASK-2.2: Tool `query_sql_server`
- **Agent:** `backend-specialist`
- **Skills:** `mcp-builder`, `clean-code`, `database-design`
- **Prioridade:** P1
- **Deps:** TASK-1.1, TASK-1.2, TASK-1.3, TASK-1.4

**OUTPUT →** `internal/tools/sql_query.go` implementando `domain.Tool`

```go
Name()        → "query_sql_server"
Description() → "Executa uma consulta SELECT read-only no SQL Server de produção.
                 IMPORTANTE: Use discover_sql_schema ANTES para conhecer as colunas disponíveis.
                 A query será automaticamente protegida com NOLOCK, TOP limit e timeout.
                 APENAS SELECT é permitido — qualquer outro comando será rejeitado.
                 Tabelas fora da whitelist do tenant serão bloqueadas.
                 Colunas com dados pessoais (LGPD) terão valores mascarados automaticamente."

GetInputSchema() → {
    "query":         string  (REQUIRED — query SELECT SQL)
    "max_rows":      int     (opcional, default 100, max 500)
    "output_format": string  (opcional: "json" | "markdown", default "json")
}
```

**Fluxo de execução completo:**

```
┌──────────────────────────────────────────────────────────────────────┐
│                     QUERY EXECUTION PIPELINE                         │
│                                                                      │
│  1. Auth & Config                                                    │
│     └─ AuthorizeAndParseConfig → SQLServerConfig + whitelist + PII   │
│                                                                      │
│  2. Sanitize (TASK-1.1)                                              │
│     ├─ Statement whitelist (SELECT only)                             │
│     ├─ Multi-statement block (no ";")                                │
│     ├─ Dangerous keywords block                                      │
│     ├─ Table whitelist validation ← allowed_tables do config         │
│     ├─ TOP N injection                                               │
│     ├─ NOLOCK injection                                              │
│     └─ MAXDOP 1 append                                               │
│                                                                      │
│  3. Execute                                                          │
│     ├─ Context timeout: 10 segundos                                  │
│     ├─ Connection timeout: 5 segundos                                │
│     └─ Max pool: 2 conexões                                         │
│                                                                      │
│  4. PII Mask (TASK-1.2) ← ANTES de retornar à LLM                  │
│     ├─ Column-name heuristic (cpf, email, nome, telefone...)         │
│     └─ Tenant override (pii_columns do config)                       │
│                                                                      │
│  5. Format Output                                                    │
│     ├─ JSON (default)                                                │
│     └─ Markdown table (se output_format = "markdown")                │
│                                                                      │
└──────────────────────────────────────────────────────────────────────┘
```

**Formato de saída JSON:**
```json
{
  "query_executed": "SELECT TOP 100 OrderId, CustomerName, Status FROM dbo.Orders WITH (NOLOCK) WHERE Status = 'Error' OPTION (MAXDOP 1)",
  "row_count": 47,
  "columns": ["OrderId", "CustomerName", "Status"],
  "rows": [
    {"OrderId": 1234, "CustomerName": "J*** da S****", "Status": "Error"},
    {"OrderId": 1235, "CustomerName": "M**** F********", "Status": "Error"}
  ],
  "pii_masked_columns": ["CustomerName"],
  "warnings": ["TOP 100 was automatically applied", "NOLOCK hint was injected", "PII masking applied to: CustomerName"],
  "execution_time_ms": 234
}
```

**Formato de saída Markdown:**
```markdown
## 📊 Resultados (47 linhas)

**Query executada:**
```sql
SELECT TOP 100 OrderId, CustomerName, Status FROM dbo.Orders WITH (NOLOCK) WHERE Status = 'Error' OPTION (MAXDOP 1)
```

| OrderId | CustomerName 🔒 | Status |
|---------|-----------------|--------|
| 1234 | J*** da S**** | Error |
| 1235 | M**** F******** | Error |

> ⚠️ Colunas com 🔒 tiveram valores mascarados (LGPD).
> ⏱ Tempo de execução: 234ms
```

- **VERIFY →** Compila, PII mascarada, whitelist respeitada, output dual funcional

---

### Fase 3: Integração — Registro + Documentação

#### TASK-3.1: Registrar Tools no `main.go`
- **Agent:** `backend-specialist`
- **Prioridade:** P2
- **Deps:** TASK-2.1, TASK-2.2

**OUTPUT →** Alteração em `cmd/mcp-server/main.go`:

```go
// SQL Server Tools (read-only, LGPD compliant)
sqlSchemaDiscovery := tools.NewSQLSchemaDiscoveryTool(authenticator)
sqlQuery := tools.NewSQLQueryTool(authenticator)

engine.RegisterTool(sqlSchemaDiscovery)
engine.RegisterTool(sqlQuery)
```

- **VERIFY →** Servidor inicia sem erro, `tools/list` retorna ambas tools

#### TASK-3.2: Documentação do contrato auth-api
- **Agent:** `backend-specialist`
- **Skills:** `documentation-templates`
- **Prioridade:** P2
- **Deps:** TASK-2.2

**OUTPUT →** `docs/SQL_SERVER_INTEGRATION.md`
- Contrato JSON completo (config + whitelist + PII)
- Requisitos do user SQL (db_datareader)
- Exemplos de configuração por tenant
- Guia de setup para DBAs

---

### Fase 4: Qualidade — Testes + Documentação

#### TASK-4.1: Testes unitários do Sanitizer
- **Prioridade:** P1 (executado junto com TASK-1.1)
- **OUTPUT →** `internal/infrastructure/sqlclient/sanitizer_test.go`
- **VERIFY →** `go test ./internal/infrastructure/sqlclient/... -v -run TestSanitize`

#### TASK-4.2: Testes unitários do PII Masker
- **Prioridade:** P1 (executado junto com TASK-1.2)
- **OUTPUT →** `internal/infrastructure/sqlclient/pii_masker_test.go`
- **VERIFY →** `go test ./internal/infrastructure/sqlclient/... -v -run TestPIIMask`

#### TASK-4.3: Atualizar README.md
- **Prioridade:** P3
- **Deps:** TASK-3.1
- **OUTPUT →** Seções novas com:
  - `discover_sql_schema` — descrição, schema, exemplos
  - `query_sql_server` — descrição, guardrails, PII, exemplos
  - Nota sobre LGPD compliance

#### TASK-4.4: Atualizar roadmap.md
- **Prioridade:** P3
- **Deps:** TASK-3.1
- **OUTPUT →** Nova fase documentando feature SQL Server

---

## Grafo de Dependências

```
TASK-1.1 (SQL Sanitizer) ──────────────────────┐
     └──> TASK-4.1 (Testes Sanitizer)          │
                                                ├──> TASK-2.2 (Tool query_sql_server) ──┐
TASK-1.2 (PII Masker) ────────────────────────┤                                         │
     └──> TASK-4.2 (Testes PII Masker)         │                                         │
                                                ├──> TASK-2.1 (Tool discover_schema) ────┤
TASK-1.3 (Connection Manager) ─────────────────┤                                         │
                                                │                                         ▼
TASK-1.4 (go-mssqldb dep) ────────────────────┘                              TASK-3.1 (main.go)
                                                                                         │
                                                                            ┌────────────┼───────────┐
                                                                            ▼            ▼           ▼
                                                                      TASK-3.2      TASK-4.3     TASK-4.4
                                                                     (Auth Doc)     (README)    (Roadmap)
```

**Execução Paralela Possível:**
- TASK-1.1 + TASK-1.2 + TASK-1.3 + TASK-1.4 todos em paralelo (Fase 1)
- TASK-2.1 + TASK-2.2 em paralelo (Fase 2, após Fase 1)
- TASK-3.x + TASK-4.x sequencial (Fases 3 e 4)

---

## Decisões Arquiteturais

| Decisão | Escolha | Alternativa | Motivo |
|---------|---------|-------------|--------|
| Driver SQL | `go-mssqldb` (Microsoft) | `denisenkom/go-mssqldb` | Fork oficial, manutenção ativa |
| Conexão | Efêmera por request | Pool global | Cada tenant tem credenciais diferentes |
| Sanitizer | Regex + keywords | SQL parser AST | Escopo reduzido (só detectar non-SELECT) |
| Schema | Views `sys.*` | `INFORMATION_SCHEMA` | Mais rápido, mais metadados |
| Output | Dual (JSON + Markdown) | Só JSON | LLM escolhe conforme contexto |
| Table whitelist | Config auth-api | Sem whitelist | Controle por tenant, configurável |
| PII detection | Heurística + config | Só config | Heurística pega casos que admin esqueceu |
| PII masking | Partial mask (preserva pedaço) | Substituição total | Permite verificação parcial sem expor dado completo |
| NOLOCK | Injection automática | SET ISOLATION LEVEL | Mais granular e visível |
| Multi-database | auth-api roteia | Param no MCP | Desacoplamento; MCP não decide qual banco |

---

## Riscos e Mitigações

| Risco | Impacto | Mitigação |
|-------|---------|-----------|
| Query pesada com JOINs | CPU/IO no SQL Server | `MAXDOP 1` + timeout 10s + `TOP N` |
| SQL Injection via prompt | Execução de comandos | Sanitizer + user `db_datareader` |
| PII não detectada | Exposição de dados pessoais | Heurística + config + princípio "na dúvida, mascara" |
| Tabela fora da whitelist | Acesso não autorizado | Validação no sanitizer antes de executar |
| NOLOCK dados inconsistentes | Leitura de dados parciais | Aceitável para suporte; documentar |
| Banco inacessível | Tool falha | Timeout 5s, mensagem clara |
| Resultado muito grande | Timeout / memory | TOP 500 hard limit + 1MB size limit |
| Sanitizer bypass via encoding | Execução non-SELECT | Normalizar + user read-only como fallback |

---

## ✅ FASE X: VERIFICAÇÃO FINAL

- [ ] Dependência: `go mod tidy` sem erros
- [ ] Build: `go build ./cmd/mcp-server/`
- [ ] Lint: `go vet ./...`
- [ ] Testes Sanitizer: `go test -run TestSanitize -v`
- [ ] Testes PII Masker: `go test -run TestPIIMask -v`
- [ ] Tools registradas: `tools/list` retorna ambas tools
- [ ] Sanitizer bloqueia: UPDATE, DELETE, DROP, EXEC, `;`, INTO, xp_, OPENROWSET
- [ ] Sanitizer bloqueia: tabelas fora da whitelist
- [ ] Sanitizer injeta: TOP N, NOLOCK, MAXDOP 1
- [ ] PII: CPF, email, telefone, nome mascarados
- [ ] PII: colunas do `pii_columns` config mascaradas
- [ ] PII: colunas não-PII NÃO mascaradas
- [ ] Timeout: query > 10s cancelada
- [ ] Output JSON funcional
- [ ] Output Markdown funcional
- [ ] Documentação auth-api: `docs/SQL_SERVER_INTEGRATION.md`
- [ ] README atualizado
- [ ] Roadmap atualizado
