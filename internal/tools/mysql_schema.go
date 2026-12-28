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

// MySQLSchemaDiscoveryTool exposes MySQL schema metadata to the LLM.
type MySQLSchemaDiscoveryTool struct {
	authClient domain.Authenticator
}

func NewMySQLSchemaDiscoveryTool(authClient domain.Authenticator) *MySQLSchemaDiscoveryTool {
	return &MySQLSchemaDiscoveryTool{authClient: authClient}
}

func (t *MySQLSchemaDiscoveryTool) Name() string {
	return "discover_mysql_schema"
}

func (t *MySQLSchemaDiscoveryTool) Description() string {
	return "Descobre o schema de uma tabela ou view no MySQL de produção. " +
		"Retorna colunas (com tipos e flags), índices e contagem estimada de linhas. " +
		"Use ANTES de executar queries com query_mysql para saber os nomes exatos das colunas. " +
		"Se nenhuma tabela for informada, lista todas as tabelas permitidas para este tenant. " +
		"Colunas marcadas como PII (is_pii=true) terão valores mascarados nos resultados do query_mysql."
}

func (t *MySQLSchemaDiscoveryTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"table_name": map[string]any{
				"type":        "string",
				"description": "Nome da tabela a inspecionar no MySQL. Se omitido, lista todas as tabelas permitidas.",
			},
			"schema_name": map[string]any{
				"type":        "string",
				"description": "Nome do banco/schema (padrão: banco configurado na conexão)",
			},
			"output_format": map[string]any{
				"type":        "string",
				"description": "Formato de saída: 'json' (padrão) ou 'markdown'",
				"enum":        []string{"json", "markdown"},
			},
		},
	}
}

func (t *MySQLSchemaDiscoveryTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	var config sqlclient.MySQLConfig
	if err := AuthorizeAndParseConfig(ctx, t.authClient, "mysql", 0.0, &config); err != nil {
		return "", err
	}

	client := sqlclient.NewMySQLClient(config)

	queryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	tableName, _ := args["table_name"].(string)
	schemaName, _ := args["schema_name"].(string)
	if schemaName == "" {
		schemaName = config.Database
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

func (t *MySQLSchemaDiscoveryTool) listTables(ctx context.Context, client *sqlclient.MySQLClient, config sqlclient.MySQLConfig, format string) (string, error) {
	tables, err := client.ListTables(ctx)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O servidor MySQL está temporariamente inacessível (circuito aberto após falhas consecutivas). Tente novamente em instantes.", nil
		}
		return "", fmt.Errorf("erro ao listar tabelas do MySQL: %w", err)
	}

	if len(tables) == 0 {
		return "Nenhuma tabela permitida encontrada para este tenant no MySQL.", nil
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

func (t *MySQLSchemaDiscoveryTool) inspectTable(ctx context.Context, client *sqlclient.MySQLClient, tableName, schemaName string, config sqlclient.MySQLConfig, format string) (string, error) {
	// Whitelist validation
	if len(config.AllowedTables) > 0 {
		fullName := strings.ToLower(schemaName + "." + tableName)
		nameOnly := strings.ToLower(tableName)
		found := false
		for _, allowed := range config.AllowedTables {
			cleaned := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(allowed, "`", ""), "'", ""))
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
			return "⚠️ O servidor MySQL está temporariamente inacessível. Tente novamente em instantes.", nil
		}
		return "", err
	}

	if format == "markdown" {
		return formatSchemaMarkdown(schema), nil
	}

	piiNotice := ""
	for _, col := range schema.Columns {
		if col.IsPII {
			piiNotice = "Colunas com is_pii=true terão valores mascarados automaticamente no query_mysql."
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
