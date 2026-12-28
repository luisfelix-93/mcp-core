package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/pgmonitor"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// PGMonitorConfig is the JSON structure stored in the auth-api integration config.
// It supports multiple databases per tenant with aliases.
type PGMonitorConfig struct {
	Databases    []PGDatabase `json:"databases"`
	DefaultAlias string       `json:"default_alias"`
	// Legacy: single database_url for backward compatibility
	DatabaseURL string `json:"database_url,omitempty"`
}

// PGDatabase represents a single PostgreSQL database endpoint.
type PGDatabase struct {
	Alias       string `json:"alias"`
	DatabaseURL string `json:"database_url"`
}

// PGMonitorTool allows the LLM to run pre-defined monitoring checks
// against PostgreSQL databases registered via the Toolbelt integration system.
// The database URL is never exposed to the LLM — it's fetched from the auth-api.
type PGMonitorTool struct {
	authClient domain.Authenticator
}

func NewPGMonitorTool(authClient domain.Authenticator) *PGMonitorTool {
	return &PGMonitorTool{authClient: authClient}
}

func (t *PGMonitorTool) Name() string {
	return "monitor_postgres"
}

func (t *PGMonitorTool) Description() string {
	return "Executa verificações de saúde e performance em bancos PostgreSQL (Neon, Supabase, etc.). " +
		"Monitora conexões, tamanho de tabelas, uso de índices, cache hit ratio, dead tuples, locks, " +
		"queries lentas e mais. Use check='all' para um health report completo. " +
		"NOTA: A connection string do banco é obtida automaticamente da integração cadastrada — " +
		"não é necessário (nem possível) fornecer URLs de conexão. " +
		"Se o tenant possui múltiplos bancos, especifique o 'database_alias'. " +
		"Alguns checks (ex: slow_queries) dependem de extensões que podem não estar disponíveis no tier gratuito."
}

func (t *PGMonitorTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"check": map[string]any{
				"type": "string",
				"description": "O tipo de verificação a executar. Use 'all' para um health report completo.",
				"enum": pgmonitor.AllCheckKeys(),
			},
			"database_alias": map[string]any{
				"type":        "string",
				"description": "Alias do banco a consultar (ex: 'neon-prod'). Se omitido, usa o banco default configurado.",
			},
			"output_format": map[string]any{
				"type":        "string",
				"description": "Formato de saída: 'markdown' (padrão, ideal para leitura) ou 'json' (estruturado).",
				"enum":        []string{"markdown", "json"},
			},
		},
		"required": []string{"check"},
	}
}

func (t *PGMonitorTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	// 1. Extract and validate input
	check, ok := args["check"].(string)
	if !ok || strings.TrimSpace(check) == "" {
		return "", fmt.Errorf("parâmetro 'check' é obrigatório (ex: 'all', 'connections', 'table_sizes')")
	}

	alias, _ := args["database_alias"].(string)

	outputFormat, _ := args["output_format"].(string)
	if outputFormat == "" {
		outputFormat = "markdown"
	}

	// 2. OTel tracing
	tracer := otel.Tracer("mcp-core/tools/pg_monitor")
	ctx, span := tracer.Start(ctx, "tool.pg_monitor.execute",
		trace.WithAttributes(
			attribute.String("tool.check", check),
			attribute.String("tool.alias", alias),
		),
	)
	defer span.End()

	// 3. Get database config from auth-api (Toolbelt pattern)
	var config PGMonitorConfig
	if err := AuthorizeAndParseConfig(ctx, t.authClient, "pg_monitor", 0.0, &config); err != nil {
		return "", err
	}

	// 4. Resolve database URL from config
	databaseURL, resolvedAlias, err := resolveDatabaseURL(config, alias)
	if err != nil {
		return "", err
	}

	span.SetAttributes(attribute.String("tool.resolved_alias", resolvedAlias))

	// 5. Create ephemeral client and run check(s)
	client := pgmonitor.NewClient(databaseURL)

	if check == "all" {
		results, err := client.RunAllChecks(ctx)
		if err != nil {
			return "", fmt.Errorf("erro ao executar health check: %w", err)
		}
		return formatResults(results, resolvedAlias, outputFormat)
	}

	result, err := client.RunCheck(ctx, check)
	if err != nil {
		return "", fmt.Errorf("erro ao executar check '%s': %w", check, err)
	}

	return formatResults([]pgmonitor.CheckResult{result}, resolvedAlias, outputFormat)
}

// resolveDatabaseURL finds the correct database URL from the config.
// Supports multi-database configs with aliases and single-database legacy format.
func resolveDatabaseURL(config PGMonitorConfig, requestedAlias string) (string, string, error) {
	// Legacy: single database_url (no alias system)
	if len(config.Databases) == 0 && config.DatabaseURL != "" {
		return config.DatabaseURL, "default", nil
	}

	if len(config.Databases) == 0 {
		return "", "", fmt.Errorf(
			"nenhum banco PostgreSQL configurado na integração 'pg_monitor'. " +
				"Cadastre ao menos um banco via auth-api com alias e database_url",
		)
	}

	// If no alias requested, use default
	targetAlias := requestedAlias
	if targetAlias == "" {
		targetAlias = config.DefaultAlias
	}

	// If still no alias (no default set), use first database
	if targetAlias == "" {
		db := config.Databases[0]
		return db.DatabaseURL, db.Alias, nil
	}

	// Find by alias
	for _, db := range config.Databases {
		if strings.EqualFold(db.Alias, targetAlias) {
			return db.DatabaseURL, db.Alias, nil
		}
	}

	// Not found — list available aliases
	available := make([]string, 0, len(config.Databases))
	for _, db := range config.Databases {
		available = append(available, db.Alias)
	}
	return "", "", fmt.Errorf(
		"alias '%s' não encontrado. Bancos disponíveis: %s",
		targetAlias, strings.Join(available, ", "),
	)
}

// formatResults converts check results to the requested output format.
func formatResults(results []pgmonitor.CheckResult, alias, format string) (string, error) {
	if format == "json" {
		data := pgmonitor.FormatJSON(results, alias)
		jsonBytes, err := json.MarshalIndent(data, "", "  ")
		if err != nil {
			return "", fmt.Errorf("erro ao serializar resposta: %w", err)
		}
		return string(jsonBytes), nil
	}

	return pgmonitor.FormatMarkdown(results, alias), nil
}
