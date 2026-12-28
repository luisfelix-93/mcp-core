package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/resilience"
	"mcp-core/internal/infrastructure/sqlclient"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// SQLQueryTool allows the LLM to execute read-only SELECT queries
// against SQL Server with production guardrails and LGPD compliance.
type SQLQueryTool struct {
	authClient domain.Authenticator
}

func NewSQLQueryTool(authClient domain.Authenticator) *SQLQueryTool {
	return &SQLQueryTool{authClient: authClient}
}

func (t *SQLQueryTool) Name() string {
	return "query_sql_server"
}

func (t *SQLQueryTool) Description() string {
	return "Executa uma consulta SELECT read-only no SQL Server de produção. " +
		"IMPORTANTE: Use discover_sql_schema ANTES para conhecer as colunas disponíveis. " +
		"A query será automaticamente protegida com NOLOCK, TOP limit e timeout de 10 segundos. " +
		"APENAS SELECT é permitido — qualquer outro comando será rejeitado. " +
		"Tabelas fora da whitelist do tenant serão bloqueadas. " +
		"Colunas com dados pessoais (LGPD) terão valores mascarados automaticamente."
}

func (t *SQLQueryTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": "Query SELECT SQL a executar. Apenas SELECT é permitido.",
			},
			"max_rows": map[string]any{
				"type":        "integer",
				"description": "Máximo de linhas a retornar (padrão: 100, máximo: 500)",
			},
			"output_format": map[string]any{
				"type":        "string",
				"description": "Formato de saída: 'json' (padrão) ou 'markdown'",
				"enum":        []string{"json", "markdown"},
			},
		},
		"required": []string{"query"},
	}
}

// queryResponse is the JSON structure returned by query_sql_server.
type queryResponse struct {
	QueryExecuted    string           `json:"query_executed"`
	RowCount         int              `json:"row_count"`
	Columns          []string         `json:"columns"`
	Rows             []map[string]any `json:"rows"`
	PIIMaskedColumns []string         `json:"pii_masked_columns,omitempty"`
	Warnings         []string         `json:"warnings,omitempty"`
	ExecutionTimeMs  int64            `json:"execution_time_ms"`
}

func (t *SQLQueryTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	// 1. Extract and validate input
	query, ok := args["query"].(string)
	if !ok || strings.TrimSpace(query) == "" {
		return "", fmt.Errorf("parâmetro 'query' é obrigatório e deve ser uma string com uma consulta SELECT")
	}

	maxRows := 100
	if m, ok := args["max_rows"].(float64); ok {
		maxRows = int(m)
	}
	if maxRows <= 0 {
		maxRows = 100
	}
	if maxRows > 500 {
		maxRows = 500
	}

	outputFormat, _ := args["output_format"].(string)
	if outputFormat == "" {
		outputFormat = "json"
	}

	tracer := otel.Tracer("mcp-core/tools/sql_query")
	ctx, span := tracer.Start(ctx, "tool.sql.query",
		trace.WithAttributes(
			attribute.String("tool.query", query),
			attribute.Int("tool.max_rows", maxRows),
		),
	)
	defer span.End()

	// 2. Get SQL config from auth-api (includes whitelist + PII config)
	var config sqlclient.SQLServerConfig
	if err := AuthorizeAndParseConfig(ctx, t.authClient, "sql_server", 0.0, &config); err != nil {
		return "", err
	}

	// 3. Sanitize the query (guardrail pipeline)
	sanitized, err := sqlclient.Sanitize(query, maxRows, config.AllowedTables)
	if err != nil {
		return "", fmt.Errorf("query rejeitada: %w", err)
	}

	// 4. Execute with timeout
	queryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	client := sqlclient.NewSQLClient(config)
	startTime := time.Now()

	rows, columns, err := client.QueryRows(queryCtx, sanitized.Query)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O servidor SQL Server está temporariamente inacessível (circuito aberto após falhas consecutivas). Tente novamente em instantes.", nil
		}
		if queryCtx.Err() == context.DeadlineExceeded {
			return "A query excedeu o timeout de 10 segundos. Tente uma consulta mais restritiva " +
				"(adicione filtros WHERE, reduza o número de colunas ou use TOP com valor menor).", nil
		}
		return "", fmt.Errorf("erro ao executar query: %w", err)
	}

	executionMs := time.Since(startTime).Milliseconds()

	// 5. Apply PII masking (LGPD compliance)
	masker := sqlclient.NewPIIMasker(config.PIIColumns)
	maskedRows, maskedColumns := masker.MaskResults(rows, columns)

	// 6. Collect warnings
	warnings := sanitized.Warnings
	if len(maskedColumns) > 0 {
		warnings = append(warnings, fmt.Sprintf("PII masking aplicado nas colunas: %s", strings.Join(maskedColumns, ", ")))
	}

	// 7. Format output
	if outputFormat == "markdown" {
		return formatQueryMarkdown(sanitized.Query, maskedRows, columns, maskedColumns, warnings, executionMs), nil
	}

	resp := queryResponse{
		QueryExecuted:    sanitized.Query,
		RowCount:         len(maskedRows),
		Columns:          columns,
		Rows:             maskedRows,
		PIIMaskedColumns: maskedColumns,
		Warnings:         warnings,
		ExecutionTimeMs:  executionMs,
	}

	data, err := json.MarshalIndent(resp, "", "  ")
	if err != nil {
		return "", fmt.Errorf("erro ao serializar resposta: %w", err)
	}
	return string(data), nil
}

func formatQueryMarkdown(query string, rows []map[string]any, columns []string, maskedCols []string, warnings []string, execMs int64) string {
	var b strings.Builder

	b.WriteString(fmt.Sprintf("## 📊 Resultados (%d linhas)\n\n", len(rows)))
	b.WriteString("**Query executada:**\n```sql\n")
	b.WriteString(query)
	b.WriteString("\n```\n\n")

	if len(rows) == 0 {
		b.WriteString("_Nenhum resultado encontrado._\n")
		return b.String()
	}

	// Build masked columns lookup for header annotation
	maskedLookup := make(map[string]bool, len(maskedCols))
	for _, mc := range maskedCols {
		maskedLookup[mc] = true
	}

	// Table header
	b.WriteString("|")
	for _, col := range columns {
		if maskedLookup[col] {
			b.WriteString(fmt.Sprintf(" %s 🔒 |", col))
		} else {
			b.WriteString(fmt.Sprintf(" %s |", col))
		}
	}
	b.WriteString("\n|")
	for range columns {
		b.WriteString("--------|")
	}
	b.WriteString("\n")

	// Table rows
	for _, row := range rows {
		b.WriteString("|")
		for _, col := range columns {
			val := row[col]
			if val == nil {
				b.WriteString(" NULL |")
			} else {
				b.WriteString(fmt.Sprintf(" %v |", val))
			}
		}
		b.WriteString("\n")
	}

	// Warnings and footer
	if len(maskedCols) > 0 {
		b.WriteString(fmt.Sprintf("\n> ⚠️ Colunas com 🔒 tiveram valores mascarados (LGPD): %s\n", strings.Join(maskedCols, ", ")))
	}

	if len(warnings) > 0 {
		b.WriteString("\n**Avisos:**\n")
		for _, w := range warnings {
			b.WriteString(fmt.Sprintf("- %s\n", w))
		}
	}

	b.WriteString(fmt.Sprintf("\n> ⏱ Tempo de execução: %dms\n", execMs))

	return b.String()
}
