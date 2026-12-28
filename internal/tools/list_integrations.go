package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"mcp-core/internal/domain"
)

type ListIntegrationsTool struct {
	authClient domain.Authenticator
}

func NewListIntegrationsTool(authClient domain.Authenticator) *ListIntegrationsTool {
	return &ListIntegrationsTool{authClient: authClient}
}

func (t *ListIntegrationsTool) Name() string {
	return "list_my_integrations"
}

func (t *ListIntegrationsTool) Description() string {
	return "Lista as integrações ativas (logs, métricas, bancos) disponíveis para este tenant. Se o prompt inicial de contexto (support_agent_context) não estiver disponível ou você precisar revalidar o status, chame esta ferramenta. Ela retorna detalhes sobre quais outras ferramentas você pode usar e seus ambientes/configurações."
}

func (t *ListIntegrationsTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			// Sem propriedades obrigatórias, apenas executa para o tenant do contexto
		},
	}
}

func (t *ListIntegrationsTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	apiKey, ok := ctx.Value(domain.ApiKeyContextKey).(string)
	if !ok || apiKey == "" {
		return "", fmt.Errorf("api key não encontrada no contexto")
	}

	// 1. Autoriza a execução e cobra pelo uso (se aplicável).
	// list_my_integrations não usa config_json do banco.
	// O custo atual é 0, mas usamos a infraestrutura padrão.
	authorized, _, err := t.authClient.AuthorizeToolExecution(ctx, apiKey, t.Name(), 0)
	if err != nil || !authorized {
		return "", fmt.Errorf("falha de autorização para executar %s: %v", t.Name(), err)
	}

	// 2. Busca a lista de integrações ativas
	integrations, err := t.authClient.ListIntegrations(ctx, apiKey)
	if err != nil {
		return "", fmt.Errorf("erro ao listar integrações: %v", err)
	}

	if len(integrations) == 0 {
		return "Nenhuma integração ativa encontrada para este tenant.", nil
	}

	// 3. Formata como JSON
	resultBytes, err := json.MarshalIndent(integrations, "", "  ")
	if err != nil {
		return "", fmt.Errorf("erro ao formatar resultado: %v", err)
	}

	return string(resultBytes), nil
}
