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
)

// SQLSchemaDiscoveryTool exposes SQL Server schema metadata to the LLM.
// It queries sys.* catalog views (ultra-lightweight) and marks PII columns.
type SQLSchemaDiscoveryTool struct {
	authClient domain.Authenticator
}

func NewSQLSchemaDiscoveryTool(authClient domain.Authenticator) *SQLSchemaDiscoveryTool {
	return &SQLSchemaDiscoveryTool{authClient: authClient}
}

func (t *SQLSchemaDiscoveryTool) Name() string {
	return "discover_sql_schema"
}

func (t *SQLSchemaDiscoveryTool) Description() string {
	return "Descobre o schema de uma tabela ou view no SQL Server de produção. " +
		"Retorna colunas (com tipos e flags), índices e contagem estimada de linhas. " +
		"Use ANTES de executar queries com query_sql_server para saber os nomes exatos das colunas. " +
		"Se nenhuma tabela for informada, lista todas as tabelas permitidas para este tenant. " +
		"Colunas marcadas como PII (is_pii=true) terão valores mascarados nos resultados do query_sql_server."
}

func (t *SQLSchemaDiscoveryTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"table_name": map[string]any{
				"type":        "string",
				"description": "Nome da tabela a inspecionar. Se omitido, lista todas as tabelas permitidas.",
			},
			"schema_name": map[string]any{
				"type":        "string",
				"description": "Nome do schema (padrão: 'dbo')",
			},
			"output_format": map[string]any{
				"type":        "string",
				"description": "Formato de saída: 'json' (padrão) ou 'markdown'",
				"enum":        []string{"json", "markdown"},
			},
		},
	}
}

// schemaDiscoveryResponse is the JSON structure returned when inspecting a table.
type schemaDiscoveryResponse struct {
	Table         string                  `json:"table"`
	Schema        string                  `json:"schema"`
	EstimatedRows int64                   `json:"estimated_rows"`
	Columns       []sqlclient.ColumnInfo  `json:"columns"`
	Indexes       []sqlclient.IndexInfo   `json:"indexes"`
	PIINotice     string                  `json:"pii_notice,omitempty"`
}

// tableListResponse is the JSON structure returned when listing tables.
type tableListResponse struct {
	Database string                 `json:"database"`
	Tables   []sqlclient.TableInfo  `json:"tables"`
	Count    int                    `json:"count"`
}

func (t *SQLSchemaDiscoveryTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	// 1. Get SQL config from auth-api
	var config sqlclient.SQLServerConfig
	if err := AuthorizeAndParseConfig(ctx, t.authClient, "sql_server", 0.0, &config); err != nil {
		return "", err
	}

	// 2. Create client and PII masker for column annotation
	client := sqlclient.NewSQLClient(config)
	masker := sqlclient.NewPIIMasker(config.PIIColumns)

	// 3. Enforce 10s timeout for all schema queries
	queryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	tableName, _ := args["table_name"].(string)
	schemaName, _ := args["schema_name"].(string)
	outputFormat, _ := args["output_format"].(string)
	if outputFormat == "" {
		outputFormat = "json"
	}

	// 4. Route: list tables or inspect specific table
	if tableName == "" {
		return t.listTables(queryCtx, client, config, outputFormat)
	}

	return t.inspectTable(queryCtx, client, masker, tableName, schemaName, config, outputFormat)
}

func (t *SQLSchemaDiscoveryTool) listTables(ctx context.Context, client *sqlclient.SQLClient, config sqlclient.SQLServerConfig, format string) (string, error) {
	tables, err := client.ListTables(ctx)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O servidor SQL Server está temporariamente inacessível (circuito aberto após falhas consecutivas). Tente novamente em instantes.", nil
		}
		return "", fmt.Errorf("erro ao listar tabelas: %w", err)
	}

	if len(tables) == 0 {
		return "Nenhuma tabela permitida encontrada para este tenant.", nil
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

func (t *SQLSchemaDiscoveryTool) inspectTable(ctx context.Context, client *sqlclient.SQLClient, masker *sqlclient.PIIMasker, tableName, schemaName string, config sqlclient.SQLServerConfig, format string) (string, error) {
	if schemaName == "" {
		schemaName = "dbo"
	}

	// Validate table is in whitelist
	if len(config.AllowedTables) > 0 {
		fullName := strings.ToLower(schemaName + "." + tableName)
		found := false
		for _, allowed := range config.AllowedTables {
			if strings.ToLower(allowed) == fullName {
				found = true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("tabela '%s.%s' não está na lista de tabelas permitidas para este tenant", schemaName, tableName)
		}
	}

	schema, err := client.QuerySchema(ctx, tableName, schemaName)
	if err != nil {
		return "", err
	}

	// Annotate PII columns
	for i := range schema.Columns {
		schema.Columns[i].IsPII = masker.IsPIIColumn(schema.Columns[i].Name)
	}

	if format == "markdown" {
		return formatSchemaMarkdown(schema), nil
	}

	resp := schemaDiscoveryResponse{
		Table:         schema.Table,
		Schema:        schema.Schema,
		EstimatedRows: schema.EstimatedRows,
		Columns:       schema.Columns,
		Indexes:       schema.Indexes,
	}

	// Add PII notice if any columns are PII
	for _, col := range schema.Columns {
		if col.IsPII {
			resp.PIINotice = "Colunas marcadas com is_pii=true terão valores mascarados nos resultados de query_sql_server."
			break
		}
	}

	return marshalJSON(resp)
}

func formatTableListMarkdown(tables []sqlclient.TableInfo, database string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("## 📊 Tabelas Permitidas — %s\n\n", database))
	b.WriteString("| Schema | Tabela | Linhas (estimado) |\n")
	b.WriteString("|--------|--------|------------------|\n")

	for _, t := range tables {
		b.WriteString(fmt.Sprintf("| %s | %s | %d |\n", t.Schema, t.Name, t.EstimatedRows))
	}

	b.WriteString(fmt.Sprintf("\n> Total: %d tabelas\n", len(tables)))
	return b.String()
}

func formatSchemaMarkdown(schema *sqlclient.TableSchema) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("## 📊 Schema: %s.%s (~%d linhas)\n\n", schema.Schema, schema.Table, schema.EstimatedRows))

	// Columns
	b.WriteString("### Colunas\n")
	b.WriteString("| Nome | Tipo | Nullable | Identity | PII |\n")
	b.WriteString("|------|------|----------|----------|-----|\n")

	for _, col := range schema.Columns {
		nullable := "❌"
		if col.IsNullable {
			nullable = "✅"
		}
		identity := "❌"
		if col.IsIdentity {
			identity = "✅"
		}
		pii := "-"
		if col.IsPII {
			pii = "🔒"
		}
		b.WriteString(fmt.Sprintf("| %s | %s | %s | %s | %s |\n", col.Name, col.TypeName, nullable, identity, pii))
	}

	// Indexes
	if len(schema.Indexes) > 0 {
		b.WriteString("\n### Índices\n")
		b.WriteString("| Nome | Tipo | Unique | PK | Colunas |\n")
		b.WriteString("|------|------|--------|----|--------|\n")

		for _, idx := range schema.Indexes {
			unique := "❌"
			if idx.IsUnique {
				unique = "✅"
			}
			pk := "❌"
			if idx.IsPrimary {
				pk = "✅"
			}
			b.WriteString(fmt.Sprintf("| %s | %s | %s | %s | %s |\n", idx.Name, idx.TypeDesc, unique, pk, idx.Columns))
		}
	}

	// PII notice
	hasPII := false
	for _, col := range schema.Columns {
		if col.IsPII {
			hasPII = true
			break
		}
	}
	if hasPII {
		b.WriteString("\n> ⚠️ Colunas com 🔒 (PII) terão valores mascarados no `query_sql_server`.\n")
	}

	return b.String()
}

func marshalJSON(v any) (string, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", fmt.Errorf("erro ao serializar resposta JSON: %w", err)
	}
	return string(data), nil
}
