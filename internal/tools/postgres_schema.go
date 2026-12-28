package tools

import (
	"context"
	"errors"
	"fmt"
	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/resilience"
	"mcp-core/internal/infrastructure/sqlclient"
	"strings"
	"time"
)

// PostgresSchemaDiscoveryTool exposes PostgreSQL schema metadata to the LLM.
type PostgresSchemaDiscoveryTool struct {
	authClient domain.Authenticator
}

func NewPostgresSchemaDiscoveryTool(authClient domain.Authenticator) *PostgresSchemaDiscoveryTool {
	return &PostgresSchemaDiscoveryTool{authClient: authClient}
}

func (t *PostgresSchemaDiscoveryTool) Name() string {
	return "discover_postgres_schema"
}

func (t *PostgresSchemaDiscoveryTool) Description() string {
	return "Descobre o schema de uma tabela ou view no PostgreSQL de produção. " +
		"Retorna colunas (com tipos e flags), índices e informações de PII. " +
		"Use ANTES de executar queries com query_postgres para saber os nomes exatos das colunas. " +
		"Se nenhuma tabela for informada, lista todas as tabelas permitidas para este tenant. " +
		"Colunas marcadas como PII (is_pii=true) terão valores mascarados nos resultados do query_postgres."
}

func (t *PostgresSchemaDiscoveryTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"table_name": map[string]any{
				"type":        "string",
				"description": "Nome da tabela a inspecionar no PostgreSQL. Se omitido, lista todas as tabelas permitidas.",
			},
			"schema_name": map[string]any{
				"type":        "string",
				"description": "Nome do schema (padrão: 'public')",
			},
			"output_format": map[string]any{
				"type":        "string",
				"description": "Formato de saída: 'json' (padrão) ou 'markdown'",
				"enum":        []string{"json", "markdown"},
			},
		},
	}
}

func (t *PostgresSchemaDiscoveryTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	var config sqlclient.PostgresConfig
	if err := AuthorizeAndParseConfig(ctx, t.authClient, "postgres", 0.0, &config); err != nil {
		return "", err
	}

	client := sqlclient.NewPostgresClient(config)

	queryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	tableName, _ := args["table_name"].(string)
	schemaName, _ := args["schema_name"].(string)
	if schemaName == "" {
		schemaName = "public"
	}

	outputFormat, _ := args["output_format"].(string)
	if outputFormat == "" {
		outputFormat = "json"
	}

	if tableName == "" {
		return t.listTables(queryCtx, client, config, outputFormat)
	}

	return t.inspectTable(queryCtx, client, tableName, schemaName, config, outputFormat)
}

func (t *PostgresSchemaDiscoveryTool) listTables(ctx context.Context, client *sqlclient.PostgresClient, config sqlclient.PostgresConfig, format string) (string, error) {
	tables, err := client.ListTables(ctx)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O servidor PostgreSQL está temporariamente inacessível (circuito aberto após falhas consecutivas). Tente novamente em instantes.", nil
		}
		return "", fmt.Errorf("erro ao listar tabelas do PostgreSQL: %w", err)
	}

	if len(tables) == 0 {
		return "Nenhuma tabela permitida encontrada para este tenant no PostgreSQL.", nil
	}

	if format == "markdown" {
		return formatTableListMarkdown(tables, config.Database), nil
	}

	resp := tableListResponse{
		Database: config.Database,
		Tables:   tables,
		Count:    len(tables),
	}
	return marshalJSON(resp)
}

func (t *PostgresSchemaDiscoveryTool) inspectTable(ctx context.Context, client *sqlclient.PostgresClient, tableName, schemaName string, config sqlclient.PostgresConfig, format string) (string, error) {
	// Whitelist validation
	if len(config.AllowedTables) > 0 {
		fullName := strings.ToLower(schemaName + "." + tableName)
		nameOnly := strings.ToLower(tableName)
		found := false
		for _, allowed := range config.AllowedTables {
			cleaned := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(allowed, `"`, ""), "'", ""))
			if cleaned == fullName || cleaned == nameOnly {
				found = true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("tabela '%s.%s' não está na lista de tabelas permitidas para este tenant", schemaName, tableName)
		}
	}

	schema, err := client.GetTableSchema(ctx, schemaName, tableName)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O servidor PostgreSQL está temporariamente inacessível. Tente novamente em instantes.", nil
		}
		return "", err
	}

	if format == "markdown" {
		return formatSchemaMarkdown(schema), nil
	}

	piiNotice := ""
	for _, col := range schema.Columns {
		if col.IsPII {
			piiNotice = "Colunas com is_pii=true terão valores mascarados automaticamente no query_postgres."
			break
		}
	}

	resp := schemaDiscoveryResponse{
		Table:         schema.Table,
		Schema:        schema.Schema,
		EstimatedRows: schema.EstimatedRows,
		Columns:       schema.Columns,
		Indexes:       schema.Indexes,
		PIINotice:     piiNotice,
	}
	return marshalJSON(resp)
}
