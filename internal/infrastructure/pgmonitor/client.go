package pgmonitor

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// CheckResult holds the output of a single monitoring check.
type CheckResult struct {
	Key         string             `json:"key"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Columns     []string           `json:"columns"`
	Rows        []map[string]any   `json:"rows"`
	RowCount    int                `json:"row_count"`
	Status      string             `json:"status"` // "ok", "warning", "error", "unavailable"
	Message     string             `json:"message,omitempty"`
	DurationMs  int64              `json:"duration_ms"`
}

// Client is an ephemeral PostgreSQL client for monitoring checks.
// It opens a single connection, runs the requested checks, and closes.
type Client struct {
	databaseURL string
}

// NewClient creates a new ephemeral monitoring client.
func NewClient(databaseURL string) *Client {
	return &Client{databaseURL: ensureSSL(databaseURL)}
}

// RunCheck executes a single check by key and returns the result.
func (c *Client) RunCheck(ctx context.Context, key string) (CheckResult, error) {
	if key == "all" {
		return CheckResult{}, fmt.Errorf("use RunAllChecks for 'all'")
	}

	check, err := CheckByKey(key)
	if err != nil {
		return CheckResult{}, err
	}

	db, err := c.connect(ctx)
	if err != nil {
		return CheckResult{}, fmt.Errorf("falha ao conectar ao banco: %w", err)
	}
	defer db.Close()

	return c.executeCheck(ctx, db, check), nil
}

// RunAllChecks executes all checks in the catalog and returns results.
// Checks that fail (e.g., missing extensions) return graceful warnings.
func (c *Client) RunAllChecks(ctx context.Context) ([]CheckResult, error) {
	db, err := c.connect(ctx)
	if err != nil {
		return nil, fmt.Errorf("falha ao conectar ao banco: %w", err)
	}
	defer db.Close()

	// Detect available extensions upfront for graceful fallback
	availableExts := c.detectExtensions(ctx, db)

	checks := Registry()
	results := make([]CheckResult, 0, len(checks))

	for _, check := range checks {
		// Skip checks that require unavailable extensions
		if check.RequiresExt != "" && !availableExts[check.RequiresExt] {
			results = append(results, CheckResult{
				Key:         check.Key,
				Name:        check.Name,
				Description: check.Description,
				Status:      "unavailable",
				Message:     fmt.Sprintf("Extensão '%s' não está instalada neste banco. Este check não pode ser executado.", check.RequiresExt),
			})
			continue
		}

		result := c.executeCheck(ctx, db, check)
		results = append(results, result)
	}

	return results, nil
}

// connect opens an ephemeral connection to the PostgreSQL database.
func (c *Client) connect(ctx context.Context) (*sql.DB, error) {
	db, err := sql.Open("postgres", c.databaseURL)
	if err != nil {
		return nil, err
	}

	// Ephemeral: single connection, short lifetime
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(30 * time.Second)

	// Verify connectivity
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("banco não respondeu ao ping: %w", err)
	}

	return db, nil
}

// executeCheck runs a single check query and builds the result.
func (c *Client) executeCheck(ctx context.Context, db *sql.DB, check Check) CheckResult {
	start := time.Now()

	queryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	rows, err := db.QueryContext(queryCtx, check.Query)
	if err != nil {
		return CheckResult{
			Key:         check.Key,
			Name:        check.Name,
			Description: check.Description,
			Status:      "error",
			Message:     fmt.Sprintf("Erro ao executar query: %v", err),
			DurationMs:  time.Since(start).Milliseconds(),
		}
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return CheckResult{
			Key:         check.Key,
			Name:        check.Name,
			Description: check.Description,
			Status:      "error",
			Message:     fmt.Sprintf("Erro ao ler colunas: %v", err),
			DurationMs:  time.Since(start).Milliseconds(),
		}
	}

	var resultRows []map[string]any
	for rows.Next() {
		values := make([]any, len(columns))
		valuePtrs := make([]any, len(columns))
		for i := range values {
			valuePtrs[i] = &values[i]
		}

		if err := rows.Scan(valuePtrs...); err != nil {
			continue
		}

		row := make(map[string]any, len(columns))
		for i, col := range columns {
			val := values[i]
			// Convert []byte to string for readability
			if b, ok := val.([]byte); ok {
				row[col] = string(b)
			} else {
				row[col] = val
			}
		}
		resultRows = append(resultRows, row)
	}

	status := "ok"
	if len(resultRows) == 0 {
		status = "ok"
	}

	return CheckResult{
		Key:         check.Key,
		Name:        check.Name,
		Description: check.Description,
		Columns:     columns,
		Rows:        resultRows,
		RowCount:    len(resultRows),
		Status:      status,
		DurationMs:  time.Since(start).Milliseconds(),
	}
}

// detectExtensions queries pg_extension to determine which extensions are available.
func (c *Client) detectExtensions(ctx context.Context, db *sql.DB) map[string]bool {
	exts := make(map[string]bool)

	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	rows, err := db.QueryContext(queryCtx, "SELECT extname FROM pg_extension")
	if err != nil {
		return exts
	}
	defer rows.Close()

	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil {
			exts[name] = true
		}
	}
	return exts
}

// ensureSSL ensures the connection URL has sslmode=require if not specified.
// Neon and Supabase require SSL; this prevents accidental plaintext connections.
func ensureSSL(databaseURL string) string {
	u, err := url.Parse(databaseURL)
	if err != nil {
		return databaseURL
	}

	q := u.Query()
	if q.Get("sslmode") == "" {
		q.Set("sslmode", "require")
		u.RawQuery = q.Encode()
	}

	return u.String()
}

// sanitizeURLForLog removes password from database URL for safe logging.
func sanitizeURLForLog(databaseURL string) string {
	u, err := url.Parse(databaseURL)
	if err != nil {
		return "***"
	}
	if u.User != nil {
		u.User = url.UserPassword(u.User.Username(), "***")
	}
	// Also redact query params that might contain secrets
	q := u.Query()
	for key := range q {
		lower := strings.ToLower(key)
		if strings.Contains(lower, "password") || strings.Contains(lower, "token") {
			q.Set(key, "***")
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}
