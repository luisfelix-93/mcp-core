package domain

import (
	"context"
	"time"
)

// Session representa uma sessão ativa do protocolo MCP Streamable HTTP
type Session struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	ApiKey    string    `json:"api_key"`
	CreatedAt time.Time `json:"created_at"`
	LastSeen  time.Time `json:"last_seen"`
}

// SessionStore define o contrato para armazenamento de sessões (em memória ou distribuído via Redis)
type SessionStore interface {
	CreateSession(ctx context.Context, session *Session, ttl time.Duration) error
	GetSession(ctx context.Context, sessionID string) (*Session, error)
	TouchSession(ctx context.Context, sessionID string, ttl time.Duration) error
	DeleteSession(ctx context.Context, sessionID string) error
}
