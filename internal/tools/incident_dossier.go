package tools

import (
	"context"
	"fmt"
	"mcp-core/internal/domain"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// IncidentDossierTool é uma meta-tool que orquestra chamadas concorrentes
// a Loki, Prometheus e RAG para gerar um dossiê unificado de incidente.
// Reduz o número de roundtrips da LLM de 3-4 para 1.
type IncidentDossierTool struct {
	lokiTool       domain.Tool
	prometheusTool domain.Tool
	ragTool        domain.Tool
}

func NewIncidentDossierTool(lokiTool, prometheusTool, ragTool domain.Tool) *IncidentDossierTool {
	return &IncidentDossierTool{
		lokiTool:       lokiTool,
		prometheusTool: prometheusTool,
		ragTool:        ragTool,
	}
}

func (t *IncidentDossierTool) Name() string {
	return "analyze_incident_context"
}

func (t *IncidentDossierTool) Description() string {
	return "Análise cruzada de incidentes: executa simultaneamente consultas em Loki (logs de erros), " +
		"Prometheus (taxa de erro e latência) e Base de Conhecimento (runbooks e incidentes passados) " +
		"para um serviço, gerando um dossiê unificado instantâneo. Use esta ferramenta como primeiro " +
		"passo ao investigar qualquer incidente — ela reduz 3 chamadas separadas para 1."
}

func (t *IncidentDossierTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"service_name": map[string]any{
				"type":        "string",
				"description": "Nome do serviço ou aplicação a investigar (ex: 'api-gateway', 'payment-service')",
			},
			"time_range_minutes": map[string]any{
				"type":        "integer",
				"description": "Janela de tempo em minutos para buscar dados (padrão: 30)",
			},
			"optional_query": map[string]any{
				"type":        "string",
				"description": "Contexto adicional (ex: 'ConnectionTimeout', 'HTTP 503', 'NullPointerException')",
			},
		},
		"required": []string{"service_name"},
	}
}

// dossierSection armazena o resultado de uma sub-tool
type dossierSection struct {
	title   string
	icon    string
	content string
	err     error
}

func (t *IncidentDossierTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	serviceName, ok := args["service_name"].(string)
	if !ok || serviceName == "" {
		return "", fmt.Errorf("parâmetro 'service_name' é obrigatório")
	}

	timeRange := 30
	if tr, ok := args["time_range_minutes"].(float64); ok && tr > 0 {
		timeRange = int(tr)
	}

	optionalQuery := ""
	if oq, ok := args["optional_query"].(string); ok {
		optionalQuery = oq
	}

	tracer := otel.Tracer("mcp-core/tools/incident-dossier")
	ctx, span := tracer.Start(ctx, "tool.incident_dossier.analyze",
		trace.WithAttributes(
			attribute.String("tool.service_name", serviceName),
			attribute.Int("tool.time_range_minutes", timeRange),
			attribute.String("tool.optional_query", optionalQuery),
		),
	)
	defer span.End()

	// Timeout global para todas as sub-tools
	dossierCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// Executar as 3 sub-tools concorrentemente
	sections := make([]dossierSection, 3)
	var wg sync.WaitGroup
	wg.Add(3)

	// 1. Loki — buscar logs de erros
	go func() {
		defer wg.Done()
		_, childSpan := tracer.Start(dossierCtx, "tool.incident_dossier.loki")
		defer childSpan.End()

		lokiQuery := fmt.Sprintf(`{app="%s"} |= "error" or "fatal" or "panic"`, serviceName)
		if optionalQuery != "" {
			lokiQuery = fmt.Sprintf(`{app="%s"} |= "%s"`, serviceName, optionalQuery)
		}

		result, err := t.lokiTool.Execute(dossierCtx, map[string]any{
			"query":         lokiQuery,
			"limit":         float64(30),
			"since_minutes": float64(timeRange),
		})
		sections[0] = dossierSection{
			title:   "Logs Recentes (Loki)",
			icon:    "📋",
			content: result,
			err:     err,
		}
	}()

	// 2. Prometheus — buscar taxa de erro e latência
	go func() {
		defer wg.Done()
		_, childSpan := tracer.Start(dossierCtx, "tool.incident_dossier.prometheus")
		defer childSpan.End()

		// Taxa de erro HTTP 5xx nos últimos 5 minutos
		promQuery := fmt.Sprintf(
			`sum(rate(http_requests_total{service="%s",code=~"5.."}[5m])) by (code)`,
			serviceName,
		)

		result, err := t.prometheusTool.Execute(dossierCtx, map[string]any{
			"query":         promQuery,
			"since_minutes": float64(timeRange),
			"step":          "1m",
		})
		sections[1] = dossierSection{
			title:   "Métricas de Erro (Prometheus)",
			icon:    "📊",
			content: result,
			err:     err,
		}
	}()

	// 3. RAG — buscar runbooks e incidentes passados
	go func() {
		defer wg.Done()
		_, childSpan := tracer.Start(dossierCtx, "tool.incident_dossier.rag")
		defer childSpan.End()

		ragQuery := fmt.Sprintf("%s error", serviceName)
		if optionalQuery != "" {
			ragQuery = fmt.Sprintf("%s %s", serviceName, optionalQuery)
		}

		result, err := t.ragTool.Execute(dossierCtx, map[string]any{
			"query": ragQuery,
			"limit": float64(3),
		})
		sections[2] = dossierSection{
			title:   "Conhecimento Base (RAG)",
			icon:    "📚",
			content: result,
			err:     err,
		}
	}()

	wg.Wait()

	// Consolidar dossiê
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("🔎 Dossiê de Incidente — `%s` (últimos %d min)\n", serviceName, timeRange))
	builder.WriteString(strings.Repeat("═", 60))
	builder.WriteByte('\n')

	for _, section := range sections {
		builder.WriteString(fmt.Sprintf("\n%s %s\n", section.icon, section.title))
		builder.WriteString(strings.Repeat("─", 50))
		builder.WriteByte('\n')

		if section.err != nil {
			// Fallback parcial: a sub-tool falhou mas não abortamos o dossiê
			builder.WriteString(fmt.Sprintf("⚠️ Indisponível: %s\n", section.err.Error()))
		} else if section.content == "" {
			builder.WriteString("ℹ️ Sem dados encontrados.\n")
		} else {
			builder.WriteString(section.content)
			builder.WriteString("\n")
		}
	}

	builder.WriteString(strings.Repeat("═", 60))
	builder.WriteByte('\n')
	builder.WriteString("💡 Dossiê gerado automaticamente pela análise cruzada.\n")

	return builder.String(), nil
}
