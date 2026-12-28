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

// PrometheusConfig define o formato esperado da configuração do cliente Prometheus no auth-api
type PrometheusConfig struct {
	PrometheusURL string `json:"prometheus_url"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	BearerToken   string `json:"bearer_token"`
}

type PrometheusTool struct {
	authClient domain.Authenticator
	client     *resilience.ResilientHTTPClient
}

func NewPrometheusTool(authClient domain.Authenticator) *PrometheusTool {
	return &PrometheusTool{
		authClient: authClient,
		client:     resilience.NewResilientHTTPClient("prometheus", 15*time.Second),
	}
}

func (t *PrometheusTool) Name() string {
	return "query_prometheus"
}

func (t *PrometheusTool) Description() string {
	return "Executa uma consulta PromQL na API do Prometheus para obter métricas, contadores e séries temporais de infraestrutura ou serviços. " +
		"Use isso para analisar consumo de CPU, memória, latência de HTTP, uso de disco ou status dos nós/containers."
}

func (t *PrometheusTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"query": map[string]any{
				"type":        "string",
				"description": "A consulta PromQL (ex: up, rate(http_requests_total[5m]), node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes * 100)",
			},
			"since_minutes": map[string]any{
				"type":        "integer",
				"description": "Se fornecido (> 0), realiza uma busca em intervalo (query_range) dos últimos X minutos. Caso contrário, faz query instantânea.",
			},
			"step": map[string]any{
				"type":        "string",
				"description": "Resolução do intervalo para query_range (ex: '15s', '1m', '5m'). Padrão: '1m'. Usado apenas se since_minutes > 0.",
			},
		},
		"required": []string{"query"},
	}
}

type promResponse struct {
	Status    string `json:"status"`
	ErrorType string `json:"errorType,omitempty"`
	Error     string `json:"error,omitempty"`
	Data      struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Value  []any             `json:"value,omitempty"`  // [timestamp_float, "value_str"]
			Values [][]any           `json:"values,omitempty"` // [[timestamp_float, "value_str"], ...]
		} `json:"result"`
	} `json:"data"`
}

func (t *PrometheusTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	query, ok := args["query"].(string)
	if !ok {
		return "", fmt.Errorf("parâmetro 'query' é obrigatório e deve ser uma string")
	}

	sinceMins := 0
	if s, ok := args["since_minutes"].(float64); ok {
		sinceMins = int(s)
	}

	step := "1m"
	if st, ok := args["step"].(string); ok && st != "" {
		step = st
	}

	tracer := otel.Tracer("mcp-core/tools/prometheus")
	ctx, span := tracer.Start(ctx, "tool.prometheus.query",
		trace.WithAttributes(
			attribute.String("tool.query", query),
			attribute.Int("tool.since_minutes", sinceMins),
			attribute.String("tool.step", step),
		),
	)
	defer span.End()

	// 1. Obter a configuração do Prometheus via "Toolbelt"
	var config PrometheusConfig
	err := AuthorizeAndParseConfig(ctx, t.authClient, "prometheus", 0.0, &config)
	if err != nil {
		return "", err
	}

	// 2. Validar e sanitizar URL
	config.PrometheusURL = strings.TrimSpace(config.PrometheusURL)
	if config.PrometheusURL == "" {
		return "", fmt.Errorf("configuração inválida: 'prometheus_url' está vazia. Verifique a integração 'prometheus' no auth-api")
	}
	if !strings.HasPrefix(config.PrometheusURL, "http://") && !strings.HasPrefix(config.PrometheusURL, "https://") {
		return "", fmt.Errorf("configuração inválida: 'prometheus_url' deve começar com http:// ou https://, recebido: %q", config.PrometheusURL)
	}
	config.PrometheusURL = strings.TrimRight(config.PrometheusURL, "/")

	var reqURL *url.URL
	if sinceMins > 0 {
		end := time.Now().Unix()
		start := time.Now().Add(-time.Duration(sinceMins) * time.Minute).Unix()

		reqURL, err = url.Parse(fmt.Sprintf("%s/api/v1/query_range", config.PrometheusURL))
		if err != nil {
			return "", fmt.Errorf("erro ao montar URL da API Prometheus (query_range): %w", err)
		}
		q := reqURL.Query()
		q.Add("query", query)
		q.Add("start", fmt.Sprintf("%d", start))
		q.Add("end", fmt.Sprintf("%d", end))
		q.Add("step", step)
		reqURL.RawQuery = q.Encode()
	} else {
		reqURL, err = url.Parse(fmt.Sprintf("%s/api/v1/query", config.PrometheusURL))
		if err != nil {
			return "", fmt.Errorf("erro ao montar URL da API Prometheus (query): %w", err)
		}
		q := reqURL.Query()
		q.Add("query", query)
		reqURL.RawQuery = q.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, "GET", reqURL.String(), nil)
	if err != nil {
		return "", fmt.Errorf("erro ao criar requisição HTTP: %w", err)
	}

	// Injetar credenciais
	if config.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+config.BearerToken)
	} else if config.Username != "" && config.Password != "" {
		req.SetBasicAuth(config.Username, config.Password)
	}

	resp, err := t.client.Do(req)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O serviço Prometheus está temporariamente indisponível (circuito aberto após falhas consecutivas). Tente novamente em instantes.", nil
		}
		return "", fmt.Errorf("erro ao comunicar com o servidor Prometheus: %w", err)
	}
	defer resp.Body.Close()

	var pResp promResponse
	if err := json.NewDecoder(resp.Body).Decode(&pResp); err != nil {
		return "", fmt.Errorf("erro ao decodificar resposta do Prometheus: %w", err)
	}

	if pResp.Status != "success" {
		return fmt.Sprintf("A API do Prometheus retornou erro: %s (%s)", pResp.Error, pResp.ErrorType), nil
	}

	if len(pResp.Data.Result) == 0 {
		return fmt.Sprintf("A consulta PromQL `%s` não retornou dados (série vazia).", query), nil
	}

	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("Resultados da consulta PromQL: `%s` (ResultType: %s)\n", query, pResp.Data.ResultType))
	builder.WriteString(strings.Repeat("-", 60))
	builder.WriteByte('\n')

	totalPoints := 0
	for i, res := range pResp.Data.Result {
		if i >= 20 { // Limitar quantidade de séries exibidas para economizar tokens
			builder.WriteString(fmt.Sprintf("\n... e mais %d séries temporais omitidas para concisão.\n", len(pResp.Data.Result)-20))
			break
		}

		// Formatar labels em formato chave=valor
		var labels []string
		for k, v := range res.Metric {
			labels = append(labels, fmt.Sprintf("%s=%q", k, v))
		}
		labelStr := strings.Join(labels, ", ")
		if labelStr == "" {
			labelStr = "metric{}"
		}

		builder.WriteString(fmt.Sprintf("\nSérie #%d: {%s}\n", i+1, labelStr))

		// Formatar valores (Instant Query)
		if len(res.Value) == 2 {
			valStr := fmt.Sprintf("%v", res.Value[1])
			builder.WriteString(fmt.Sprintf("  • Valor atual: %s\n", valStr))
			totalPoints++
		}

		// Formatar valores (Range Query)
		if len(res.Values) > 0 {
			builder.WriteString("  • Histórico de pontos (amostra):\n")
			stepPrint := 1
			if len(res.Values) > 10 {
				stepPrint = len(res.Values) / 10
			}
			for j := 0; j < len(res.Values); j += stepPrint {
				vPair := res.Values[j]
				if len(vPair) == 2 {
					tsFloat, _ := vPair[0].(float64)
					tTime := time.Unix(int64(tsFloat), 0).Format("15:04:05")
					valStr := fmt.Sprintf("%v", vPair[1])
					builder.WriteString(fmt.Sprintf("    [%s] -> %s\n", tTime, valStr))
					totalPoints++
				}
			}
		}
	}

	if totalPoints == 0 {
		return fmt.Sprintf("A consulta PromQL `%s` executou com sucesso, mas não continha pontos legíveis.", query), nil
	}

	return builder.String(), nil
}
