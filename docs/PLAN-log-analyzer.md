# PLAN: Analisador de Logs em Arquivo Local (.txt)

## Visão Geral

Implementar uma nova ferramenta MCP (`analyze_log_file`) no `mcp-core` que permite ao agente de IA da IDE analisar arquivos de log `.txt` presentes na máquina local do servidor MCP. O fluxo principal é:

1. **Cliente (IA na IDE)** solicita análise de log via MCP `tools/call`
2. **MCP Tool** consulta o `auth-api` via gRPC para obter dados de integração do tenant (caminho de logs configurado)
3. **MCP Tool** lê o arquivo `.txt` da máquina local
4. **MCP Tool** pré-processa o conteúdo (extrai erros, warnings, stacktraces, metadados)
5. **MCP Tool** retorna ao agente IA tanto o conteúdo relevante quanto um sumário estruturado

```
┌──────────────┐    MCP (SSE/Stdio)    ┌──────────────┐    gRPC     ┌──────────────┐
│  IDE Agent   │ ──────────────────────>│   mcp-core   │ ──────────>│   auth-api   │
│ (Claude, etc)│ <──────────────────────│  (Go Server) │ <──────────│  (Tenant DB) │
└──────────────┘   Resultado Análise    └──────┬───────┘  Config     └──────────────┘
                                               │
                                               ▼
                                        ┌──────────────┐
                                        │  Local FS    │
                                        │  (.txt log)  │
                                        └──────────────┘
```

## Tipo de Projeto
**BACKEND / MCP TOOLING** (Golang)

## Critérios de Sucesso

| # | Critério | Métrica |
|---|----------|---------|
| 1 | Tool registrada e funcional no MCP Engine | `tools/list` retorna `analyze_log_file` |
| 2 | Leitura de arquivo `.txt` local com sucesso | Teste unitário com arquivo mock |
| 3 | Pré-processamento retorna metadados úteis | Sumário contém: total linhas, erros, warnings, stacktraces |
| 4 | Integração com auth-api para config do tenant | gRPC call retorna path configurado |
| 5 | Extensibilidade para SFTP futuro | Interface `LogReader` aceita implementação SFTP sem breaking changes |
| 6 | Arquivo grande não trava o servidor | Limite configurável de linhas (default: últimas 1000) |

## Stack Tecnológico

| Componente | Tecnologia | Justificativa |
|------------|------------|---------------|
| Linguagem | **Go 1.24** | Consistência com `mcp-core` existente |
| Protocolo MCP | **JSON-RPC** (SSE + Stdio) | Infra já implementada em `internal/handler` |
| Comunicação inter-serviço | **gRPC** | Já usado para auth (`proto/auth/auth.proto`) |
| Leitura de arquivos | **`os` + `bufio`** (stdlib) | Performance, sem deps externas para I/O local |
| Leitura remota (futuro) | **`sftp` package** | Extensão via interface `LogReader` |

## Estrutura de Arquivos

```
mcp-core/
├── internal/
│   ├── domain/
│   │   ├── mcp.go                    # (existente) Interface Tool
│   │   ├── auth.go                   # (existente) Interface Authenticator
│   │   └── integration.go            # 🆕 Modelos de integração do cliente
│   ├── tools/
│   │   ├── loki.go                   # (existente)
│   │   ├── sftp_log.go               # (existente)
│   │   └── log_analyzer.go           # 🆕 Tool MCP principal
│   ├── usecase/
│   │   └── engine.go                 # (existente) Registro de tools
│   ├── infrastructure/
│   │   ├── grpcclient/
│   │   │   ├── auth_client.go        # (existente)
│   │   │   └── integration_client.go # 🆕 Cliente gRPC para dados de integração
│   │   └── logreader/
│   │       ├── reader.go             # 🆕 Interface LogReader
│   │       ├── local_reader.go       # 🆕 Implementação local (os.Open + bufio)
│   │       └── log_parser.go         # 🆕 Parser/pré-processamento de logs
│   └── handler/
│       ├── sse.go                    # (existente)
│       └── stdio.go                  # (existente)
├── pkg/
│   └── pb/
│       └── auth/                     # (existente) protobuf gerado
├── cmd/
│   └── mcp-server/
│       └── main.go                   # (modificar) Registrar nova tool
└── proto/                            # (nível acima - monorepo)
    └── auth/
        └── auth.proto                # (modificar) Adicionar rpc GetIntegrationConfig
```

---

## Tarefas (Task Breakdown)

### Fase 1: Fundação — Interfaces e Contratos

#### TASK-1.1: Criar interface `LogReader`
- **Agent:** `backend-specialist`
- **Skills:** `clean-code`, `api-patterns`
- **Prioridade:** P0 (Bloqueio para tudo)
- **Deps:** Nenhuma
- **INPUT →** Requisito de leitura local + extensibilidade SFTP
- **OUTPUT →** `internal/infrastructure/logreader/reader.go` com interface:
  ```go
  type LogReader interface {
      Read(ctx context.Context, path string, opts ReadOptions) (*LogContent, error)
  }
  
  type ReadOptions struct {
      MaxLines    int    // Limite de linhas (default 1000)
      TailMode    bool   // Ler do final do arquivo (true = últimas N linhas)
      FilterLevel string // Filtrar por nível: "ERROR", "WARN", "" (todos)
  }
  
  type LogContent struct {
      Lines      []string
      TotalLines int
      FileSizeBytes int64
      ReadLines  int
  }
  ```
- **VERIFY →** Interface compila, zero deps externas, idiomatic Go

#### TASK-1.2: Implementar `LocalLogReader`
- **Agent:** `backend-specialist`
- **Skills:** `clean-code`
- **Prioridade:** P0
- **Deps:** TASK-1.1
- **INPUT →** Interface `LogReader`
- **OUTPUT →** `internal/infrastructure/logreader/local_reader.go`
  - Usa `os.Open` + `bufio.Scanner` para leitura eficiente
  - Suporta `TailMode` (últimas N linhas) via ring buffer
  - Valida: arquivo existe, é `.txt`, tamanho não excede limite configurável
  - Trata erros: permissão negada, arquivo não encontrado, encoding inválido
- **VERIFY →** Teste unitário com arquivo `.txt` temporário:
  - Arquivo com 5000 linhas → lê últimas 1000
  - Arquivo vazio → retorna resposta vazia sem erro
  - Path inválido → retorna erro descritivo
  - Arquivo com encoding diferente → não pânica

#### TASK-1.3: Implementar `LogParser` (pré-processamento)
- **Agent:** `backend-specialist`
- **Skills:** `clean-code`
- **Prioridade:** P1
- **Deps:** TASK-1.1
- **INPUT →** `LogContent` (output do reader)
- **OUTPUT →** `internal/infrastructure/logreader/log_parser.go`
  ```go
  type LogSummary struct {
      TotalLines     int
      ErrorCount     int
      WarnCount      int
      InfoCount      int
      Stacktraces    []Stacktrace
      LastErrors     []string     // Últimos 10 erros encontrados
      TimeRange      string       // Primeiro e último timestamp detectados
  }
  
  type Stacktrace struct {
      ErrorMessage string
      Lines        []string
      LineNumber   int
  }
  ```
  - Detecta padrões: `ERROR`, `WARN`, `INFO`, `FATAL`, `Exception`, `panic`
  - Agrupa stacktraces (linhas contíguas após um erro que começam com `\t` ou espaço)
  - Extrai timestamps de formatos comuns (`ISO 8601`, `dd/MM/yyyy HH:mm:ss`, brackets `[HH:mm:ss]`)
- **VERIFY →** Testes unitários com logs mock em diferentes formatos:
  - Log Java (stacktrace com `at com.example...`)
  - Log Go (`goroutine`, `panic:`)
  - Log genérico com `[ERROR]`, `[WARN]`
  - Log sem padrão reconhecível → retorna contagem zero, sem crash

---

### Fase 2: Integração com auth-api (Dados de Integração do Cliente)

#### TASK-2.1: Estender `auth.proto` com rpc de integração
- **Agent:** `backend-specialist`
- **Skills:** `api-patterns`, `mcp-builder`
- **Prioridade:** P1
- **Deps:** Nenhuma (paralelo com Fase 1)
- **INPUT →** Necessidade de buscar config de log do tenant
- **OUTPUT →** Alteração em `proto/auth/auth.proto`:
  ```protobuf
  // Novo RPC no AuthService
  rpc GetIntegrationConfig (IntegrationRequest) returns (IntegrationResponse);
  
  message IntegrationRequest {
      string tenant_id = 1;
      string integration_type = 2; // "log_path", "sftp", "loki", etc.
  }
  
  message IntegrationResponse {
      bool found = 1;
      map<string, string> config = 2; // key-value flexível
      // Ex: {"log_path": "/var/log/app/sistema.txt", "encoding": "utf-8"}
  }
  ```
- **VERIFY →** `protoc` gera Go stubs sem erro, imports funcionam em `mcp-core`

#### TASK-2.2: Implementar `IntegrationGRPCClient` no mcp-core
- **Agent:** `backend-specialist`
- **Skills:** `clean-code`, `api-patterns`
- **Prioridade:** P1
- **Deps:** TASK-2.1
- **INPUT →** Proto gerado
- **OUTPUT →** `internal/infrastructure/grpcclient/integration_client.go`
  - Reutiliza conexão gRPC existente (mesmo target do auth)
  - Método: `GetLogPath(ctx, tenantID) (string, error)`
  - Timeout: 200ms (consistente com `auth_client.go`)
- **VERIFY →** Teste com mock gRPC server retorna path esperado

#### TASK-2.3: Implementar handler no auth-api (lado servidor)
- **Agent:** `backend-specialist`
- **Skills:** `api-patterns`
- **Prioridade:** P1
- **Deps:** TASK-2.1
- **INPUT →** Proto gerado + routes de integração existentes no auth-api
- **OUTPUT →** Handler gRPC no `auth-api` que consulta a tabela de integrações e retorna a config do tenant
- **VERIFY →** Request gRPC manual retorna dados corretos para tenant existente

> ⚠️ **Nota:** Esta task envolve alterações no `auth-api`, fora do escopo do workspace `mcp-core`. Documentar o contrato esperado para que seja implementado no repositório correto.

---

### Fase 3: Tool MCP Principal — `analyze_log_file`

#### TASK-3.1: Implementar a Tool `analyze_log_file`
- **Agent:** `backend-specialist`
- **Skills:** `mcp-builder`, `clean-code`
- **Prioridade:** P2
- **Deps:** TASK-1.2, TASK-1.3, TASK-2.2
- **INPUT →** LogReader + LogParser + IntegrationClient prontos
- **OUTPUT →** `internal/tools/log_analyzer.go` implementando `domain.Tool`
  ```go
  Name()        → "analyze_log_file"
  Description() → "Analisa arquivo de log .txt local para diagnóstico..."
  
  GetInputSchema() → {
      "log_path":    string (opcional se tenant tem config)
      "max_lines":   int    (default 1000)
      "tail_mode":   bool   (default true)
      "filter_level": string (opcional: "ERROR", "WARN")
  }
  ```
  - **Fluxo de execução:**
    1. Extrair `tenant_id` do `ctx` (já existe: `domain.TenantIDKey`)
    2. Se `log_path` não fornecido → buscar via `IntegrationClient.GetLogPath(tenantID)`
    3. Se `log_path` fornecido → usar diretamente (confiança no cliente)
    4. Chamar `LogReader.Read(ctx, path, opts)`
    5. Chamar `LogParser.Parse(content)`
    6. Formatar resposta combinando conteúdo bruto (relevante) + sumário
  - **Formato de retorno (string formatada para IA):**
    ```
    📊 SUMÁRIO DO LOG: /var/log/app/sistema.txt
    ──────────────────────────────────────────
    Total de linhas: 5.432
    Linhas analisadas: 1.000 (últimas)
    Erros: 23 | Warnings: 47 | Info: 930
    Período: 2026-04-16 08:00:01 → 2026-04-16 19:05:32
    
    🔴 STACKTRACES DETECTADOS (3):
    ─────────────────────────────
    1. NullPointerException at UserService.java:142
       [+15 linhas de stacktrace]
    
    2. ConnectionTimeoutException at DBPool.java:89
       [+8 linhas de stacktrace]
    
    ⚠️ ÚLTIMOS 10 ERROS:
    ────────────────────
    [19:05:31] ERROR - Failed to connect...
    [19:04:12] ERROR - Timeout on query...
    ...
    
    📄 CONTEÚDO BRUTO (últimas 50 linhas com erro):
    ────────────────────────────────────────────────
    [raw log lines here]
    ```
- **VERIFY →** 
  - Teste unitário: Tool com reader/parser mock retorna formato esperado
  - Teste com arquivo real local: resultado legível e útil para IA

#### TASK-3.2: Registrar Tool no `main.go`
- **Agent:** `backend-specialist`
- **Skills:** `clean-code`
- **Prioridade:** P2
- **Deps:** TASK-3.1
- **INPUT →** Tool implementada
- **OUTPUT →** Alteração em `cmd/mcp-server/main.go`:
  ```go
  // Instanciar reader e parser
  logReader := logreader.NewLocalLogReader()
  logParser := logreader.NewLogParser()
  
  // Instanciar integration client (reutilizar conn gRPC?)
  integrationClient := grpcclient.NewIntegrationClient(conn)
  
  // Instanciar e registrar tool
  logAnalyzerTool := tools.NewLogAnalyzerTool(logReader, logParser, integrationClient)
  engine.RegisterTool(logAnalyzerTool)
  ```
- **VERIFY →** Servidor inicia sem erro, `tools/list` inclui `analyze_log_file`

---

### Fase 4: Documentação e Qualidade

#### TASK-4.1: Atualizar README.md
- **Agent:** `backend-specialist`
- **Skills:** `documentation-templates`
- **Prioridade:** P3
- **Deps:** TASK-3.2
- **INPUT →** Tool funcionando
- **OUTPUT →** Seção nova no `README.md` descrevendo `analyze_log_file`:
  - Schema de entrada, exemplos de uso, formato de saída
- **VERIFY →** README renderiza corretamente no GitHub

#### TASK-4.2: Testes de integração end-to-end
- **Agent:** `backend-specialist`
- **Skills:** `testing-patterns`
- **Prioridade:** P3
- **Deps:** TASK-3.2
- **INPUT →** Tool registrada + arquivo de teste
- **OUTPUT →** Teste que simula o fluxo completo:
  1. Cria arquivo `.txt` temporário com padrões de log
  2. Chama `engine.CallTool(ctx, "analyze_log_file", args)`
  3. Valida que o resultado contém sumário + conteúdo
- **VERIFY →** `go test ./...` passa sem erros

---

## Grafo de Dependências

```
TASK-1.1 (Interface LogReader)
    ├──> TASK-1.2 (LocalLogReader)  ──┐
    └──> TASK-1.3 (LogParser)        ──┤
                                       ├──> TASK-3.1 (Tool analyze_log_file)
TASK-2.1 (Proto extensão)              │          │
    ├──> TASK-2.2 (Integration Client)─┘          │
    └──> TASK-2.3 (auth-api handler) [externo]    │
                                                   ▼
                                         TASK-3.2 (Registro main.go)
                                                   │
                                          ┌────────┴────────┐
                                          ▼                 ▼
                                    TASK-4.1 (Docs)  TASK-4.2 (Testes E2E)
```

**Execução Paralela Possível:**
- Fase 1 (TASK 1.1→1.2→1.3) EM PARALELO com Fase 2 (TASK 2.1→2.2)
- Fase 3 espera ambas
- TASK 2.3 (auth-api) é independente e pode ser feita separadamente

---

## Decisões Arquiteturais

| Decisão | Escolha | Alternativa Descartada | Motivo |
|---------|---------|------------------------|--------|
| Leitura de arquivo | `bufio.Scanner` com ring buffer | `ioutil.ReadAll` | Memória controlada para arquivos grandes |
| Interface LogReader | Abstração com implementação local | Leitura direta no tool | Extensibilidade SFTP futura sem breaking change |
| Parser de stacktrace | Regex + heurística de indentação | AST parsing | Logs .txt são não-estruturados, regex é pragmático |
| Config do tenant | gRPC via auth-api | Config file local / env vars | Centralizado, multi-tenant, já temos a infra |
| Formato de saída | String formatada com emojis e seções | JSON | IA da IDE consume melhor texto formatado que JSON |

---

## Riscos e Mitigações

| Risco | Impacto | Mitigação |
|-------|---------|-----------|
| Arquivo de log enorme (>1GB) | OOM, lentidão | `TailMode` + `MaxLines` limitam consumo de memória |
| Path injection malicioso | Leitura de arquivos sensíveis | Nesta fase confiamos no path, mas validar extensão `.txt` e recusar paths com `..` |
| auth-api indisponível | Tool não descobre path | Fallback: aceitar `log_path` direto nos args |
| Encoding não-UTF8 | Caracteres corrompidos | Detectar BOM no início, converter se necessário |
| Formato de log desconhecido | Parser não encontra padrões | Retornar conteúdo bruto + metadados básicos (linhas, tamanho) |

---

## ✅ FASE X: VERIFICAÇÃO FINAL (Não Iniciada)

- [ ] Lint & Tipos: `go vet ./...` + `staticcheck`
- [ ] Security: Validação de path (sem `..`, extensão `.txt`)
- [ ] Build: `go build ./cmd/mcp-server/`
- [ ] Testes: `go test ./... -v`
- [ ] Tool funcional: `tools/list` retorna `analyze_log_file`
- [ ] Integração: chamada MCP retorna sumário + conteúdo formatado
- [ ] README atualizado
- [ ] Revisão Socratic: ✅ Aprovado
