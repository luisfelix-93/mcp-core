package grpcclient

import (
	"fmt"
	"mcp-core/internal/domain"
)

// MCPAuditLogger implementa domain.AuditLogger enviando logs via gRPC para o auth-api
// de forma totalmente assíncrona (fire-and-forget via goroutine).
type MCPAuditLogger struct {
	client *AuthGRPCClient
}

func NewMCPAuditLogger(client *AuthGRPCClient) domain.AuditLogger {
	return &MCPAuditLogger{client: client}
}

func (l *MCPAuditLogger) LogAsync(entry domain.AuditLogEntry) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Printf("[Audit] Panic recuperado ao enviar log: %v\n", r)
			}
		}()
		l.client.LogMCPRequest(entry)
	}()
}
