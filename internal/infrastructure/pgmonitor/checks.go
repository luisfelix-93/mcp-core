package pgmonitor

import "fmt"

// Check represents a single monitoring check with its query and metadata.
type Check struct {
	Key         string
	Name        string
	Description string
	Query       string
	RequiresExt string // empty if always available, extension name otherwise
}

// Registry returns the full catalog of available PostgreSQL monitoring checks.
// Each check targets pg_stat_* views or pg_catalog functions that are generally
// accessible on hobbyist tiers of Neon, Supabase, and standard PostgreSQL.
func Registry() []Check {
	return []Check{
		{
			Key:         "connections",
			Name:        "Conexões Ativas",
			Description: "Distribuição de conexões por estado (active, idle, idle in transaction).",
			Query: `SELECT state, count(*) AS count
FROM pg_stat_activity
WHERE datname = current_database()
GROUP BY state
ORDER BY count DESC`,
		},
		{
			Key:         "active_queries",
			Name:        "Queries em Execução",
			Description: "Queries atualmente ativas com duração e PID.",
			Query: `SELECT pid,
       now() - query_start AS duration,
       state,
       LEFT(query, 200) AS query_preview
FROM pg_stat_activity
WHERE datname = current_database()
  AND state = 'active'
  AND pid <> pg_backend_pid()
ORDER BY duration DESC
LIMIT 20`,
		},
		{
			Key:         "table_sizes",
			Name:        "Tamanho das Tabelas",
			Description: "Top 20 tabelas por tamanho total (dados + índices).",
			Query: `SELECT schemaname || '.' || relname AS table_name,
       pg_size_pretty(pg_total_relation_size(relid)) AS total_size,
       pg_size_pretty(pg_relation_size(relid)) AS data_size,
       pg_size_pretty(pg_total_relation_size(relid) - pg_relation_size(relid)) AS index_size,
       n_live_tup AS estimated_rows
FROM pg_stat_user_tables
ORDER BY pg_total_relation_size(relid) DESC
LIMIT 20`,
		},
		{
			Key:         "index_usage",
			Name:        "Uso de Índices",
			Description: "Tabelas com baixo uso de índices (potenciais missing indexes).",
			Query: `SELECT schemaname || '.' || relname AS table_name,
       seq_scan,
       idx_scan,
       CASE WHEN (seq_scan + idx_scan) > 0
            THEN ROUND(100.0 * idx_scan / (seq_scan + idx_scan), 1)
            ELSE 0 END AS idx_usage_pct,
       n_live_tup AS estimated_rows
FROM pg_stat_user_tables
WHERE n_live_tup > 100
ORDER BY idx_usage_pct ASC, n_live_tup DESC
LIMIT 20`,
		},
		{
			Key:         "cache_hit",
			Name:        "Cache Hit Ratio",
			Description: "Taxa de acerto do buffer cache por tabela (ideal > 95%).",
			Query: `SELECT schemaname || '.' || relname AS table_name,
       heap_blks_read,
       heap_blks_hit,
       CASE WHEN (heap_blks_hit + heap_blks_read) > 0
            THEN ROUND(100.0 * heap_blks_hit / (heap_blks_hit + heap_blks_read), 2)
            ELSE 100 END AS cache_hit_pct
FROM pg_stat_user_tables
WHERE (heap_blks_hit + heap_blks_read) > 0
ORDER BY cache_hit_pct ASC
LIMIT 20`,
		},
		{
			Key:         "seq_scans",
			Name:        "Sequential Scans",
			Description: "Tabelas com mais sequential scans (candidatas a novos índices).",
			Query: `SELECT schemaname || '.' || relname AS table_name,
       seq_scan,
       seq_tup_read,
       n_live_tup AS estimated_rows
FROM pg_stat_user_tables
WHERE seq_scan > 0 AND n_live_tup > 100
ORDER BY seq_scan DESC
LIMIT 20`,
		},
		{
			Key:         "dead_tuples",
			Name:        "Dead Tuples (Bloat)",
			Description: "Tabelas com mais dead tuples aguardando VACUUM.",
			Query: `SELECT schemaname || '.' || relname AS table_name,
       n_live_tup,
       n_dead_tup,
       CASE WHEN n_live_tup > 0
            THEN ROUND(100.0 * n_dead_tup / n_live_tup, 1)
            ELSE 0 END AS dead_pct,
       last_vacuum,
       last_autovacuum
FROM pg_stat_user_tables
WHERE n_dead_tup > 0
ORDER BY n_dead_tup DESC
LIMIT 20`,
		},
		{
			Key:         "locks",
			Name:        "Locks Ativos",
			Description: "Queries bloqueadas e as queries que estão causando o bloqueio.",
			Query: `SELECT blocked_locks.pid AS blocked_pid,
       blocked_activity.query AS blocked_query,
       blocking_locks.pid AS blocking_pid,
       blocking_activity.query AS blocking_query
FROM pg_catalog.pg_locks blocked_locks
JOIN pg_catalog.pg_stat_activity blocked_activity
  ON blocked_activity.pid = blocked_locks.pid
JOIN pg_catalog.pg_locks blocking_locks
  ON blocking_locks.locktype = blocked_locks.locktype
  AND blocking_locks.database IS NOT DISTINCT FROM blocked_locks.database
  AND blocking_locks.relation IS NOT DISTINCT FROM blocked_locks.relation
  AND blocking_locks.page IS NOT DISTINCT FROM blocked_locks.page
  AND blocking_locks.tuple IS NOT DISTINCT FROM blocked_locks.tuple
  AND blocking_locks.virtualxid IS NOT DISTINCT FROM blocked_locks.virtualxid
  AND blocking_locks.transactionid IS NOT DISTINCT FROM blocked_locks.transactionid
  AND blocking_locks.classid IS NOT DISTINCT FROM blocked_locks.classid
  AND blocking_locks.objid IS NOT DISTINCT FROM blocked_locks.objid
  AND blocking_locks.objsubid IS NOT DISTINCT FROM blocked_locks.objsubid
  AND blocking_locks.pid != blocked_locks.pid
JOIN pg_catalog.pg_stat_activity blocking_activity
  ON blocking_activity.pid = blocking_locks.pid
WHERE NOT blocked_locks.granted`,
		},
		{
			Key:         "slow_queries",
			Name:        "Queries Mais Lentas",
			Description: "Top 10 queries por tempo médio de execução (requer pg_stat_statements).",
			RequiresExt: "pg_stat_statements",
			Query: `SELECT LEFT(query, 200) AS query_preview,
       calls,
       ROUND(mean_exec_time::numeric, 2) AS avg_time_ms,
       ROUND(total_exec_time::numeric, 2) AS total_time_ms,
       rows
FROM pg_stat_statements
WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
ORDER BY mean_exec_time DESC
LIMIT 10`,
		},
		{
			Key:         "vacuum_stats",
			Name:        "Estatísticas de VACUUM",
			Description: "Último VACUUM e ANALYZE por tabela.",
			Query: `SELECT schemaname || '.' || relname AS table_name,
       last_vacuum,
       last_autovacuum,
       last_analyze,
       last_autoanalyze,
       vacuum_count,
       autovacuum_count
FROM pg_stat_user_tables
ORDER BY COALESCE(last_autovacuum, '1970-01-01'::timestamp) ASC
LIMIT 20`,
		},
		{
			Key:         "database_size",
			Name:        "Tamanho do Banco",
			Description: "Tamanho total do banco de dados atual.",
			Query: `SELECT current_database() AS database_name,
       pg_size_pretty(pg_database_size(current_database())) AS total_size,
       pg_database_size(current_database()) AS size_bytes`,
		},
		{
			Key:         "extensions",
			Name:        "Extensões Instaladas",
			Description: "Lista de extensões PostgreSQL instaladas neste banco.",
			Query: `SELECT extname AS extension,
       extversion AS version
FROM pg_extension
ORDER BY extname`,
		},
	}
}

// CheckByKey returns a single check by its key, or an error if not found.
func CheckByKey(key string) (Check, error) {
	for _, c := range Registry() {
		if c.Key == key {
			return c, nil
		}
	}
	return Check{}, fmt.Errorf("check '%s' não encontrado no catálogo", key)
}

// AllCheckKeys returns all available check keys for schema validation.
func AllCheckKeys() []string {
	checks := Registry()
	keys := make([]string, 0, len(checks)+1)
	for _, c := range checks {
		keys = append(keys, c.Key)
	}
	keys = append(keys, "all")
	return keys
}
