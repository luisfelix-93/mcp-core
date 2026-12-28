package domain

import "context"

type ContextKey string

const TenantIDKey ContextKey = "tenant_id"
const ApiKeyContextKey ContextKey = "api_key"

type Tool interface {
	Name() string
	Description() string
	GetInputSchema() map[string]any
	Execute(ctx context.Context, args map[string]any) (string, error)
}

type Engine interface {
	RegisterTool (tool Tool)
	ListTools() []Tool
	CallTool(ctx context.Context, name string, args map[string]any) (string, error)
}
