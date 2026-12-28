# Integração pg_monitor — Contrato de Configuração

## Visão Geral

A integração `pg_monitor` permite que a tool MCP `monitor_postgres` acesse bancos PostgreSQL de forma segura. A connection string é criptografada com AES-256-GCM no `auth-api` e nunca exposta no contexto da LLM.

## Formato de Configuração (JSON)

### Multi-database (recomendado)

```json
{
  "databases": [
    {
      "alias": "neon-prod",
      "database_url": "postgres://user:password@ep-example.us-east-2.aws.neon.tech/mydb?sslmode=require"
    },
    {
      "alias": "supabase-staging",
      "database_url": "postgres://postgres.xxxxx:password@aws-0-us-east-1.pooler.supabase.com:6543/postgres"
    }
  ],
  "default_alias": "neon-prod"
}
```

### Single-database (compatibilidade)

```json
{
  "database_url": "postgres://user:password@ep-example.us-east-2.aws.neon.tech/mydb?sslmode=require"
}
```

## Campos Sensíveis (Criptografados)

| Campo | Criptografado | Motivo |
|-------|:---:|--------|
| `database_url` | ✅ | Contém credenciais de acesso ao banco |
| `alias` | ❌ | Identificador público |
| `default_alias` | ❌ | Referência de alias |

> O campo `database_url` dentro de cada entry em `databases[]` é criptografado individualmente pelo pipeline de criptografia do `auth-api`.

## Cadastro via API

```bash
# Cadastrar integração pg_monitor
curl -X POST https://api.example.com/api/v1/tenants/{tenant_id}/integrations \
  -H "Authorization: Bearer {jwt_token}" \
  -H "Content-Type: application/json" \
  -d '{
    "tool_name": "pg_monitor",
    "config": {
      "databases": [
        {
          "alias": "neon-prod",
          "database_url": "postgres://user:pass@ep-xxx.us-east-2.aws.neon.tech/mydb?sslmode=require"
        }
      ],
      "default_alias": "neon-prod"
    }
  }'
```

## Uso pela LLM

```
Agent → monitor_postgres(check: "all")
Agent → monitor_postgres(check: "connections", database_alias: "supabase-staging")
Agent → monitor_postgres(check: "slow_queries", output_format: "json")
```

## Checks Disponíveis

| Check | Descrição | Requer Extensão? |
|-------|-----------|:---:|
| `connections` | Conexões ativas por estado | ❌ |
| `active_queries` | Queries em execução com duração | ❌ |
| `table_sizes` | Top 20 tabelas por tamanho | ❌ |
| `index_usage` | Tabelas com baixo uso de índices | ❌ |
| `cache_hit` | Taxa de acerto do buffer cache | ❌ |
| `seq_scans` | Tabelas com mais sequential scans | ❌ |
| `dead_tuples` | Tabelas com dead tuples (bloat) | ❌ |
| `locks` | Queries bloqueadas e bloqueadoras | ❌ |
| `slow_queries` | Top 10 queries mais lentas | ⚠️ `pg_stat_statements` |
| `vacuum_stats` | Último VACUUM/ANALYZE por tabela | ❌ |
| `database_size` | Tamanho total do banco | ❌ |
| `extensions` | Extensões instaladas | ❌ |
| `all` | Executa todos os checks acima | - |

## Notas para Providers

### Neon (Hobbyist)
- `sslmode=require` é obrigatório (forçado automaticamente pela tool se omitido)
- `pg_stat_statements` pode não estar disponível — o check `slow_queries` retorna aviso gracioso
- Connection pooling (PgBouncer) pode distorcer `pg_stat_activity`

### Supabase (Free Tier)
- Use a connection string com role `postgres` (não `authenticated`) para acessar `pg_stat_*`
- `pg_stat_statements` geralmente está habilitado
- Pooler (port 6543) vs Direct (port 5432) — a tool funciona com ambos
