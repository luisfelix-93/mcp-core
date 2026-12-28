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

// ZabbixConfig define o formato esperado da configuração Zabbix no auth-api
type ZabbixConfig struct {
	ZabbixURL string `json:"zabbix_url"` // ex: "https://zabbix.empresa.com"
	AuthToken string `json:"auth_token"` // API Token (Zabbix 6.4+)
	Username  string `json:"username"`   // Fallback: login + password para Zabbix < 6.4
	Password  string `json:"password"`
}

type ZabbixTool struct {
	authClient domain.Authenticator
	client     *resilience.ResilientHTTPClient
}

func NewZabbixTool(authClient domain.Authenticator) *ZabbixTool {
	return &ZabbixTool{
		authClient: authClient,
		client:     resilience.NewResilientHTTPClient("zabbix", 10*time.Second),
	}
}

func (t *ZabbixTool) Name() string {
	return "get_zabbix_alerts"
}

func (t *ZabbixTool) Description() string {
	return "Busca alertas e triggers ativos no Zabbix para identificar problemas de infraestrutura " +
		"(CPU, memória, disco, rede, serviços). Retorna triggers com severidade Alta ou Desastre " +
		"que estão em estado de problema no momento, incluindo host afetado e duração."
}

func (t *ZabbixTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"min_severity": map[string]any{
				"type":        "integer",
				"description": "Severidade mínima dos triggers: 2=Warning, 3=Average, 4=High, 5=Disaster (padrão: 4)",
			},
			"host_group": map[string]any{
				"type":        "string",
				"description": "Filtrar por nome do grupo de hosts (ex: 'Linux Servers', 'Databases')",
			},
			"limit": map[string]any{
				"type":        "integer",
				"description": "Número máximo de alertas a retornar (padrão: 20, max: 50)",
			},
		},
		"required": []string{},
	}
}

// Structs para o protocolo JSON-RPC do Zabbix
type zabbixRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
	ID      int    `json:"id"`
	Auth    string `json:"auth,omitempty"` // Usado no Zabbix < 6.4
}

type zabbixRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    string `json:"data"`
	} `json:"error"`
	ID int `json:"id"`
}

type zabbixTrigger struct {
	TriggerID   string `json:"triggerid"`
	Description string `json:"description"`
	Priority    string `json:"priority"` // "0"-"5"
	LastChange  string `json:"lastchange"`
	Value       string `json:"value"` // "1" = PROBLEM
	Hosts       []struct {
		HostID string `json:"hostid"`
		Host   string `json:"host"`
		Name   string `json:"name"`
	} `json:"hosts"`
}

var severityNames = map[string]string{
	"0": "Not classified",
	"1": "Information",
	"2": "Warning",
	"3": "Average",
	"4": "High",
	"5": "Disaster",
}

var severityIcons = map[string]string{
	"0": "⚪",
	"1": "🔵",
	"2": "🟡",
	"3": "🟠",
	"4": "🔴",
	"5": "💀",
}

func (t *ZabbixTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	minSeverity := 4
	if s, ok := args["min_severity"].(float64); ok {
		minSeverity = int(s)
		if minSeverity < 0 {
			minSeverity = 0
		}
		if minSeverity > 5 {
			minSeverity = 5
		}
	}

	limit := 20
	if l, ok := args["limit"].(float64); ok {
		limit = int(l)
		if limit > 50 {
			limit = 50
		}
	}

	hostGroup := ""
	if hg, ok := args["host_group"].(string); ok {
		hostGroup = hg
	}

	tracer := otel.Tracer("mcp-core/tools/zabbix")
	ctx, span := tracer.Start(ctx, "tool.zabbix.get_alerts",
		trace.WithAttributes(
			attribute.Int("tool.min_severity", minSeverity),
			attribute.Int("tool.limit", limit),
			attribute.String("tool.host_group", hostGroup),
		),
	)
	defer span.End()

	// 1. Obter configuração do Zabbix via Toolbelt
	var config ZabbixConfig
	if err := AuthorizeAndParseConfig(ctx, t.authClient, "zabbix", 0.0, &config); err != nil {
		return "", err
	}

	config.ZabbixURL = strings.TrimSpace(config.ZabbixURL)
	if config.ZabbixURL == "" {
		return "", fmt.Errorf("configuração inválida: 'zabbix_url' está vazia. Verifique a integração 'zabbix' no auth-api")
	}
	config.ZabbixURL = strings.TrimRight(config.ZabbixURL, "/")

	// 2. Montar parâmetros do trigger.get
	params := map[string]any{
		"output":              []string{"triggerid", "description", "priority", "lastchange", "value"},
		"selectHosts":         []string{"hostid", "host", "name"},
		"only_true":           1,
		"active":              1,
		"expandDescription":   1,
		"sortfield":           "priority",
		"sortorder":           "DESC",
		"min_severity":        minSeverity,
		"limit":               limit,
		"filter":              map[string]any{"value": "1"}, // Apenas PROBLEM
	}

	// Filtro por grupo de hosts (se fornecido)
	if hostGroup != "" {
		params["group"] = hostGroup
	}

	// 3. Fazer chamada JSON-RPC
	rpcReq := zabbixRPCRequest{
		JSONRPC: "2.0",
		Method:  "trigger.get",
		Params:  params,
		ID:      1,
	}

	// Zabbix 6.4+: Bearer token via header. < 6.4: token no campo auth do body
	if config.AuthToken != "" {
		// Tenta o modo moderno primeiro (header Authorization)
		// Se falhar, o campo auth no body será usado como fallback
		rpcReq.Auth = config.AuthToken
	}

	bodyBytes, err := json.Marshal(rpcReq)
	if err != nil {
		return "", fmt.Errorf("erro ao serializar requisição JSON-RPC: %w", err)
	}

	apiURL := fmt.Sprintf("%s/api_jsonrpc.php", config.ZabbixURL)
	req, err := http.NewRequestWithContext(ctx, "POST", apiURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("erro ao criar requisição HTTP: %w", err)
	}
	req.Header.Set("Content-Type", "application/json-rpc")

	// Zabbix 6.4+: enviar token via header
	if config.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+config.AuthToken)
	}

	resp, err := t.client.Do(req)
	if err != nil {
		if errors.Is(err, resilience.ErrCircuitOpen) {
			return "⚠️ O serviço Zabbix está temporariamente indisponível (circuito aberto após falhas consecutivas). Tente novamente em instantes.", nil
		}
		return "", fmt.Errorf("erro ao comunicar com a API Zabbix: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("A API do Zabbix retornou erro HTTP %d.", resp.StatusCode), nil
	}

	var rpcResp zabbixRPCResponse
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		return "", fmt.Errorf("erro ao decodificar resposta JSON-RPC: %w", err)
	}

	if rpcResp.Error != nil {
		return fmt.Sprintf("Erro JSON-RPC do Zabbix: %s — %s", rpcResp.Error.Message, rpcResp.Error.Data), nil
	}

	var triggers []zabbixTrigger
	if err := json.Unmarshal(rpcResp.Result, &triggers); err != nil {
		return "", fmt.Errorf("erro ao parsear triggers do Zabbix: %w", err)
	}

	if len(triggers) == 0 {
		return fmt.Sprintf("✅ Nenhum trigger ativo com severidade ≥ %s encontrado no Zabbix.", severityNames[fmt.Sprintf("%d", minSeverity)]), nil
	}

	// 4. Formatar saída
	var builder strings.Builder
	builder.WriteString(fmt.Sprintf("🚨 Alertas Zabbix Ativos — Severidade ≥ %s\n", severityNames[fmt.Sprintf("%d", minSeverity)]))
	builder.WriteString(strings.Repeat("─", 60))
	builder.WriteByte('\n')

	for i, trigger := range triggers {
		icon := severityIcons[trigger.Priority]
		sevName := severityNames[trigger.Priority]

		hostName := "unknown"
		if len(trigger.Hosts) > 0 {
			hostName = trigger.Hosts[0].Name
			if hostName == "" {
				hostName = trigger.Hosts[0].Host
			}
		}

		// Calcular duração desde lastchange
		var duration string
		lastChangeUnix := parseInt64(trigger.LastChange)
		if lastChangeUnix > 0 {
			elapsed := time.Since(time.Unix(lastChangeUnix, 0))
			duration = formatDuration(elapsed)
		} else {
			duration = "desconhecida"
		}

		builder.WriteString(fmt.Sprintf("\n%s #%d [%s]\n", icon, i+1, sevName))
		builder.WriteString(fmt.Sprintf("   Host: %s\n", hostName))
		builder.WriteString(fmt.Sprintf("   Trigger: %s\n", trigger.Description))
		builder.WriteString(fmt.Sprintf("   Duração: %s\n", duration))
	}

	builder.WriteString(fmt.Sprintf("\nTotal: %d alertas ativos\n", len(triggers)))
	return builder.String(), nil
}

// parseInt64 converte uma string numérica para int64
func parseInt64(s string) int64 {
	var n int64
	fmt.Sscanf(s, "%d", &n)
	return n
}

// formatDuration formata uma duração de forma legível
func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		hours := int(d.Hours())
		mins := int(d.Minutes()) % 60
		return fmt.Sprintf("%dh%dm", hours, mins)
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	return fmt.Sprintf("%dd%dh", days, hours)
}
