# Roadmap: Ferramentas de Análise para o MCP

## Visão Geral
Este documento descreve o planejamento para as ferramentas de análise do Model Context Protocol (MCP) que comporão o core de um novo SaaS. Este SaaS é voltado para a redução do tempo de suporte e facilitação de troubleshooting rigoroso em ambientes de produção. O papel principal deste servidor MCP é municiar analistas humanos (e futuros agentes de IA) com dados observáveis correlacionados, permitindo que investiguem logs e traces a partir do ambiente do MCP para diagnosticar e resolver bugs produtivos eficientemente.

## Tipo de Projeto
**BACKEND / TOOLING**

## Critérios de Sucesso
- Ferramentas MCP expostas e nativamente integradas a plataformas de observabilidade de mercado (Loki, Datadog, Prometheus, Zabbix).
- Retorno de dados formatado e sumarizado de modo legível para analistas de suporte humano reduzirem significativamente seu Mean Time To Resolution (MTTR).
- Arquitetura plugável no `mcp-core` para permitir a adição rápida de novos conectores de monitoramento baseados nas demandas dos clientes do SaaS.

## Stack Tecnológico Recomendado
- **Linguagem:** Golang ou Node.js (A ser pareado de acordo com o core atual, suspeita-se Golang pelo histórico em go.mod).
- **Integração:** MCP (Model Context Protocol).
- **Monitoramento API:** Grafana/Loki API, Datadog API, Prometheus API, Zabbix API.

## Estrutura de Arquivos Planejada
```
/docs
  ├── PLAN-mcp-analysis-tools.md (Este documento iterado)
/mcp-core
  ├── /internal/observability/loki/       (Exemplo de estrutura caso Go)
  ├── /internal/observability/datadog/
  ├── /internal/observability/prometheus/
  ├── /internal/observability/zabbix/
  └── /tools/                             (Registro das tools no MCP handler)
```

## Tarefas (Quebra de Atividades)

### Fase 1: Arquitetura Core e Interfaces de Autenticação
- `[ ]` **TASK-1.1:** Criar manager centralizado de credenciais (Tokens do Datadog, Basic Auth do Loki, etc) via infra de Configuração.
  - **Agent:** backend-specialist
  - **Skills:** clean-code, mcp-builder
  - **Input -> Output -> Verify:** Credenciais mapeadas no .env -> Manager inicializado no boot do server MCP -> Teste verificando se os tokens são carregados com sanitização (segurança).
- `[ ]` **TASK-1.2:** Especificar interface/contrato padrão para clientes de consulta externa, abstraindo conexões HTTP/Client.
  - **Agent:** backend-specialist
  - **Skills:** api-patterns
  - **Input -> Output -> Verify:** Requisitos das APIs -> Interface de Cliente definida (Go interface) -> Linter confirmando a assinatura.

### Fase 2: Implementação dos Conectores (Ferramentas MCP)
- `[ ]` **TASK-2.1:** Implementar tool MCP: `query_loki_logs`.
  - **Agent:** backend-specialist
  - **Skills:** mcp-builder, bash-linux
  - **Input -> Output -> Verify:** Query string LogQL (input do analista) -> JSON limpo + linhas de log -> Execução de teste unitário mock controlando payload do Loki.
- `[ ]` **TASK-2.2:** Implementar tool MCP: `query_prometheus_metrics`.
  - **Agent:** backend-specialist
  - **Skills:** mcp-builder
  - **Input -> Output -> Verify:** PromQL string / Instância alvo -> Séries temporais/valores resumidos formatados -> Validação da consulta via SDK.
- `[ ]` **TASK-2.3:** Implementar tool MCP: `query_datadog_traces`.
  - **Agent:** backend-specialist
  - **Skills:** mcp-builder
  - **Input -> Output -> Verify:** IDs de transação/Tags -> Output amigável de Traces -> Checagem de retorno estruturado vs API Datadog.
- `[ ]` **TASK-2.4:** Implementar tool MCP: `get_zabbix_alerts`.
  - **Agent:** backend-specialist
  - **Skills:** mcp-builder
  - **Input -> Output -> Verify:** Hostname ou Grupo de recursos -> Problemas ativos recentes em texto -> Requisição autenticada validável na sandbox.

### Fase 3: Tool Acionável Completa de Correlação para o Analista
- `[ ]` **TASK-3.1:** Desenvolver tool de alto nível: `analyze_incident_context`.
  - **Agent:** orchestrator / backend-specialist
  - **Skills:** clean-code, brainstorming
  - **Input -> Output -> Verify:** Timestamp exato + Nome do microsserviço -> Dispara requisição paralela para Loki (logs isolados) e Prometheus (picos de requisição) devolvendo um dump contextual para o humano ler de imediato -> Teste de integração de agregação de dados.

### Fase 4: Documentação do Roadmap e Release
- `[ ]` **TASK-4.1:** Consolidar READMEs nas sub-pastas `/internal/observability` com exemplos práticos log/métricas.
  - **Agent:** documentation-writer
  - **Skills:** documentation-templates
  - **Input -> Output -> Verify:** Código Go das tools -> Documentação Markdown -> Leitura de revisão atestando clareza para devs que integram seus plugins.

---
## ✅ FASE X: VERIFICAÇÃO FINAL (Não Iniciada)
- Lint & Tipos: ⚪ Pendente
- Security (Varredura de hardcoded tokens): ⚪ Pendente
- Build: ⚪ Pendente
- Revisão Socratic: ✅ Aprovado (Contexto SaaS Produtivo)
