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

// MySQLQueryTool allows the LLM to execute read-only SELECT queries
// against MySQL with production guardrails and LGPD compliance.
type MySQLQueryTool struct {
	authClient domain.Authenticator
}

func NewMySQLQueryTool(authClient domain.Authenticator) *MySQLQueryTool {
	return &MySQLQueryTool{authClient: authClient}
}

func (t *MySQLQueryTool) Name() string {
	return "query_mysql"
}

func (t *MySQLQueryTool) Description() string {
	return "Executa uma consulta SELECT read-only no MySQL de produção. " +
		"IMPORTANTE: Use discover_mysql_schema ANTES para conhecer as tabelas e colunas disponíveis. " +
		"A query será automaticamente protegida com LIMIT, timeout de 10 segundos e sessão read-only. " +
		"APENAS SELECT é permitido — qualquer outro comando será rejeitado. " +
		"Tabelas fora da whitelist do tenant serão bloqueadas. " +
		"Colunas com dados pessoais (LGPD) terão valores mascarados automaticamente."
}

func (t *MySQLQueryTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": "Query SELECT SQL a executar no MySQL. Apenas SELECT é permitido.",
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

func (t *MySQLQueryTool) Execute(ctx context.Context, args map[string]any) (string, error) {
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

	tracer := otel.Tracer("mcp-core/tools/mysql_query")
	ctx, span := tracer.Start(ctx, "tool.mysql.query",
		trace.WithAttributes(
			attribute.String("tool.query", query),
			attribute.Int("tool.max_rows", maxRows),
		),
	)
	defer span.End()

	var config sqlclient.MySQLConfig
	if err := AuthorizeAndParseConfig(ctx, t.authClient, "mysql", 0.0, &config); err != nil {
		return "", err
	}

	sanitized, err := sqlclient.SanitizeWithDialect(query, maxRows, config.AllowedTables, sqlclient.DialectMySQL)
	if err != nil {
		return "", fmt.Errorf("query rejeitada: %w", err)
	}

	queryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	client := sqlclient.NewMySQLClient(config)
	startTime := time.Now()

	rows, columns, err := client.QueryRows(queryCtx, sanitized.Query)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O servidor MySQL está temporariamente inacessível (circuito aberto após falhas consecutivas). Tente novamente em instantes.", nil
		}
		if queryCtx.Err() == context.DeadlineExceeded {
			return "A query excedeu o timeout de 10 segundos. Tente uma consulta mais restritiva " +
				"(adicione filtros WHERE ou reduza o LIMIT).", nil
		}
		return "", fmt.Errorf("erro ao executar query no MySQL: %w", err)
	}

	executionMs := time.Since(startTime).Milliseconds()

	masker := sqlclient.NewPIIMasker(config.PIIColumns)
	maskedRows, maskedColumns := masker.MaskResults(rows, columns)

	warnings := sanitized.Warnings
	if len(maskedColumns) > 0 {
		warnings = append(warnings, fmt.Sprintf("PII masking aplicado nas colunas: %s", strings.Join(maskedColumns, ", ")))
	}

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
