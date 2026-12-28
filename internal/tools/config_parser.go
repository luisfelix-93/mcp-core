package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"mcp-core/internal/domain"
)

// AuthorizeAndParseConfig centraliza a lógica de "Toolbelt".
// 1. Recebe o contexto (que contém a API Key do Tenant).
// 2. Aciona o `AuthorizeToolExecution` via gRPC (que verifica saldo e busca a config).
// 3. Desserializa o JSON de configuração na struct fornecida (`configTarget`).
// Isso garante que a ferramenta atual (ex: Loki, Datadog) obtenha as senhas/URLs
// em background, sem jamais expor esses dados para a LLM.
func AuthorizeAndParseConfig(ctx context.Context, authClient domain.Authenticator, toolName string, cost float64, configTarget any) error {
	apiKey, ok := ctx.Value(domain.ApiKeyContextKey).(string)
	if !ok || apiKey == "" {
		return fmt.Errorf("api key não encontrada no contexto")
	}

	// Faz a cobrança de créditos (cost) e busca as chaves descriptografadas
	authorized, configJSON, err := authClient.AuthorizeToolExecution(ctx, apiKey, toolName, cost)
	if err != nil || !authorized {
		return fmt.Errorf("falha de autorização para executar a ferramenta '%s': %v", toolName, err)
	}

	if configJSON == "" {
		return fmt.Errorf("integração '%s' requer configuração, mas nenhuma foi encontrada para este tenant", toolName)
	}

	// Faz o parse do JSON devolvido pelo auth-api para a struct do client
	if err := json.Unmarshal([]byte(configJSON), configTarget); err != nil {
		return fmt.Errorf("falha ao parsear configuração secreta da integração '%s': %v", toolName, err)
	}

	return nil
}
