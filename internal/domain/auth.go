package domain

import "context"

// IntegrationInfo representa uma integração ativa do tenant (sem dados sensíveis)
type IntegrationInfo struct {
	ToolName    string
	IsActive    bool
	Description string // Descrição segura sem secrets (ex: "Datadog - datadoghq.com")
}

type Authenticator interface {
	// Validate retorna um booleano de sucesso, o ID do Tenant e um possível erro
	Validate(ctx context.Context, token string) (bool, string, error)
	// AuthorizeToolExecution aprova o uso, cobra e retorna config da ferramenta
	AuthorizeToolExecution(ctx context.Context, token string, toolName string, cost float64) (bool, string, error)
	// ListIntegrations retorna as integrações ativas do tenant (para discovery pela LLM)
	ListIntegrations(ctx context.Context, token string) ([]IntegrationInfo, error)
	// CheckHealth verifica a conectividade e saúde da conexão gRPC com o auth-api
	CheckHealth(ctx context.Context) error
}

// AuditLogEntry contém os dados de uma chamada MCP para fins de auditoria
type AuditLogEntry struct {
	TenantID        string
	ApiKeyPrefix    string
	SessionID       string
	Method          string
	ToolName        string
	Status          string // "success" ou "error"
	ErrorMessage    string
	DurationMs      int32
	InputArguments  string // JSON mascarado
	ResponseContent string // Conteúdo truncado da resposta
}

// AuditLogger registra chamadas MCP para transparência do tenant
type AuditLogger interface {
	// LogAsync envia o log de forma assíncrona (fire-and-forget)
	LogAsync(entry AuditLogEntry)
}