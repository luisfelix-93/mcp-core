# TODO: Migração do `mcp-core` para Execução Local (Opção C)

Este documento rastreia a execução do plano `docs/PLAN-local-mcp-core.md` — refatoração do `mcp-core` para rodar localmente em modo pessoal (`single-user`) via Docker Compose + Cloudflare Tunnel (SSE/Streamable HTTP), sem dependência obrigatória de `auth-api`, `Redis` ou `PostgreSQL` local, e preparado para consumir a futura Mini API de RAG via HTTP (`RAG_MODE=http`).

---

## Fase 1: Autenticação & Configuração Local (`localauth`) — `P0`
- [x] **TASK-1.1:** Garantir dependência `gopkg.in/yaml.v3` no `mcp-core/go.mod`
- [x] **TASK-1.2:** Criar `LocalConfigAuthenticator` (`internal/infrastructure/localauth/authenticator.go`) implementando `domain.Authenticator` (leitura de `config.yaml` com expansão `os.ExpandEnv`, validação de `MCP_API_KEY` via `subtle.ConstantTimeCompare`, retorno de config JSON por tool em `AuthorizeToolExecution`, listagem segura em `ListIntegrations` e `CheckHealth`)
- [ ] **TASK-1.3:** Criar `LocalAuditLogger` (`internal/infrastructure/localauth/audit_logger.go`) implementando `domain.AuditLogger` com structured logging (`log/slog`)
- [ ] **TASK-1.4:** Criar testes unitários em `internal/infrastructure/localauth/authenticator_test.go` e validar com `go test ./internal/infrastructure/localauth/... -v`

## Fase 2: Desacoplamento do RAG para Opção C (`ragclient` + `RAGTool`) — `P1`
- [ ] **TASK-2.1:** Criar `HTTPRAGClient` (`internal/infrastructure/ragclient/http_rag_client.go`) com autenticação `Authorization: Bearer` (`RAG_API_TOKEN`) e circuit breaker (`sony/gobreaker`) para `POST {RAG_API_URL}/api/v1/search`
- [ ] **TASK-2.2:** Criar testes unitários em `internal/infrastructure/ragclient/http_rag_client_test.go` com `httptest.Server` (`200 OK`, `401 Unauthorized`, timeout/circuit breaker)
- [ ] **TASK-2.3:** Refatorar `internal/tools/rag.go` para suportar `RAG_MODE=disabled` (mensagem amigável sem erro fatal), `RAG_MODE=http` (Opção C) e `RAG_MODE=postgres` (legado)
- [ ] **TASK-2.4:** Validar degradação graciosa de `analyze_incident_context` quando `RAG_MODE=disabled` e rodar `go test ./internal/infrastructure/ragclient/... ./internal/tools/... -v`

## Fase 3: Bootstrap Local (`main.go`, Sessões, Health & SSE) — `P1`
- [ ] **TASK-3.1:** Expor construtor `NewMemorySessionStore()` em `internal/infrastructure/session/` para uso direto sem Redis
- [ ] **TASK-3.2:** Refatorar `cmd/mcp-server/main.go` para suportar `AUTH_MODE=local|grpc`, usar `MemorySessionStore` quando `REDIS_ADDR == ""`, e desabilitar `DB_URL`, `AutoMigrate` e servidor gRPC de ingestão (`50052`) quando `RAG_MODE != postgres`
- [ ] **TASK-3.3:** Atualizar `internal/handler/health_handler.go` para reportar `auth_local: UP` e marcar componentes opcionais (`pgvector`, `redis`) como `DISABLED` sem retornar `503`
- [ ] **TASK-3.4:** Garantir normalização de `Authorization: Bearer <token>` além de `?api_key=` em `internal/handler/sse.go` e `internal/handler/streamable.go`
- [ ] **TASK-3.5:** Validar subida standalone (`AUTH_MODE=local MCP_API_KEY=test-key go run ./cmd/mcp-server`) com `GET /ready` retornando `200 OK`

## Fase 4: Docker Compose Local, Cloudflare Tunnel & Templates — `P2`
- [ ] **TASK-4.1:** Criar `docker-compose.local.yml` com `mcp-core` (`127.0.0.1:7000:7000`, `extra_hosts: host.docker.internal:host-gateway`, volume `./config.local.yaml:/app/config.yaml:ro`, healthcheck `/health`) + sidecar `cloudflared` (`depends_on: mcp-core`)
- [ ] **TASK-4.2:** Criar `config.local.example.yaml` documentando todas as integrações suportadas (Loki, SQL Server, Postgres, MySQL, PGMonitor, Prometheus, Datadog, Zabbix, OTel, Log Analyzer)
- [ ] **TASK-4.3:** Criar `.env.local.example` com `MCP_API_KEY`, `CLOUDFLARE_TUNNEL_TOKEN`, `RAG_MODE`, `RAG_API_URL` e `RAG_API_TOKEN`
- [ ] **TASK-4.4:** Garantir `.gitignore` protegendo `config.local.yaml`, `.env.local` e binários compilados (`mcp-server`, `mcp-server.exe`)
- [ ] **TASK-4.5:** Validar manifesto com `docker compose -f docker-compose.local.yml config`

## Fase X: Verificação Final & Segurança — `P3`
- [ ] Testes unitários: `go test ./...`
- [ ] Análise estática & Build: `go vet ./...` e `go build ./cmd/mcp-server`
- [ ] Docker Compose: `docker compose -f docker-compose.local.yml config`
- [ ] Segurança: `python .agent/skills/vulnerability-scanner/scripts/security_scan.py .`
- [ ] Healthcheck local: `GET http://localhost:7000/health` e `/ready` retornam `200 OK` sem Postgres/Redis/Auth-API
- [ ] Auth SSE (negativo): `GET http://localhost:7000/sse?api_key=invalida` retorna `401 Unauthorized`
- [ ] Auth SSE (positivo): `GET http://localhost:7000/sse?api_key=<valida>` retorna `event: endpoint` + heartbeat `: ping`
- [ ] Tools locais: `list_my_integrations` e `search_knowledge_base` respondem corretamente em modo `RAG_MODE=disabled`

---

<details>
<summary>Histórico Concluído — Analisador de Logs em Arquivo Local / SSH (analyze_log_file)</summary>

### Fase 1: Fundação — Interfaces e Contratos
- [x] **TASK-1.1:** Criar interface `LogReader` (`internal/infrastructure/logreader/reader.go`)
- [x] **TASK-1.2:** Implementar `LocalLogReader` (`internal/infrastructure/logreader/local_reader.go`)
- [x] **TASK-1.3:** Implementar `LogParser` para pré-processamento (`internal/infrastructure/logreader/log_parser.go`)

### Fase 2: Integração com auth-api (Dados de Integração do Cliente)
- [x] **TASK-2.1:** Estender `auth.proto` (Decisão de arquitetura: Reaproveitamos `AuthorizeToolExecution`)
- [x] **TASK-2.2:** Implementar `IntegrationGRPCClient` no mcp-core (Inserido no `AuthClient` existente)
- [x] **TASK-2.3:** Implementar handler no auth-api (Já atendido pelo AuthGrpc existente)

### Fase 3: Tool MCP Principal — `analyze_log_file`
- [x] **TASK-3.1:** Implementar a Tool `analyze_log_file` (`internal/tools/log_analyzer.go`)
- [x] **TASK-3.2:** Registrar Tool no `main.go` (`cmd/mcp-server/main.go`)

### Fase 4: Documentação e Qualidade
- [x] **TASK-4.1:** Atualizar README.md com detalhes da nova tool
- [x] **TASK-4.2:** Criar testes de integração end-to-end simulando o fluxo completo

### Fase 5: Leitor Remoto (SSH Exec) — Conexão Segura
- [x] **TASK-5.1:** Obter dependência `x/crypto/ssh` e Criar Auxiliar de Conexão (`internal/infrastructure/logreader/ssh_client.go`)
- [x] **TASK-5.2:** Implementar `SSHLogReader` (`internal/infrastructure/logreader/ssh_reader.go`) para executar Shell remotos

### Fase 6: Leitor Remoto (SSH Exec) — Adaptação da Tool
- [x] **TASK-6.1:** Refatorar `log_analyzer.go` para usar padrão Factory, injetando `SSHLogReader` caso Config do Auth contenha `{ "kind": "ssh" }`
- [x] **TASK-6.2:** Implementar Regex/Escaping forte para proteção de Shell Command Injection (RCE) na query remota

### FASE Z: VERIFICAÇÃO FINAL GERAL
- [x] Lint & Tipos: `go vet ./...` + `staticcheck`
- [x] Security: Validação de path (sem `..`, ext `.txt`)
- [x] Build: `go build ./cmd/mcp-server/`
- [x] Testes: `go test ./... -v`
- [x] Tool funcional: `tools/list` retorna `analyze_log_file`
- [x] Integração: chamada MCP retorna sumário + conteúdo formatado
- [x] README atualizado

</details>
