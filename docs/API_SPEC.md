# Referência da API MCP

Este documento descreve os esquemas de entrada e saída das ferramentas expostas pelo `mcp-core`.

---

## Tool: `analyze_log_file`

Analisa um arquivo de log local ou remoto.

### Input Schema (Arguments)

| Propriedade | Tipo | Obrigatório | Descrição |
| :--- | :--- | :--- | :--- |
| `log_path` | `string` | Não* | Caminho do arquivo. Se omitido, usa a config do Tenant no `auth-api`. |
| `max_lines` | `integer` | Não | Qtd máxima de linhas a processar (Default: 1000). |
| `tail_mode` | `boolean` | Não | `true` para ler do fim (mais recente), `false` para o início. (Default: true). |
| `filter_level`| `string` | Não | Filtra linhas que contenham o texto (ex: `ERROR`, `WARN`). |

*\*Se o Tenant não tiver log_path configurado globalmente, este argumento torna-se obrigatório.*

### Output Format (Text Response)

A ferramenta retorna uma string formatada em seções para otimizar o consumo por IAs:

1. **📊 SUMÁRIO DO LOG**: Metadados básicos (Caminho, Tamanho, Linhas).
2. **🔴 STACKTRACES DETECTADOS**: Agrupamento inteligente de erros e suas linhas subsequentes.
3. **⚠️ ÚLTIMOS ERROS BRUTOS**: Lista dos últimos erros sem processamento de stack.
4. **📄 CONTEÚDO BRUTO**: Amostra das últimas linhas processadas para contexto.

---

## Tool: `query_loki_logs` (Legacy Sync)

Consulta logs centralizados no Grafana Loki.

### Input Schema (Arguments)

| Propriedade | Tipo | Obrigatório | Descrição |
| :--- | :--- | :--- | :--- |
| `query` | `string` | Sim | Query em formato LogQL (ex: `{app="my-app"}`). |
| `limit` | `integer` | Não | Limite de logs retornados (Default: 50). |
| `start_min` | `integer` | Não | Minutos passados para iniciar busca (Default: 30). |

---

## Tratamento de Erros

O servidor retorna erros JSON-RPC padrão. Erros comuns:
- `401 Unauthorized`: API Key inválida ou tenant sem saldo.
- `404 Not Found`: Arquivo de log não existe ou caminho inacessível via SSH.
- `400 Bad Request`: Injeção de shell detectada ou argumentos inválidos.
- `500 Server Error`: Falha de conexão SSH ou timeout de rede.
