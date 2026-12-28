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

	"github.com/sony/gobreaker"
	_ "github.com/microsoft/go-mssqldb"
)

var (
	sqlBreakersMu sync.RWMutex
	sqlBreakers   = make(map[string]*gobreaker.CircuitBreaker)
)

func getSQLBreaker(host string) *gobreaker.CircuitBreaker {
	sqlBreakersMu.RLock()
	cb, exists := sqlBreakers[host]
	sqlBreakersMu.RUnlock()
	if exists {
		return cb
	}

	sqlBreakersMu.Lock()
	defer sqlBreakersMu.Unlock()
	if cb, exists = sqlBreakers[host]; exists {
		return cb
	}
	cb = resilience.NewCircuitBreaker("sqlserver-"+host,
		resilience.WithConsecutiveFailures(3),
		resilience.WithTimeout(30*time.Second),
	)
	sqlBreakers[host] = cb
	return cb
}

// SQLServerConfig holds the connection details returned by auth-api.
// Accepts either a full URL (connection_url / database_url) or separate host, port, user, password.
type SQLServerConfig struct {
	URL           string   `json:"connection_url"`
	DatabaseURL   string   `json:"database_url"`
	Host          string   `json:"sql_host"`
	Port          int      `json:"sql_port"`
	Database      string   `json:"sql_database"`
	Username      string   `json:"sql_user"`
	Password      string   `json:"sql_pass"`
	AllowedTables []string `json:"allowed_tables"`
	PIIColumns    []string `json:"pii_columns"`
}

// TableInfo represents a table entry returned by ListTables.
type TableInfo struct {
	Schema        string `json:"schema"`
	Name          string `json:"name"`
	EstimatedRows int64  `json:"estimated_rows"`
}

// ColumnInfo represents a column in a table schema.
type ColumnInfo struct {
	Name       string `json:"name"`
	TypeName   string `json:"type"`
	MaxLength  int    `json:"max_length"`
	IsNullable bool   `json:"nullable"`
	IsIdentity bool   `json:"identity"`
	IsPII      bool   `json:"is_pii"`
}

// IndexInfo represents an index on a table.
type IndexInfo struct {
	Name      string `json:"name"`
	TypeDesc  string `json:"type"`
	IsUnique  bool   `json:"unique"`
	IsPrimary bool   `json:"primary"`
	Columns   string `json:"columns"`
}

// TableSchema holds the full schema metadata for a table.
type TableSchema struct {
	Table         string       `json:"table"`
	Schema        string       `json:"schema"`
	EstimatedRows int64        `json:"estimated_rows"`
	Columns       []ColumnInfo `json:"columns"`
	Indexes       []IndexInfo  `json:"indexes"`
}

// SQLClient manages ephemeral connections to SQL Server with production guardrails.
type SQLClient struct {
	config SQLServerConfig
}

// NewSQLClient creates a new client from auth-api config.
func NewSQLClient(config SQLServerConfig) *SQLClient {
	if config.Port == 0 {
		config.Port = 1433
	}
	return &SQLClient{config: config}
}

// connect creates an ephemeral database connection with strict guardrails and circuit breaker protection.
// The returned *sql.DB MUST be closed by the caller via defer db.Close().
func (c *SQLClient) connect(ctx context.Context) (*sql.DB, error) {
	connURL := c.config.DatabaseURL
	if connURL == "" {
		connURL = c.config.URL
	}

	targetHost := c.config.Host
	if connURL != "" {
		if parsed, err := url.Parse(connURL); err == nil && parsed.Hostname() != "" {
			targetHost = parsed.Hostname()
			if c.config.Database == "" {
				c.config.Database = parsed.Query().Get("database")
			}
		} else if targetHost == "" {
			targetHost = "sqlserver-url"
		}
	} else {
		connURL = fmt.Sprintf(
			"sqlserver://%s:%s@%s:%d?database=%s&connection+timeout=5&dial+timeout=5&encrypt=true&TrustServerCertificate=true&app+name=mcp-readonly&pool+size=2",
			c.config.Username,
			c.config.Password,
			c.config.Host,
			c.config.Port,
			c.config.Database,
		)
	}

	cb := getSQLBreaker(targetHost)

	res, err := cb.Execute(func() (any, error) {
		db, err := sql.Open("sqlserver", connURL)
		if err != nil {
			return nil, fmt.Errorf("erro ao abrir conexão SQL Server: %w", err)
		}

		// Strict pool limits to avoid impacting production
		db.SetMaxOpenConns(2)
		db.SetMaxIdleConns(0) // No idle connections — ephemeral usage

		if err := db.PingContext(ctx); err != nil {
			db.Close()
			return nil, fmt.Errorf("erro ao conectar no SQL Server (%s:%d/%s): %w",
				c.config.Host, c.config.Port, c.config.Database, err)
		}

		// Force READ UNCOMMITTED isolation level for minimal locking
		_, err = db.ExecContext(ctx, "SET TRANSACTION ISOLATION LEVEL READ UNCOMMITTED")
		if err != nil {
			db.Close()
			return nil, fmt.Errorf("erro ao configurar isolation level: %w", err)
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
// The query MUST have been sanitized by Sanitize() before calling this method.
// Returns: rows as maps, column names, and error.
func (c *SQLClient) QueryRows(ctx context.Context, sanitizedQuery string) ([]map[string]any, []string, error) {
	db, err := c.connect(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()

	rows, err := db.QueryContext(ctx, sanitizedQuery)
	if err != nil {
		return nil, nil, fmt.Errorf("erro ao executar query: %w", err)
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
			// Convert []byte to string for JSON-friendly output
			if b, ok := val.([]byte); ok {
				val = string(b)
			}
			row[col] = val
		}

		// Estimate row size for the 1MB limit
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
// Queries sys.tables + sys.partitions for lightweight metadata.
func (c *SQLClient) ListTables(ctx context.Context) ([]TableInfo, error) {
	db, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	query := `
		SELECT s.name AS schema_name, t.name AS table_name,
		       SUM(p.rows) AS row_count_estimate
		FROM sys.tables t WITH (NOLOCK)
		INNER JOIN sys.schemas s ON t.schema_id = s.schema_id
		INNER JOIN sys.partitions p ON t.object_id = p.object_id AND p.index_id IN (0,1)
		GROUP BY s.name, t.name
		ORDER BY s.name, t.name
		OPTION (MAXDOP 1)`

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("erro ao listar tabelas: %w", err)
	}
	defer rows.Close()

	// Build whitelist lookup for filtering
	allowed := make(map[string]bool, len(c.config.AllowedTables))
	for _, t := range c.config.AllowedTables {
		allowed[strings.ToLower(t)] = true
	}

	var tables []TableInfo
	for rows.Next() {
		var t TableInfo
		if err := rows.Scan(&t.Schema, &t.Name, &t.EstimatedRows); err != nil {
			return nil, fmt.Errorf("erro ao ler tabela: %w", err)
		}

		// Filter by whitelist
		fullName := strings.ToLower(t.Schema + "." + t.Name)
		if len(allowed) > 0 && !allowed[fullName] {
			continue
		}

		tables = append(tables, t)
	}

	return tables, rows.Err()
}

// QuerySchema returns detailed schema metadata for a specific table.
func (c *SQLClient) QuerySchema(ctx context.Context, tableName string, schemaName string) (*TableSchema, error) {
	if schemaName == "" {
		schemaName = "dbo"
	}

	db, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	objectRef := schemaName + "." + tableName

	// 1. Columns
	colQuery := `
		SELECT c.name, ty.name AS type_name, c.max_length, c.is_nullable, c.is_identity
		FROM sys.columns c WITH (NOLOCK)
		INNER JOIN sys.types ty ON c.user_type_id = ty.user_type_id
		WHERE c.object_id = OBJECT_ID(@p1)
		ORDER BY c.column_id
		OPTION (MAXDOP 1)`

	colRows, err := db.QueryContext(ctx, colQuery, objectRef)
	if err != nil {
		return nil, fmt.Errorf("erro ao consultar colunas de '%s': %w", objectRef, err)
	}
	defer colRows.Close()

	var columns []ColumnInfo
	for colRows.Next() {
		var col ColumnInfo
		if err := colRows.Scan(&col.Name, &col.TypeName, &col.MaxLength, &col.IsNullable, &col.IsIdentity); err != nil {
			return nil, fmt.Errorf("erro ao ler coluna: %w", err)
		}
		columns = append(columns, col)
	}
	if err := colRows.Err(); err != nil {
		return nil, err
	}

	if len(columns) == 0 {
		return nil, fmt.Errorf("tabela '%s' não encontrada ou sem colunas", objectRef)
	}

	// 2. Indexes (top 20)
	idxQuery := `
		SELECT TOP 20 i.name, i.type_desc, i.is_unique, i.is_primary_key,
		       STRING_AGG(col.name, ', ') WITHIN GROUP (ORDER BY ic.key_ordinal) AS columns
		FROM sys.indexes i WITH (NOLOCK)
		INNER JOIN sys.index_columns ic ON i.object_id = ic.object_id AND i.index_id = ic.index_id
		INNER JOIN sys.columns col ON ic.object_id = col.object_id AND ic.column_id = col.column_id
		WHERE i.object_id = OBJECT_ID(@p1) AND i.name IS NOT NULL
		GROUP BY i.name, i.type_desc, i.is_unique, i.is_primary_key
		OPTION (MAXDOP 1)`

	idxRows, err := db.QueryContext(ctx, idxQuery, objectRef)
	if err != nil {
		return nil, fmt.Errorf("erro ao consultar índices de '%s': %w", objectRef, err)
	}
	defer idxRows.Close()

	var indexes []IndexInfo
	for idxRows.Next() {
		var idx IndexInfo
		if err := idxRows.Scan(&idx.Name, &idx.TypeDesc, &idx.IsUnique, &idx.IsPrimary, &idx.Columns); err != nil {
			return nil, fmt.Errorf("erro ao ler índice: %w", err)
		}
		indexes = append(indexes, idx)
	}
	if err := idxRows.Err(); err != nil {
		return nil, err
	}

	// 3. Estimated row count
	var estimatedRows int64
	rowCountQuery := `
		SELECT ISNULL(SUM(p.rows), 0)
		FROM sys.partitions p WITH (NOLOCK)
		WHERE p.object_id = OBJECT_ID(@p1) AND p.index_id IN (0,1)
		OPTION (MAXDOP 1)`

	err = db.QueryRowContext(ctx, rowCountQuery, objectRef).Scan(&estimatedRows)
	if err != nil {
		estimatedRows = -1 // Unknown
	}

	return &TableSchema{
		Table:         tableName,
		Schema:        schemaName,
		EstimatedRows: estimatedRows,
		Columns:       columns,
		Indexes:       indexes,
	}, nil
}
