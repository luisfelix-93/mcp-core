package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/resilience"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// DatadogConfig define o formato esperado da configuração Datadog no auth-api
type DatadogConfig struct {
	Site   string `json:"site"`    // ex: "datadoghq.com", "datadoghq.eu"
	ApiKey string `json:"api_key"`
	AppKey string `json:"app_key"`
}

type DatadogTool struct {
	authClient domain.Authenticator
	client     *resilience.ResilientHTTPClient
}

func NewDatadogTool(authClient domain.Authenticator) *DatadogTool {
	return &DatadogTool{
		authClient: authClient,
		client:     resilience.NewResilientHTTPClient("datadog", 15*time.Second),
	}
}

func (t *DatadogTool) Name() string {
	return "query_datadog_traces"
}

func (t *DatadogTool) Description() string {
	return "Consulta traces e spans de APM no Datadog para investigar erros de performance, " +
		"timeouts e exceções em microsserviços. Útil para diagnóstico de erros HTTP 5xx, " +
		"spans lentos e stacktraces de exceções em produção."
}

func (t *DatadogTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"service": map[string]any{
				"type":        "string",
				"description": "Nome do serviço a consultar no APM (ex: 'api-gateway', 'auth-service')",
			},
			"status": map[string]any{
				"type":        "string",
				"description": "Filtrar por status do span: 'error' para spans com erro, 'ok' para sucesso. Padrão: 'error'",
				"enum":        []string{"error", "ok"},
			},
			"since_minutes": map[string]any{
				"type":        "integer",
				"description": "Buscar traces dos últimos X minutos (padrão: 60, máximo: 1440)",
			},
			"query": map[string]any{
				"type":        "string",
				"description": "Filtro adicional em sintaxe Datadog (ex: 'resource_name:GET /api/users', '@http.status_code:500')",
			},
		},
		"required": []string{"service"},
	}
}

// Structs para deserializar a resposta da Datadog Trace Search API v2
type datadogSearchResponse struct {
	Data []datadogSpanEvent `json:"data"`
	Meta struct {
		Page struct {
			After string `json:"after"`
		} `json:"page"`
	} `json:"meta"`
}

type datadogSpanEvent struct {
	Attributes struct {
		Service      string            `json:"service"`
		ResourceName string            `json:"resource_name"`
		OperationName string           `json:"name"`
		Duration     int64             `json:"duration"` // nanoseconds
		Start        int64             `json:"start"`
		Status       string            `json:"status"` // "error" | "ok"
		Meta         map[string]string `json:"meta"`
		TraceID      string            `json:"trace_id"`
		SpanID       string            `json:"span_id"`
		ParentID     string            `json:"parent_id"`
		ErrorMessage string            `json:"error.message"`
		ErrorStack   string            `json:"error.stack"`
		ErrorType    string            `json:"error.type"`
	} `json:"attributes"`
}

func (t *DatadogTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	service, ok := args["service"].(string)
	if !ok || service == "" {
		return "", fmt.Errorf("parâmetro 'service' é obrigatório e deve ser uma string")
	}

	status := "error"
	if s, ok := args["status"].(string); ok && s != "" {
		status = s
	}

	sinceMins := 60
	if s, ok := args["since_minutes"].(float64); ok {
		sinceMins = int(s)
		if sinceMins > 1440 {
			sinceMins = 1440
		}
	}

	extraQuery := ""
	if q, ok := args["query"].(string); ok {
		extraQuery = q
	}

	tracer := otel.Tracer("mcp-core/tools/datadog")
	ctx, span := tracer.Start(ctx, "tool.datadog.query_traces",
		trace.WithAttributes(
			attribute.String("tool.service", service),
			attribute.String("tool.status", status),
			attribute.Int("tool.since_minutes", sinceMins),
		),
	)
	defer span.End()

	// 1. Obter configuração do Datadog via Toolbelt
	var config DatadogConfig
	if err := AuthorizeAndParseConfig(ctx, t.authClient, "datadog", 0.0, &config); err != nil {
		return "", err
	}

	// Validar config
	if config.Site == "" {
		config.Site = "datadoghq.com"
	}
	if config.ApiKey == "" {
		return "", fmt.Errorf("configuração inválida: 'api_key' está vazia. Verifique a integração 'datadog' no auth-api")
	}
	if config.AppKey == "" {
		return "", fmt.Errorf("configuração inválida: 'app_key' está vazia. A API de Traces requer Application Key")
	}

	// 2. Montar query de busca
	filterQuery := fmt.Sprintf("service:%s status:%s", service, status)
	if extraQuery != "" {
		filterQuery = fmt.Sprintf("%s %s", filterQuery, extraQuery)
	}

	now := time.Now()
	from := now.Add(-time.Duration(sinceMins) * time.Minute)

	requestBody := map[string]any{
		"filter": map[string]any{
			"query": filterQuery,
			"from":  from.Format(time.RFC3339),
			"to":    now.Format(time.RFC3339),
		},
		"sort": "-timestamp",
		"page": map[string]any{
			"limit": 10,
		},
	}

	bodyBytes, err := json.Marshal(requestBody)
	if err != nil {
		return "", fmt.Errorf("erro ao serializar body da requisição: %w", err)
	}

	apiURL := fmt.Sprintf("https://api.%s/api/v2/spans/events/search", config.Site)
	req, err := http.NewRequestWithContext(ctx, "POST", apiURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("erro ao criar requisição HTTP: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("DD-API-KEY", config.ApiKey)
	req.Header.Set("DD-APPLICATION-KEY", config.AppKey)

	resp, err := t.client.Do(req)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O serviço Datadog está temporariamente indisponível (circuito aberto após falhas consecutivas). Tente novamente em instantes.", nil
		}
		return "", fmt.Errorf("erro ao comunicar com a API Datadog: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Sprintf("A API do Datadog retornou erro HTTP %d. Verifique as credenciais e a query.", resp.StatusCode), nil
	}

	var ddResp datadogSearchResponse
	if err := json.NewDecoder(resp.Body).Decode(&ddResp); err != nil {
		return "", fmt.Errorf("erro ao decodificar resposta do Datadog: %w", err)
	}

	if len(ddResp.Data) == 0 {
		return fmt.Sprintf("Nenhum trace encontrado para serviço '%s' com status '%s' nos últimos %d minutos.", service, status, sinceMins), nil
	}

	// 3. Formatar saída em árvore resumida
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("🔍 Traces Datadog — Serviço: `%s` | Status: `%s` | Últimos %d min\n", service, status, sinceMins))
	builder.WriteString(strings.Repeat("─", 60))
	builder.WriteByte('\n')

	for i, event := range ddResp.Data {
		if i >= 10 {
			builder.WriteString(fmt.Sprintf("\n... e mais %d spans omitidos.\n", len(ddResp.Data)-10))
			break
		}

		attrs := event.Attributes
		durationMs := float64(attrs.Duration) / 1e6
		ts := time.Unix(0, attrs.Start).Format("15:04:05")

		builder.WriteString(fmt.Sprintf("\n📌 Span #%d [%s]\n", i+1, ts))
		builder.WriteString(fmt.Sprintf("   Resource: %s\n", attrs.ResourceName))
		builder.WriteString(fmt.Sprintf("   Operation: %s\n", attrs.OperationName))
		builder.WriteString(fmt.Sprintf("   Duration: %.2fms | Status: %s\n", durationMs, attrs.Status))

		if attrs.TraceID != "" {
			builder.WriteString(fmt.Sprintf("   TraceID: %s\n", attrs.TraceID))
		}

		// Informações de erro (se houver)
		if errMsg := attrs.ErrorMessage; errMsg != "" {
			builder.WriteString(fmt.Sprintf("   ❌ Error: %s\n", errMsg))
		}
		if errType := attrs.ErrorType; errType != "" {
			builder.WriteString(fmt.Sprintf("   Type: %s\n", errType))
		}
		if errStack := attrs.ErrorStack; errStack != "" {
			// Truncar stacktrace para economia de tokens
			lines := strings.Split(errStack, "\n")
			maxLines := 5
			if len(lines) > maxLines {
				lines = lines[:maxLines]
				lines = append(lines, "   ... (stacktrace truncado)")
			}
			builder.WriteString("   Stacktrace:\n")
			for _, line := range lines {
				builder.WriteString(fmt.Sprintf("     %s\n", strings.TrimSpace(line)))
			}
		}
	}

	return builder.String(), nil
}
