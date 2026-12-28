# Roadmap de Ferramentas de Análise MCP

Este roadmap documenta o estado atual (`As-Is`) do Servidor MCP e projeta as próximas fases de implementação (`To-Be`) baseadas nos requisitos de uma solução de diagnóstico produtivo via IA / Suporte Humano.

## 🔍 Análise Atual (O que já temos desenvolvido)

A base de código atual possui uma arquitetura limpa e extensível em Go com as seguintes capacidades:

1. **Engine Core (`internal/usecase`)**: O `MCPEngine` processa chamadas MCP e possui `RegisterTool` plug-and-play para novas ferramentas.
2. **Handlers de Transporte (`internal/handler`)**: Três transportes implementados:
   - **Streamable HTTP** (`/mcp`) — Transporte principal (MCP 2025-03-26 spec)
   - **SSE** (`/sse`) — Backwards compatibility (MCP 2024-11-05 spec)
   - **Stdio** — Integração local em IDEs
3. **Autenticação Dinâmica (`internal/infrastructure/grpcclient`)**: Integração gRPC com `auth-api` para autorização por tenant via `AuthorizeToolExecution`.

### Ferramentas Implementadas

| # | Tool | Fonte de Dados | Status |
|---|------|---------------|--------|
| 1 | `query_loki_logs` | Grafana Loki (LogQL) | ✅ Produção |
| 2 | `analyze_log_file` | Arquivos locais / SSH remoto | ✅ Produção |
| 3 | `list_my_integrations` | auth-api (gRPC) | ✅ Produção |
| 4 | `discover_sql_schema` | SQL Server (`sys.*` views) | ✅ Produção |
| 5 | `query_sql_server` | SQL Server (SELECT read-only) | ✅ Produção |

---

## ✅ Fases Concluídas

### Fase 0: Observabilidade Inicial (Loki + Log Files)
- `query_loki_logs` — Consulta LogQL no Grafana Loki
- `analyze_log_file` — Análise de logs locais e remotos (SSH)
- `list_my_integrations` — Discovery de integrações do tenant

### Fase 1: SQL Server Read-Only (LGPD Compliant)
Duas ferramentas para consulta segura a SQL Server de produção:

- **`discover_sql_schema`** — Descobre metadados de tabelas (colunas, tipos, índices, row count estimado). Marca colunas PII com `is_pii: true`.
- **`query_sql_server`** — Executa `SELECT` read-only com pipeline de guardrails:
  - Statement whitelist (apenas SELECT)
  - Table whitelist por tenant (via `auth-api`)
  - Injeção automática de `NOLOCK`, `TOP N`, `MAXDOP 1`
  - Timeout de 10s, max 2 conexões, `READ UNCOMMITTED`
  - **PII Masking (LGPD)**: CPF, CNPJ, email, telefone, nomes mascarados antes de retornar à LLM
  - Output dual: JSON ou Markdown

**Infraestrutura criada:**
- `internal/infrastructure/sqlclient/sanitizer.go` — Pipeline de sanitização SQL (7 etapas)
- `internal/infrastructure/sqlclient/pii_masker.go` — Mascaramento LGPD (heurística + config)
- `internal/infrastructure/sqlclient/connection.go` — Connection manager efêmero
- Documentação: `docs/SQL_SERVER_INTEGRATION.md`

---

## 🚀 Próximas Fases do Projeto

### Fase 2: Centralização de Configurações (Credential Manager)
A prioridade inicial é tirar configuração *hardcoded*, deixando a estrutura em conformidade com o 12-Factor App, preparando terreno seguro para clientes do SaaS.
- **Task 2.1:** Substituir URLs fixas (`http://localhost:3100` em `main.go`) por inicialização dependente de variáveis de ambiente (`.env`).
- **Task 2.2:** Criar utilitário e interface unificada em `internal/infrastructure/config` para rotear tokens (Datadog API, Zabbix Token).

### Fase 3: Expansão das Ferramentas MCP (Integrações)
- **Task 3.1 - Prometheus (Métricas):**
  - Tool: `query_prometheus_metrics`.
  - Escopo: Permitir que o modelo execute consultas PromQL e devolva dados sumarizados úteis (uso de CPU, timeouts, requests/sec).
- **Task 3.2 - Datadog (Traces & Context):**
  - Tool: `query_datadog_traces`.
  - Escopo: Implementar em `internal/tools/datadog.go`, consumindo tokens. Objetivo de trazer traces em formato human-readable ou JSON sintético.
- **Task 3.3 - Zabbix (Alertas Ativos):**
  - Tool: `get_zabbix_alerts`.
  - Escopo: Consultar Hostgroups com "Problem" e trazer gatilhos não-resolvidos via API.

### Fase 4: Camada de Cognição Ativa (Tool de Análise Cruzada)
Para reduzir drasticamente o tempo do analista humano:
- **Task 4.1 - Tool Correlacional (`analyze_incident_context`):**
  - Criar ferramenta que recebe "(Serviço, Range de Tempo)".
  - Automaticamente dispara goroutines para buscar via `LokiTool` (erros logados) + `ZabbixTool` (triggers de falha), mesclando resultados e devolvendo um "dossiê de incidente" instantâneo do que falhou.

### Fase 5: Autenticação Multi-Tenant
- Adicionar no `MCPEngine` a injeção de Tenant ID por chamador (para uso no SaaS), permitindo que Loki e demais ferramentas consultem instâncias dinamicamente diferentes de acordo com a empresa e usuário.
