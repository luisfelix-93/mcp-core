package sqlclient

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"mcp-core/internal/infrastructure/resilience"
	"net/url"
	"strings"
	"sync"
	"time"

	_ "github.com/lib/pq"
	"github.com/sony/gobreaker"
)

var (
	pgBreakersMu sync.RWMutex
	pgBreakers   = make(map[string]*gobreaker.CircuitBreaker)
)

func getPostgresBreaker(host string) *gobreaker.CircuitBreaker {
	pgBreakersMu.RLock()
	cb, exists := pgBreakers[host]
	pgBreakersMu.RUnlock()
	if exists {
		return cb
	}

	pgBreakersMu.Lock()
	defer pgBreakersMu.Unlock()
	if cb, exists = pgBreakers[host]; exists {
		return cb
	}
	cb = resilience.NewCircuitBreaker("postgres-"+host,
		resilience.WithConsecutiveFailures(3),
		resilience.WithTimeout(30*time.Second),
	)
	pgBreakers[host] = cb
	return cb
}

// PostgresConfig holds the connection details for a PostgreSQL instance.
// Accepts either a full URL (connection_url / database_url) or separate host, port, user, password.
type PostgresConfig struct {
	URL           string   `json:"connection_url"`
	DatabaseURL   string   `json:"database_url"`
	Host          string   `json:"sql_host"`
	Port          int      `json:"sql_port"`
	Database      string   `json:"sql_database"`
	Username      string   `json:"sql_user"`
	Password      string   `json:"sql_pass"`
	SSLMode       string   `json:"ssl_mode,omitempty"`
	AllowedTables []string `json:"allowed_tables"`
	PIIColumns    []string `json:"pii_columns"`
}

// PostgresClient manages ephemeral connections to PostgreSQL with production guardrails.
type PostgresClient struct {
	config PostgresConfig
}

// NewPostgresClient creates a new client from config.
func NewPostgresClient(config PostgresConfig) *PostgresClient {
	if config.Port == 0 {
		config.Port = 5432
	}
	if config.SSLMode == "" {
		config.SSLMode = "disable"
	}
	return &PostgresClient{config: config}
}

// connect creates an ephemeral connection protected by circuit breaker.
func (c *PostgresClient) connect(ctx context.Context) (*sql.DB, error) {
	connURL := c.config.DatabaseURL
	if connURL == "" {
		connURL = c.config.URL
	}

	targetHost := c.config.Host
	if connURL != "" {
		if parsed, err := url.Parse(connURL); err == nil && parsed.Hostname() != "" {
			targetHost = parsed.Hostname()
			if c.config.Database == "" {
				c.config.Database = strings.TrimPrefix(parsed.Path, "/")
			}
		} else if targetHost == "" {
			targetHost = "postgres-url"
		}
	} else {
		userInfo := url.UserPassword(c.config.Username, c.config.Password)
		connURL = fmt.Sprintf(
			"postgres://%s@%s:%d/%s?sslmode=%s&connect_timeout=5",
			userInfo.String(),
			c.config.Host,
			c.config.Port,
			c.config.Database,
			c.config.SSLMode,
		)
	}

	cb := getPostgresBreaker(targetHost)

	res, err := cb.Execute(func() (any, error) {
		db, err := sql.Open("postgres", connURL)
		if err != nil {
			return nil, fmt.Errorf("erro ao abrir conexão PostgreSQL: %w", err)
		}

		db.SetMaxOpenConns(2)
		db.SetMaxIdleConns(0)

		if err := db.PingContext(ctx); err != nil {
			db.Close()
			return nil, fmt.Errorf("erro ao conectar no PostgreSQL (%s:%d/%s): %w",
				c.config.Host, c.config.Port, c.config.Database, err)
		}

		// Enforce safety at session level: read-only transaction and statement timeout of 10s
		_, err = db.ExecContext(ctx, "SET statement_timeout = 10000; SET default_transaction_read_only = on;")
		if err != nil {
			db.Close()
			return nil, fmt.Errorf("erro ao configurar sessão read-only PostgreSQL: %w", err)
		}

		return db, nil
	})

	if err != nil {
		if errors.Is(err, gobreaker.ErrOpenState) || errors.Is(err, gobreaker.ErrTooManyRequests) {
			return nil, resilience.ErrCircuitOpen
		}
		return nil, err
	}

	return res.(*sql.DB), nil
}

// QueryRows executes a sanitized query and returns results as []map[string]any.
func (c *PostgresClient) QueryRows(ctx context.Context, sanitizedQuery string) ([]map[string]any, []string, error) {
	db, err := c.connect(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()

	rows, err := db.QueryContext(ctx, sanitizedQuery)
	if err != nil {
		return nil, nil, fmt.Errorf("erro ao executar query no PostgreSQL: %w", err)
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return nil, nil, fmt.Errorf("erro ao obter colunas: %w", err)
	}

	var results []map[string]any
	maxResultBytes := 1 * 1024 * 1024 // 1MB hard limit
	currentBytes := 0

	for rows.Next() {
		values := make([]any, len(columns))
		valuePtrs := make([]any, len(columns))
		for i := range values {
			valuePtrs[i] = &values[i]
		}

		if err := rows.Scan(valuePtrs...); err != nil {
			return nil, nil, fmt.Errorf("erro ao ler linha: %w", err)
		}

		row := make(map[string]any, len(columns))
		for i, col := range columns {
			val := values[i]
			if b, ok := val.([]byte); ok {
				val = string(b)
			}
			row[col] = val
		}

		rowJSON, _ := json.Marshal(row)
		currentBytes += len(rowJSON)
		if currentBytes > maxResultBytes {
			break
		}

		results = append(results, row)
	}

	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("erro durante iteração de resultados: %w", err)
	}

	return results, columns, nil
}

// ListTables returns tables filtered by the allowed_tables whitelist.
func (c *PostgresClient) ListTables(ctx context.Context) ([]TableInfo, error) {
	db, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	query := `
		SELECT table_schema, table_name
		FROM information_schema.tables
		WHERE table_schema NOT IN ('pg_catalog', 'information_schema')
		  AND table_type = 'BASE TABLE'
		ORDER BY table_schema, table_name`

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("erro ao listar tabelas do PostgreSQL: %w", err)
	}
	defer rows.Close()

	allowed := make(map[string]bool, len(c.config.AllowedTables))
	for _, t := range c.config.AllowedTables {
		allowed[strings.ToLower(cleanQuotes(t))] = true
	}

	var tables []TableInfo
	for rows.Next() {
		var t TableInfo
		if err := rows.Scan(&t.Schema, &t.Name); err != nil {
			continue
		}

		// Filter by whitelist if configured
		if len(allowed) > 0 {
			fullKey := strings.ToLower(t.Schema + "." + t.Name)
			nameOnly := strings.ToLower(t.Name)
			if !allowed[fullKey] && !allowed[nameOnly] {
				continue
			}
		}

		tables = append(tables, t)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("erro durante iteração de tabelas do PostgreSQL: %w", err)
	}

	return tables, nil
}

// GetTableSchema returns columns, types and indexes for a PostgreSQL table.
func (c *PostgresClient) GetTableSchema(ctx context.Context, schemaName, tableName string) (*TableSchema, error) {
	if schemaName == "" {
		schemaName = "public"
	}

	db, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	// 1. Get column definitions
	colQuery := `
		SELECT column_name, data_type, 
		       COALESCE(character_maximum_length, -1),
		       is_nullable, 
		       COALESCE(column_default LIKE 'nextval%', false) AS is_identity
		FROM information_schema.columns
		WHERE table_schema = $1 AND table_name = $2
		ORDER BY ordinal_position`

	rows, err := db.QueryContext(ctx, colQuery, schemaName, tableName)
	if err != nil {
		return nil, fmt.Errorf("erro ao consultar colunas: %w", err)
	}
	defer rows.Close()

	masker := NewPIIMasker(c.config.PIIColumns)
	var columns []ColumnInfo

	for rows.Next() {
		var col ColumnInfo
		var isNullableStr string
		var isIdentity bool
		if err := rows.Scan(&col.Name, &col.TypeName, &col.MaxLength, &isNullableStr, &isIdentity); err != nil {
			return nil, fmt.Errorf("erro ao ler coluna: %w", err)
		}
		col.IsNullable = strings.ToUpper(isNullableStr) == "YES"
		col.IsIdentity = isIdentity
		col.IsPII = masker.IsPIIColumn(col.Name)
		columns = append(columns, col)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("erro durante iteração de colunas do PostgreSQL: %w", err)
	}

	if len(columns) == 0 {
		return nil, fmt.Errorf("tabela '%s.%s' não encontrada no PostgreSQL", schemaName, tableName)
	}

	// 2. Get indexes
	idxQuery := `
		SELECT indexname, indexdef
		FROM pg_indexes
		WHERE schemaname = $1 AND tablename = $2`

	idxRows, err := db.QueryContext(ctx, idxQuery, schemaName, tableName)
	var indexes []IndexInfo
	if err == nil {
		defer idxRows.Close()
		for idxRows.Next() {
			var name, def string
			if err := idxRows.Scan(&name, &def); err == nil {
				isUnique := strings.Contains(strings.ToUpper(def), "UNIQUE")
				isPrimary := strings.Contains(strings.ToLower(name), "pkey")
				indexes = append(indexes, IndexInfo{
					Name:      name,
					TypeDesc:  "BTREE",
					IsUnique:  isUnique,
					IsPrimary: isPrimary,
					Columns:   def,
				})
			}
		}
		if err := idxRows.Err(); err != nil {
			return nil, fmt.Errorf("erro durante iteração de índices do PostgreSQL: %w", err)
		}
	}

	return &TableSchema{
		Table:   tableName,
		Schema:  schemaName,
		Columns: columns,
		Indexes: indexes,
	}, nil
}
