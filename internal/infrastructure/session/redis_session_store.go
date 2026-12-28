package session

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"mcp-core/internal/domain"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisSessionStore implements domain.SessionStore using Redis with fallback to in-memory store
type RedisSessionStore struct {
	client      *redis.Client
	fallbackMem *MemorySessionStore
}

// NewRedisSessionStore creates a new RedisSessionStore. If client is nil or fails, fallback is used seamlessly.
func NewRedisSessionStore(client *redis.Client) domain.SessionStore {
	return &RedisSessionStore{
		client:      client,
		fallbackMem: NewMemorySessionStore().(*MemorySessionStore),
	}
}

// NewRedisClient creates and tests a connection to Redis. Returns nil if unreachable.
func NewRedisClient(addr, password string, db int) *redis.Client {
	if addr == "" {
		return nil
	}

	rdb := redis.NewClient(&redis.Options{
		Addr:         addr,
		Password:     password,
		DB:           db,
		DialTimeout:  3 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
		PoolSize:     20,
		MinIdleConns: 5,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := rdb.Ping(ctx).Err(); err != nil {
		slog.Warn("⚠️ [Redis Session] Falha ao conectar ao Redis", slog.String("addr", addr), slog.Any("error", err))
		return nil
	}

	slog.Info("⚡ [Redis Session] Conexão com Redis estabelecida com sucesso", slog.String("addr", addr))
	return rdb
}

func (s *RedisSessionStore) sessionKey(id string) string {
	return fmt.Sprintf("mcp:session:%s", id)
}

func (s *RedisSessionStore) CreateSession(ctx context.Context, session *domain.Session, ttl time.Duration) error {
	if s.client == nil {
		return s.fallbackMem.CreateSession(ctx, session, ttl)
	}

	session.LastSeen = time.Now()
	data, err := json.Marshal(session)
	if err != nil {
		return err
	}

	key := s.sessionKey(session.ID)
	if err := s.client.Set(ctx, key, data, ttl).Err(); err != nil {
		slog.Warn("⚠️ [Redis Session Error] Falha ao criar sessão no Redis, gravando no fallback em memória", slog.Any("error", err))
		return s.fallbackMem.CreateSession(ctx, session, ttl)
	}

	return nil
}

func (s *RedisSessionStore) GetSession(ctx context.Context, sessionID string) (*domain.Session, error) {
	if s.client == nil {
		return s.fallbackMem.GetSession(ctx, sessionID)
	}

	key := s.sessionKey(sessionID)
	val, err := s.client.Get(ctx, key).Result()
	if err == redis.Nil {
		// Check fallback memory in case of transition
		return s.fallbackMem.GetSession(ctx, sessionID)
	}
	if err != nil {
		slog.Warn("⚠️ [Redis Session Error] Falha ao buscar sessão no Redis", slog.Any("error", err))
		return s.fallbackMem.GetSession(ctx, sessionID)
	}

	var session domain.Session
	if err := json.Unmarshal([]byte(val), &session); err != nil {
		return nil, err
	}

	return &session, nil
}

func (s *RedisSessionStore) TouchSession(ctx context.Context, sessionID string, ttl time.Duration) error {
	if s.client == nil {
		return s.fallbackMem.TouchSession(ctx, sessionID, ttl)
	}

	key := s.sessionKey(sessionID)
	if err := s.client.Expire(ctx, key, ttl).Err(); err != nil {
		slog.Warn("⚠️ [Redis Session Error] Falha ao renovar TTL de sessão no Redis", slog.Any("error", err))
		return s.fallbackMem.TouchSession(ctx, sessionID, ttl)
	}

	return nil
}

func (s *RedisSessionStore) DeleteSession(ctx context.Context, sessionID string) error {
	_ = s.fallbackMem.DeleteSession(ctx, sessionID)
	if s.client == nil {
		return nil
	}

	key := s.sessionKey(sessionID)
	return s.client.Del(ctx, key).Err()
}

// MemorySessionStore provides a local, in-memory implementation of domain.SessionStore
type MemorySessionStore struct {
	sessions map[string]*domain.Session
	mu       sync.RWMutex
}

func NewMemorySessionStore() domain.SessionStore {
	return &MemorySessionStore{
		sessions: make(map[string]*domain.Session),
	}
}

func (m *MemorySessionStore) CreateSession(ctx context.Context, session *domain.Session, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	session.LastSeen = time.Now()
	m.sessions[session.ID] = session
	return nil
}

func (m *MemorySessionStore) GetSession(ctx context.Context, sessionID string) (*domain.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	sess, exists := m.sessions[sessionID]
	if !exists {
		return nil, nil
	}
	return sess, nil
}

func (m *MemorySessionStore) TouchSession(ctx context.Context, sessionID string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess, exists := m.sessions[sessionID]; exists {
		sess.LastSeen = time.Now()
	}
	return nil
}

func (m *MemorySessionStore) DeleteSession(ctx context.Context, sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, sessionID)
	return nil
}
