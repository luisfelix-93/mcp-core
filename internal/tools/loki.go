package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/resilience"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// LokiConfig define o formato esperado do JSON de configuração retornado pela auth-api
type LokiConfig struct {
	LokiURL  string `json:"loki_url"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type LokiTool struct {
	authClient domain.Authenticator
	client     *resilience.ResilientHTTPClient
}

func NewLokiTool(authClient domain.Authenticator) *LokiTool {
	return &LokiTool{
		authClient: authClient,
		client:     resilience.NewResilientHTTPClient("loki", 15*time.Second),
	}
}

func (t *LokiTool) Name() string {
	return "query_loki_logs"
}

func (t *LokiTool) Description() string {
	return "Executa uma consulta LogQL no Grafana Loki para buscar logs de aplicações. " +
		"Use isso para investigar erros, timeouts ou comportamentos de sistemas. " +
		"O parâmetro 'query' deve ser um LogQL válido, ex: {app=\"sftp\", env=\"prod\"} |= \"error\""
}

func (t *LokiTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": "A consulta LogQL (ex: {app=\"agendador\"} |= \"timeout\")",
			},
			"limit": map[string]any{
				"type":        "integer",
				"description": "Número máximo de linhas de log a retornar (padrão: 50, max: 200)",
			},
			"since_minutes": map[string]any{
				"type":        "integer",
				"description": "Buscar logs dos últimos X minutos (padrão: 60)",
			},
		},
		"required": []string{"query"},
	}
}

type lokiResponse struct {
	Data struct {
		Result []struct {
			Stream map[string]string `json:"stream"`
			Values [][]string        `json:"values"` // [timestamp_nano, log_line]
		} `json:"result"`
	} `json:"data"`
}

func (t *LokiTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	query, ok := args["query"].(string)
	if !ok {
		return "", fmt.Errorf("parâmetro 'query' é obrigatório e deve ser uma string")
	}

	limit := 50
	if l, ok := args["limit"].(float64); ok {
		limit = int(l)
		if limit > 200 { limit = 200}
	}

	sinceMins := 60 // default
	if s, ok:= args["since_minutes"].(float64); ok {
		sinceMins = int(s)
	}

	tracer := otel.Tracer("mcp-core/tools/loki")
	ctx, span := tracer.Start(ctx, "tool.loki.query",
		trace.WithAttributes(
			attribute.String("tool.query", query),
			attribute.Int("tool.limit", limit),
			attribute.Int("tool.since_minutes", sinceMins),
		),
	)
	defer span.End()

	// 1. Obter a configuração do Loki dinamicamente via "Toolbelt"
	var config LokiConfig
	// Usa "loki" como nome da integração para buscar a config salva no auth-api
	err := AuthorizeAndParseConfig(ctx, t.authClient, "loki", 0.0, &config)
	if err != nil {
		return "", err
	}

	// 2. Validar e sanitizar a URL do Loki
	config.LokiURL = strings.TrimSpace(config.LokiURL)
	if config.LokiURL == "" {
		return "", fmt.Errorf("configuração inválida: 'loki_url' está vazia. Verifique a configuração da integração 'loki' no auth-api")
	}
	if !strings.HasPrefix(config.LokiURL, "http://") && !strings.HasPrefix(config.LokiURL, "https://") {
		return "", fmt.Errorf("configuração inválida: 'loki_url' deve começar com http:// ou https://, recebido: %q", config.LokiURL)
	}
	// Remove trailing slash para evitar dupla barra na concatenação
	config.LokiURL = strings.TrimRight(config.LokiURL, "/")

	start := time.Now().Add(-time.Duration(sinceMins) * time.Minute).UnixNano()
	reqURL, err := url.Parse(fmt.Sprintf("%s/loki/api/v1/query_range", config.LokiURL))
	if err != nil {
		return "", fmt.Errorf("erro ao configurar URL do Loki: %w", err)
	}

	q := reqURL.Query()
	q.Add("query", query)
	q.Add("limit", fmt.Sprintf("%d", limit))
	q.Add("start", fmt.Sprintf("%d", start))
	reqURL.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, "GET", reqURL.String(), nil)
	if err != nil {
		return "", fmt.Errorf("erro ao criar requisição HTTP: %w", err)
	}

	// 2. Injetar credenciais no Request
	if config.Username != "" && config.Password != "" {
		req.SetBasicAuth(config.Username, config.Password)
	}

	resp, err := t.client.Do(req)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O serviço Loki está temporariamente indisponível (circuito aberto após falhas consecutivas). Tente novamente em instantes.", nil
		}
		return "", fmt.Errorf("erro ao executar requisição HTTP: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("A API do Loki retornou erro HTTP %d. Verifique se a queryLogQL está correta.", resp.StatusCode), nil
	}

	var lResp lokiResponse
	if err := json.NewDecoder(resp.Body).Decode(&lResp); err != nil {
		return "", fmt.Errorf("erro ao decodificar resposta JSON: %w", err)
	}

	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("Resultados da query LogQL: `%s`\n", query))
	builder.WriteString(strings.Repeat("-", 50))
	builder.WriteByte('\n')

	linhasEncontradas := 0
	for _, result := range lResp.Data.Result {
		app := result.Stream["app"]
		if app == "" {
			app = "unknown"
		}

		for _, val := range result.Values {
			if len(val) == 2 {
				logLine := strings.TrimSpace(val[1])
				builder.WriteString(fmt.Sprintf("[App: %s] %s\n", app, logLine))
				linhasEncontradas++
			}
		}
	}
	
	if linhasEncontradas == 0 {
		return fmt.Sprintf("A query `%s` não retornou nenhum log nos últimos %d minutos.", query, sinceMins), nil
	}
	return builder.String(), nil
}