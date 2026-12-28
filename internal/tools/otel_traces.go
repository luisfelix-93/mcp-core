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

// OTelTracesConfig define o formato esperado da configuração OpenTelemetry no auth-api
type OTelTracesConfig struct {
	TracesURL   string `json:"traces_url"`    // ex: "http://jaeger:16686" ou "http://tempo:3200"
	Username    string `json:"username"`      // Basic Auth (opcional)
	Password    string `json:"password"`      // Basic Auth (opcional)
	BearerToken string `json:"bearer_token"`  // Bearer Token (opcional)
	Backend     string `json:"backend"`       // "jaeger" (default) ou "tempo"
}

type OTelTracesTool struct {
	authClient domain.Authenticator
	client     *resilience.ResilientHTTPClient
}

func NewOTelTracesTool(authClient domain.Authenticator) *OTelTracesTool {
	return &OTelTracesTool{
		authClient: authClient,
		client:     resilience.NewResilientHTTPClient("otel-traces", 15*time.Second),
	}
}

func (t *OTelTracesTool) Name() string {
	return "query_otel_traces"
}

func (t *OTelTracesTool) Description() string {
	return "Consulta traces distribuídos em backends OpenTelemetry (Jaeger ou Grafana Tempo) " +
		"para rastrear o fluxo de requisições entre microsserviços. Permite buscar por serviço, " +
		"operação, tags (ex: error=true) ou diretamente por traceID."
}

func (t *OTelTracesTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"service": map[string]any{
				"type":        "string",
				"description": "Nome do serviço para buscar traces (ex: 'mcp-core', 'auth-api')",
			},
			"operation": map[string]any{
				"type":        "string",
				"description": "Nome da operação/endpoint a filtrar (ex: 'POST /mcp', 'AuthorizeToolExecution')",
			},
			"tags": map[string]any{
				"type":        "string",
				"description": "Filtro por tags em formato chave=valor (ex: 'error=true', 'http.status_code=500')",
			},
			"since_minutes": map[string]any{
				"type":        "integer",
				"description": "Buscar traces dos últimos X minutos (padrão: 60)",
			},
			"limit": map[string]any{
				"type":        "integer",
				"description": "Número máximo de traces a retornar (padrão: 10, max: 30)",
			},
			"trace_id": map[string]any{
				"type":        "string",
				"description": "Busca direta por traceID específico (ignora outros filtros se fornecido)",
			},
		},
		"required": []string{},
	}
}

// Structs para resposta do Jaeger API
type jaegerTracesResponse struct {
	Data   []jaegerTrace `json:"data"`
	Errors []struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	} `json:"errors"`
}

type jaegerTrace struct {
	TraceID string        `json:"traceID"`
	Spans   []jaegerSpan  `json:"spans"`
}

type jaegerSpan struct {
	TraceID       string          `json:"traceID"`
	SpanID        string          `json:"spanID"`
	OperationName string          `json:"operationName"`
	Duration      int64           `json:"duration"` // microseconds
	StartTime     int64           `json:"startTime"` // microseconds since epoch
	Tags          []jaegerTag     `json:"tags"`
	Logs          []jaegerLog     `json:"logs"`
	ProcessID     string          `json:"processID"`
	References    []struct {
		RefType string `json:"refType"`
		TraceID string `json:"traceID"`
		SpanID  string `json:"spanID"`
	} `json:"references"`
}

type jaegerTag struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Value any    `json:"value"`
}

type jaegerLog struct {
	Timestamp int64       `json:"timestamp"`
	Fields    []jaegerTag `json:"fields"`
}

func (t *OTelTracesTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	service, _ := args["service"].(string)
	operation, _ := args["operation"].(string)
	tags, _ := args["tags"].(string)
	traceID, _ := args["trace_id"].(string)

	sinceMins := 60
	if s, ok := args["since_minutes"].(float64); ok {
		sinceMins = int(s)
	}

	limit := 10
	if l, ok := args["limit"].(float64); ok {
		limit = int(l)
		if limit > 30 {
			limit = 30
		}
	}

	if service == "" && traceID == "" {
		return "", fmt.Errorf("informe ao menos 'service' ou 'trace_id' para a consulta")
	}

	tracer := otel.Tracer("mcp-core/tools/otel-traces")
	ctx, span := tracer.Start(ctx, "tool.otel_traces.query",
		trace.WithAttributes(
			attribute.String("tool.service", service),
			attribute.String("tool.trace_id", traceID),
			attribute.Int("tool.since_minutes", sinceMins),
			attribute.Int("tool.limit", limit),
		),
	)
	defer span.End()

	// 1. Obter configuração via Toolbelt
	var config OTelTracesConfig
	if err := AuthorizeAndParseConfig(ctx, t.authClient, "opentelemetry", 0.0, &config); err != nil {
		return "", err
	}

	config.TracesURL = strings.TrimSpace(config.TracesURL)
	if config.TracesURL == "" {
		return "", fmt.Errorf("configuração inválida: 'traces_url' está vazia. Verifique a integração 'opentelemetry' no auth-api")
	}
	config.TracesURL = strings.TrimRight(config.TracesURL, "/")

	if config.Backend == "" {
		config.Backend = "jaeger"
	}

	// 2. Executar a consulta adequada para o backend
	switch config.Backend {
	case "jaeger":
		return t.queryJaeger(ctx, config, service, operation, tags, traceID, sinceMins, limit)
	case "tempo":
		return t.queryTempo(ctx, config, service, operation, tags, traceID, sinceMins, limit)
	default:
		return "", fmt.Errorf("backend '%s' não suportado. Use 'jaeger' ou 'tempo'", config.Backend)
	}
}

func (t *OTelTracesTool) queryJaeger(ctx context.Context, config OTelTracesConfig, service, operation, tags, traceID string, sinceMins, limit int) (string, error) {
	var reqURL *url.URL
	var err error

	if traceID != "" {
		// Busca direta por traceID
		reqURL, err = url.Parse(fmt.Sprintf("%s/api/traces/%s", config.TracesURL, traceID))
	} else {
		// Busca por serviço com filtros
		reqURL, err = url.Parse(fmt.Sprintf("%s/api/traces", config.TracesURL))
		if err == nil {
			q := reqURL.Query()
			q.Set("service", service)
			q.Set("limit", fmt.Sprintf("%d", limit))
			q.Set("lookback", fmt.Sprintf("%dm", sinceMins))

			if operation != "" {
				q.Set("operation", operation)
			}
			if tags != "" {
				q.Set("tags", fmt.Sprintf("{%s}", tags))
			}
			reqURL.RawQuery = q.Encode()
		}
	}
	if err != nil {
		return "", fmt.Errorf("erro ao montar URL do Jaeger: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "GET", reqURL.String(), nil)
	if err != nil {
		return "", fmt.Errorf("erro ao criar requisição HTTP: %w", err)
	}
	t.setAuth(req, config)

	resp, err := t.client.Do(req)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O serviço de traces (Jaeger) está temporariamente indisponível (circuito aberto). Tente novamente em instantes.", nil
		}
		return "", fmt.Errorf("erro ao comunicar com o Jaeger: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("A API do Jaeger retornou erro HTTP %d.", resp.StatusCode), nil
	}

	// Para busca por traceID, a resposta é um objeto direto; para listagem, é um array
	var jaegerResp jaegerTracesResponse
	if traceID != "" {
		var singleTrace jaegerTrace
		var wrapper struct {
			Data []jaegerTrace `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&wrapper); err != nil {
			return "", fmt.Errorf("erro ao decodificar resposta do Jaeger: %w", err)
		}
		if len(wrapper.Data) > 0 {
			singleTrace = wrapper.Data[0]
		}
		jaegerResp.Data = []jaegerTrace{singleTrace}
	} else {
		if err := json.NewDecoder(resp.Body).Decode(&jaegerResp); err != nil {
			return "", fmt.Errorf("erro ao decodificar resposta do Jaeger: %w", err)
		}
	}

	if len(jaegerResp.Data) == 0 {
		if traceID != "" {
			return fmt.Sprintf("TraceID '%s' não encontrado no Jaeger.", traceID), nil
		}
		return fmt.Sprintf("Nenhum trace encontrado para serviço '%s' nos últimos %d minutos.", service, sinceMins), nil
	}

	return t.formatJaegerTraces(jaegerResp.Data, service, sinceMins), nil
}

func (t *OTelTracesTool) queryTempo(ctx context.Context, config OTelTracesConfig, service, operation, tags, traceID string, sinceMins, limit int) (string, error) {
	var reqURL *url.URL
	var err error

	if traceID != "" {
		reqURL, err = url.Parse(fmt.Sprintf("%s/api/traces/%s", config.TracesURL, traceID))
	} else {
		reqURL, err = url.Parse(fmt.Sprintf("%s/api/search", config.TracesURL))
		if err == nil {
			q := reqURL.Query()
			// TraceQL query
			traceQL := fmt.Sprintf("{resource.service.name=\"%s\"", service)
			if operation != "" {
				traceQL += fmt.Sprintf(" && name=\"%s\"", operation)
			}
			if tags != "" {
				// Parse tag=value format
				parts := strings.SplitN(tags, "=", 2)
				if len(parts) == 2 {
					traceQL += fmt.Sprintf(" && %s=%s", parts[0], parts[1])
				}
			}
			traceQL += "}"

			q.Set("q", traceQL)
			q.Set("limit", fmt.Sprintf("%d", limit))

			end := time.Now().Unix()
			start := time.Now().Add(-time.Duration(sinceMins) * time.Minute).Unix()
			q.Set("start", fmt.Sprintf("%d", start))
			q.Set("end", fmt.Sprintf("%d", end))

			reqURL.RawQuery = q.Encode()
		}
	}
	if err != nil {
		return "", fmt.Errorf("erro ao montar URL do Tempo: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "GET", reqURL.String(), nil)
	if err != nil {
		return "", fmt.Errorf("erro ao criar requisição HTTP: %w", err)
	}
	t.setAuth(req, config)

	resp, err := t.client.Do(req)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O serviço de traces (Tempo) está temporariamente indisponível (circuito aberto). Tente novamente em instantes.", nil
		}
		return "", fmt.Errorf("erro ao comunicar com o Tempo: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("A API do Tempo retornou erro HTTP %d.", resp.StatusCode), nil
	}

	if traceID != "" {
		// Tempo retorna a trace em formato OTLP/JSON para busca por traceID
		// Usamos o mesmo formato Jaeger para padronizar a saída
		var wrapper struct {
			Data []jaegerTrace `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&wrapper); err != nil {
			return "", fmt.Errorf("erro ao decodificar resposta do Tempo: %w", err)
		}
		if len(wrapper.Data) == 0 {
			return fmt.Sprintf("TraceID '%s' não encontrado no Tempo.", traceID), nil
		}
		return t.formatJaegerTraces(wrapper.Data, service, sinceMins), nil
	}

	// Resposta de search do Tempo
	var tempoResp struct {
		Traces []struct {
			TraceID           string  `json:"traceID"`
			RootServiceName   string  `json:"rootServiceName"`
			RootTraceName     string  `json:"rootTraceName"`
			DurationMs        float64 `json:"durationMs"`
			SpanSets          []struct {
				Matched int `json:"matched"`
			} `json:"spanSets"`
			StartTimeUnixNano string `json:"startTimeUnixNano"`
		} `json:"traces"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tempoResp); err != nil {
		return "", fmt.Errorf("erro ao decodificar resposta de busca do Tempo: %w", err)
	}

	if len(tempoResp.Traces) == 0 {
		return fmt.Sprintf("Nenhum trace encontrado para serviço '%s' nos últimos %d minutos.", service, sinceMins), nil
	}

	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("🔍 Traces (Tempo) — Serviço: `%s` | Últimos %d min\n", service, sinceMins))
	builder.WriteString(strings.Repeat("─", 60))
	builder.WriteByte('\n')

	for i, tr := range tempoResp.Traces {
		if i >= limit {
			break
		}
		builder.WriteString(fmt.Sprintf("\n📌 Trace #%d\n", i+1))
		builder.WriteString(fmt.Sprintf("   TraceID: %s\n", tr.TraceID))
		builder.WriteString(fmt.Sprintf("   Root: %s → %s\n", tr.RootServiceName, tr.RootTraceName))
		builder.WriteString(fmt.Sprintf("   Duration: %.2fms\n", tr.DurationMs))
	}

	builder.WriteString(fmt.Sprintf("\nTotal: %d traces encontrados\n", len(tempoResp.Traces)))
	return builder.String(), nil
}

func (t *OTelTracesTool) setAuth(req *http.Request, config OTelTracesConfig) {
	if config.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+config.BearerToken)
	} else if config.Username != "" && config.Password != "" {
		req.SetBasicAuth(config.Username, config.Password)
	}
}

func (t *OTelTracesTool) formatJaegerTraces(traces []jaegerTrace, service string, sinceMins int) string {
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("🔍 Traces (Jaeger) — Serviço: `%s` | Últimos %d min\n", service, sinceMins))
	builder.WriteString(strings.Repeat("─", 60))
	builder.WriteByte('\n')

	for i, tr := range traces {
		if i >= 10 {
			builder.WriteString(fmt.Sprintf("\n... e mais %d traces omitidos.\n", len(traces)-10))
			break
		}

		// Calcular duração total da trace e contar erros
		var minStart, maxEnd int64
		errorSpans := 0
		for _, sp := range tr.Spans {
			if minStart == 0 || sp.StartTime < minStart {
				minStart = sp.StartTime
			}
			endTime := sp.StartTime + sp.Duration
			if endTime > maxEnd {
				maxEnd = endTime
			}
			for _, tag := range sp.Tags {
				if tag.Key == "error" {
					if val, ok := tag.Value.(bool); ok && val {
						errorSpans++
					}
				}
			}
		}
		totalDurationMs := float64(maxEnd-minStart) / 1000.0

		builder.WriteString(fmt.Sprintf("\n📌 Trace #%d\n", i+1))
		builder.WriteString(fmt.Sprintf("   TraceID: %s\n", tr.TraceID))
		builder.WriteString(fmt.Sprintf("   Spans: %d | Duração: %.2fms | Erros: %d\n", len(tr.Spans), totalDurationMs, errorSpans))

		// Mostrar spans com erro (max 5)
		errorCount := 0
		for _, sp := range tr.Spans {
			hasError := false
			for _, tag := range sp.Tags {
				if tag.Key == "error" {
					if val, ok := tag.Value.(bool); ok && val {
						hasError = true
					}
				}
			}

			if hasError && errorCount < 5 {
				durationMs := float64(sp.Duration) / 1000.0
				builder.WriteString(fmt.Sprintf("   ❌ %s (%.2fms)\n", sp.OperationName, durationMs))

				// Extrair mensagem de erro das tags
				for _, tag := range sp.Tags {
					if tag.Key == "error.message" || tag.Key == "otel.status_description" {
						if msg, ok := tag.Value.(string); ok {
							builder.WriteString(fmt.Sprintf("      Erro: %s\n", truncate(msg, 200)))
						}
					}
				}

				// Extrair stacktrace dos logs
				for _, logEntry := range sp.Logs {
					for _, field := range logEntry.Fields {
						if field.Key == "stack" || field.Key == "error.stack" {
							if stack, ok := field.Value.(string); ok {
								lines := strings.Split(stack, "\n")
								maxLines := 3
								if len(lines) > maxLines {
									lines = lines[:maxLines]
									lines = append(lines, "      ... (truncado)")
								}
								for _, line := range lines {
									builder.WriteString(fmt.Sprintf("      %s\n", strings.TrimSpace(line)))
								}
							}
						}
					}
				}

				errorCount++
			}
		}

		// Se não tem spans com erro, mostrar os 3 spans mais lentos
		if errorCount == 0 && len(tr.Spans) > 0 {
			builder.WriteString("   Top spans (por duração):\n")
			shown := 0
			for _, sp := range tr.Spans {
				if shown >= 3 {
					break
				}
				durationMs := float64(sp.Duration) / 1000.0
				builder.WriteString(fmt.Sprintf("   • %s (%.2fms)\n", sp.OperationName, durationMs))
				shown++
			}
		}
	}

	return builder.String()
}

// truncate limita o tamanho de uma string
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
