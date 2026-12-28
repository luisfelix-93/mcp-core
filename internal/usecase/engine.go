package usecase

import (
	"context"
	"fmt"
	"mcp-core/internal/domain"
	"sync"
)

type mcpEngine struct {
	tools map[string]domain.Tool
	mu    sync.Mutex
}

func NewMCPEngine() domain.Engine {
	return &mcpEngine{
		tools: make(map[string]domain.Tool),
	}
}

func (e * mcpEngine) RegisterTool(tool domain.Tool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.tools[tool.Name()] = tool
}

func (e *mcpEngine) ListTools() []domain.Tool {
	e.mu.Lock()
	defer e.mu.Unlock()

	var list []domain.Tool
	for _, t := range e.tools {
		list = append(list, t)
	}
	return list
}

func (e *mcpEngine) CallTool(ctx context.Context, name string, args map[string]any) (string, error) {
	e.mu.Lock()
	tool, exists := e.tools[name]
	e.mu.Unlock()
	
	if !exists {
		return "", fmt.Errorf("ferramenta '%s' não encontrada", name)
	}

	return tool.Execute(ctx, args)
}