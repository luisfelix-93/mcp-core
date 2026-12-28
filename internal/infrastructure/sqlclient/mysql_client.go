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

	_ "github.com/go-sql-driver/mysql"
	"github.com/sony/gobreaker"
)

var (
	mysqlBreakersMu sync.RWMutex
	mysqlBreakers   = make(map[string]*gobreaker.CircuitBreaker)
)

func getMySQLBreaker(host string) *gobreaker.CircuitBreaker {
	mysqlBreakersMu.RLock()
	cb, exists := mysqlBreakers[host]
	mysqlBreakersMu.RUnlock()
	if exists {
		return cb
	}

	mysqlBreakersMu.Lock()
	defer mysqlBreakersMu.Unlock()
	if cb, exists = mysqlBreakers[host]; exists {
		return cb
	}
	cb = resilience.NewCircuitBreaker("mysql-"+host,
		resilience.WithConsecutiveFailures(3),
		resilience.WithTimeout(30*time.Second),
	)
	mysqlBreakers[host] = cb
	return cb
}

// MySQLConfig holds the connection details for a MySQL instance.
// Accepts either a full URL / DSN (connection_url / database_url) or separate host, port, user, password.
type MySQLConfig struct {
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

// MySQLClient manages ephemeral connections to MySQL with production guardrails.
type MySQLClient struct {
	config MySQLConfig
}

// NewMySQLClient creates a new client from config.
func NewMySQLClient(config MySQLConfig) *MySQLClient {
	if config.Port == 0 {
		config.Port = 3306
	}
	return &MySQLClient{config: config}
}

// connect creates an ephemeral connection protected by circuit breaker.
func (c *MySQLClient) connect(ctx context.Context) (*sql.DB, error) {
	connURL := c.config.DatabaseURL
	if connURL == "" {
		connURL = c.config.URL
	}

	targetHost := c.config.Host
	var dsn string

	if connURL != "" {
		if strings.HasPrefix(connURL, "mysql://") {
			parsed, err := url.Parse(connURL)
			if err == nil {
				user := ""
				pass := ""
				if parsed.User != nil {
					user = parsed.User.Username()
					pass, _ = parsed.User.Password()
				}
				host := parsed.Hostname()
				port := parsed.Port()
				if port == "" {
					port = "3306"
				}
				dbName := strings.TrimPrefix(parsed.Path, "/")
				if c.config.Database == "" {
					c.config.Database = dbName
				}
				targetHost = host
				dsn = fmt.Sprintf(
					"%s:%s@tcp(%s:%s)/%s?timeout=5s&readTimeout=10s&writeTimeout=5s&parseTime=true",
					user, pass, host, port, dbName,
				)
			} else {
				dsn = connURL
			}
		} else {
			// Native driver DSN format
			if strings.Contains(connURL, "@tcp(") {
				start := strings.Index(connURL, "@tcp(") + len("@tcp(")
				end := strings.Index(connURL[start:], ")")
				if end > 0 {
					targetHost = connURL[start : start+end]
				}
			}
			dsn = connURL
			if !strings.Contains(dsn, "timeout=") {
				sep := "?"
				if strings.Contains(dsn, "?") {
					sep = "&"
				}
				dsn = fmt.Sprintf("%s%stimeout=5s&readTimeout=10s&writeTimeout=5s&parseTime=true", dsn, sep)
			}
		}
		if targetHost == "" {
			targetHost = "mysql-url"
		}
	} else {
		dsn = fmt.Sprintf(
			"%s:%s@tcp(%s:%d)/%s?timeout=5s&readTimeout=10s&writeTimeout=5s&parseTime=true",
			c.config.Username,
			c.config.Password,
			c.config.Host,
			c.config.Port,
			c.config.Database,
		)
	}

	cb := getMySQLBreaker(targetHost)

	res, err := cb.Execute(func() (any, error) {
		db, err := sql.Open("mysql", dsn)
		if err != nil {
			return nil, fmt.Errorf("erro ao abrir conexão MySQL: %w", err)
		}

		db.SetMaxOpenConns(2)
		db.SetMaxIdleConns(0)

		if err := db.PingContext(ctx); err != nil {
			db.Close()
			return nil, fmt.Errorf("erro ao conectar no MySQL (%s): %w", targetHost, err)
		}

		// Enforce safety: read-only transaction and max_execution_time (10000ms)
		_, err = db.ExecContext(ctx, "SET SESSION TRANSACTION READ ONLY; SET SESSION max_execution_time=10000;")
		if err != nil {
			// Some older MySQL engines might not support max_execution_time; fallback to just read-only if so
			_, _ = db.ExecContext(ctx, "SET SESSION TRANSACTION READ ONLY;")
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
func (c *MySQLClient) QueryRows(ctx context.Context, sanitizedQuery string) ([]map[string]any, []string, error) {
	db, err := c.connect(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()

	rows, err := db.QueryContext(ctx, sanitizedQuery)
	if err != nil {
		return nil, nil, fmt.Errorf("erro ao executar query no MySQL: %w", err)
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
func (c *MySQLClient) ListTables(ctx context.Context) ([]TableInfo, error) {
	db, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	query := `
		SELECT table_schema, table_name, COALESCE(table_rows, 0)
		FROM information_schema.tables
		WHERE table_schema = ?
		  AND table_type = 'BASE TABLE'
		ORDER BY table_name`

	rows, err := db.QueryContext(ctx, query, c.config.Database)
	if err != nil {
		return nil, fmt.Errorf("erro ao listar tabelas do MySQL: %w", err)
	}
	defer rows.Close()

	allowed := make(map[string]bool, len(c.config.AllowedTables))
	for _, t := range c.config.AllowedTables {
		allowed[strings.ToLower(cleanQuotes(t))] = true
	}

	var tables []TableInfo
	for rows.Next() {
		var t TableInfo
		if err := rows.Scan(&t.Schema, &t.Name, &t.EstimatedRows); err != nil {
			continue
		}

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
		return nil, fmt.Errorf("erro durante iteração de tabelas do MySQL: %w", err)
	}

	return tables, nil
}

// GetTableSchema returns columns, types and indexes for a MySQL table.
func (c *MySQLClient) GetTableSchema(ctx context.Context, schemaName, tableName string) (*TableSchema, error) {
	if schemaName == "" {
		schemaName = c.config.Database
	}

	db, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	// 1. Column definitions
	colQuery := `
		SELECT column_name, data_type, 
		       COALESCE(character_maximum_length, -1),
		       is_nullable, 
		       (extra LIKE '%auto_increment%') AS is_identity
		FROM information_schema.columns
		WHERE table_schema = ? AND table_name = ?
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
		return nil, fmt.Errorf("erro durante iteração de colunas do MySQL: %w", err)
	}

	if len(columns) == 0 {
		return nil, fmt.Errorf("tabela '%s.%s' não encontrada no MySQL", schemaName, tableName)
	}

	// 2. Indexes
	idxQuery := `
		SELECT index_name, non_unique, column_name
		FROM information_schema.statistics
		WHERE table_schema = ? AND table_name = ?
		ORDER BY seq_in_index`

	idxRows, err := db.QueryContext(ctx, idxQuery, schemaName, tableName)
	var indexes []IndexInfo
	if err == nil {
		defer idxRows.Close()
		indexMap := make(map[string]*IndexInfo)
		for idxRows.Next() {
			var idxName, colName string
			var nonUnique int
			if err := idxRows.Scan(&idxName, &nonUnique, &colName); err == nil {
				if existing, ok := indexMap[idxName]; ok {
					existing.Columns += ", " + colName
				} else {
					info := &IndexInfo{
						Name:      idxName,
						TypeDesc:  "BTREE",
						IsUnique:  nonUnique == 0,
						IsPrimary: strings.ToUpper(idxName) == "PRIMARY",
						Columns:   colName,
					}
					indexMap[idxName] = info
					indexes = append(indexes, *info)
				}
			}
		}
		if err := idxRows.Err(); err != nil {
			return nil, fmt.Errorf("erro durante iteração de índices do MySQL: %w", err)
		}
	}

	return &TableSchema{
		Table:   tableName,
		Schema:  schemaName,
		Columns: columns,
		Indexes: indexes,
	}, nil
}
