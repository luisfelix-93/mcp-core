package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/vectorstore"

	"github.com/redis/go-redis/v9"
)

type ComponentStatus struct {
	Status  string `json:"status"`
	Details string `json:"details,omitempty"`
}

type HealthResponse struct {
	Status     string                     `json:"status"`
	Timestamp  string                     `json:"timestamp"`
	Components map[string]ComponentStatus `json:"components,omitempty"`
}

type HealthHandler struct {
	auth        domain.Authenticator
	vectorStore vectorstore.VectorStore
	redisClient *redis.Client
}

func NewHealthHandler(auth domain.Authenticator, vs vectorstore.VectorStore, redisClient *redis.Client) *HealthHandler {
	return &HealthHandler{
		auth:        auth,
		vectorStore: vs,
		redisClient: redisClient,
	}
}

// Liveness retorna 200 OK para o Kubernetes liveness probe
func (h *HealthHandler) Liveness(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(HealthResponse{
		Status:    "UP",
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
}

// Readiness valida canais gRPC, Postgres pgvector e Redis
func (h *HealthHandler) Readiness(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	components := make(map[string]ComponentStatus)
	isHealthy := true

	// 1. Validar gRPC Auth Client
	if h.auth != nil {
		if err := h.auth.CheckHealth(ctx); err != nil {
			isHealthy = false
			components["auth_grpc"] = ComponentStatus{
				Status:  "DOWN",
				Details: err.Error(),
			}
		} else {
			components["auth_grpc"] = ComponentStatus{Status: "UP"}
		}
	} else {
		isHealthy = false
		components["auth_grpc"] = ComponentStatus{Status: "DOWN", Details: "auth client not configured"}
	}

	// 2. Validar Postgres / VectorStore (se configurado)
	if h.vectorStore != nil {
		if err := h.vectorStore.Ping(ctx); err != nil {
			isHealthy = false
			components["pgvector"] = ComponentStatus{
				Status:  "DOWN",
				Details: err.Error(),
			}
		} else {
			components["pgvector"] = ComponentStatus{Status: "UP"}
		}
	}

	// 3. Validar Redis (se configurado)
	if h.redisClient != nil {
		if err := h.redisClient.Ping(ctx).Err(); err != nil {
			components["redis"] = ComponentStatus{
				Status:  "DEGRADED",
				Details: err.Error(),
			}
		} else {
			components["redis"] = ComponentStatus{Status: "UP"}
		}
	}

	w.Header().Set("Content-Type", "application/json")

	resp := HealthResponse{
		Timestamp:  time.Now().UTC().Format(time.RFC3339),
		Components: components,
	}

	if isHealthy {
		resp.Status = "UP"
		w.WriteHeader(http.StatusOK)
	} else {
		resp.Status = "DOWN"
		w.WriteHeader(http.StatusServiceUnavailable)
	}

	_ = json.NewEncoder(w).Encode(resp)
}
