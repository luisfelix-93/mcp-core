# SQL Server Integration — Contrato auth-api

## Visão Geral

A integração `sql_server` permite que as ferramentas MCP (`discover_sql_schema` e `query_sql_server`) consultem dados em SQL Server de produção de forma **read-only** e **LGPD-compliant**.

## Configuração no auth-api

Quando o `toolName` for `"sql_server"`, o `AuthorizeToolExecution` deve retornar o seguinte JSON no campo `ToolConfigJson`:

```json
{
  "sql_host": "10.0.1.50",
  "sql_port": 1433,
  "sql_database": "ERP_Production",
  "sql_user": "mcp_readonly",
  "sql_pass": "SenhaSegura123!",
  "allowed_tables": [
    "dbo.Orders",
    "dbo.OrderItems",
    "dbo.Products",
    "dbo.Logs",
    "audit.EventLog"
  ],
  "pii_columns": [
    "cpf",
    "cnpj",
    "email",
    "telefone",
    "nome_cliente",
    "endereco"
  ]
}
```

## Campos

| Campo | Tipo | Obrigatório | Descrição |
|-------|------|-------------|-----------|
| `sql_host` | string | ✅ | Host ou IP do SQL Server |
| `sql_port` | int | ✅ | Porta TCP (default: 1433) |
| `sql_database` | string | ✅ | Nome do database alvo |
| `sql_user` | string | ✅ | Usuário SQL (deve ter **apenas** `db_datareader`) |
| `sql_pass` | string | ✅ | Senha do usuário SQL |
| `allowed_tables` | []string | ✅ | Lista de tabelas permitidas (formato `schema.table`) |
| `pii_columns` | []string | ❌ | Override de nomes de colunas PII (complementa a detecção automática) |

## Requisitos do Usuário SQL

O usuário SQL configurado em `sql_user` **DEVE** ter permissões mínimas:

```sql
-- Criar o login (nível de servidor)
CREATE LOGIN mcp_readonly WITH PASSWORD = 'SenhaSegura123!';

-- Criar o user no database alvo
USE [ERP_Production];
CREATE USER mcp_readonly FOR LOGIN mcp_readonly;

-- Atribuir APENAS leitura
ALTER ROLE db_datareader ADD MEMBER mcp_readonly;

-- Negar explicitamente qualquer escrita
DENY INSERT, UPDATE, DELETE, EXECUTE ON SCHEMA::dbo TO mcp_readonly;
```

> ⚠️ **IMPORTANTE:** O user `mcp_readonly` é a **última linha de defesa**. Mesmo que todos os guardrails de software falhem, o SQL Server bloqueia qualquer tentativa de escrita a nível de permissão.

## Whitelist de Tabelas

O campo `allowed_tables` controla quais tabelas o tenant pode consultar. O formato é `schema.table`:

- `"dbo.Orders"` — Tabela `Orders` no schema `dbo`
- `"audit.EventLog"` — Tabela `EventLog` no schema `audit`

**Regras:**
- A comparação é **case-insensitive**
- Tabelas não listadas serão **bloqueadas** pelo sanitizer antes de chegar ao banco
- Se a lista estiver vazia, **nenhuma tabela** poderá ser consultada (fail-safe)

## Colunas PII (LGPD)

O campo `pii_columns` permite ao tenant definir colunas adicionais como PII. O MCP já detecta automaticamente as seguintes colunas por heurística:

### Detecção Automática (built-in)
- **Documentos BR:** `cpf`, `cnpj`, `rg`, `pis`, `titulo_eleitor`
- **Nomes:** `nome`, `name`, `first_name`, `last_name`, `sobrenome`, `nome_completo`, `full_name`
- **Contato:** `email`, `telefone`, `phone`, `celular`, `mobile`
- **Endereço:** `endereco`, `address`, `logradouro`, `cep`, `zip_code`, `bairro`
- **Financeiro:** `conta`, `account`, `agencia`, `cartao`, `card_number`
- **Autenticação:** `senha`, `password`, `token`, `secret`, `hash`
- **Datas pessoais:** `data_nascimento`, `birth_date`, `date_of_birth`

### Override do Tenant
Use `pii_columns` para adicionar colunas específicas do sistema do tenant que não são detectadas automaticamente:

```json
"pii_columns": ["codigo_beneficiario", "matricula_funcionario", "nome_responsavel"]
```

### Regras de Mascaramento

| Tipo | Exemplo Original | Mascarado |
|------|-----------------|-----------|
| CPF | `123.456.789-00` | `***.***.789-**` |
| CNPJ | `12.345.678/0001-00` | `**.***.678/****-**` |
| Email | `joao@empresa.com` | `j***@e***.com` |
| Telefone | `(11) 98765-4321` | `(11) ****-4321` |
| Nome | `João da Silva` | `J***` |
| Genérico | `qualquer valor` | `***MASKED***` |

## Multi-Database (Fase Futura)

Quando o tenant tiver acesso a múltiplos databases, o `auth-api` será responsável por:

1. Cadastrar N configurações SQL por tenant (uma por database)
2. Rotear a configuração correta com base em algum identificador (ex: parâmetro adicional, ou integração nomeada como `sql_server_erp`, `sql_server_crm`)
3. O MCP sempre receberá as credenciais de **um** database por chamada

## Guardrails de Produção

O MCP aplica os seguintes guardrails automaticamente:

| Guardrail | Descrição |
|-----------|-----------|
| SELECT-only | Apenas `SELECT` é permitido |
| Table whitelist | Valida contra `allowed_tables` |
| TOP N | Injeta `TOP 100` se ausente (max 500) |
| NOLOCK | Injeta `WITH (NOLOCK)` em cada tabela |
| MAXDOP 1 | Appenda `OPTION (MAXDOP 1)` |
| Timeout 10s | Cancela queries que excedem 10 segundos |
| Pool max 2 | Máximo 2 conexões simultâneas |
| READ UNCOMMITTED | Isolation level para minimizar locks |
| PII masking | Mascara dados pessoais antes de retornar |
| 1MB limit | Trunca resultados acima de 1MB |
