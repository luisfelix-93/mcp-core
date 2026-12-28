package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/masker"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// StreamableHTTPHandler implements the MCP Streamable HTTP transport (2025-03-26 spec).
// Single endpoint handles both POST (messages) and GET (SSE notifications stream).
type StreamableHTTPHandler struct {
	engine        domain.Engine
	authenticator domain.Authenticator
	auditLogger   domain.AuditLogger
	sessionStore  domain.SessionStore
}

func NewStreamableHTTPHandler(engine domain.Engine, auth domain.Authenticator, auditLogger domain.AuditLogger, sessionStore domain.SessionStore) *StreamableHTTPHandler {
	return &StreamableHTTPHandler{
		engine:        engine,
		authenticator: auth,
		auditLogger:   auditLogger,
		sessionStore:  sessionStore,
	}
}

// HandleMCP is the single endpoint for the Streamable HTTP transport.
// It routes based on HTTP method: POST for messages, GET for SSE stream, DELETE for session termination.
func (h *StreamableHTTPHandler) HandleMCP(w http.ResponseWriter, r *http.Request) {
	// CORS headers for all responses
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Accept, Mcp-Session-Id")
	w.Header().Set("Access-Control-Expose-Headers", "Mcp-Session-Id")

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}

	switch r.Method {
	case http.MethodPost:
		h.handlePost(w, r)
	case http.MethodGet:
		h.handleGet(w, r)
	case http.MethodDelete:
		h.handleDelete(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// handlePost processes incoming JSON-RPC messages via POST.
// Per spec: responds with SSE stream (text/event-stream) or JSON (application/json).
func (h *StreamableHTTPHandler) handlePost(w http.ResponseWriter, r *http.Request) {
	// Authenticate
	token := r.URL.Query().Get("api_key")
	if token == "" {
		token = r.Header.Get("Authorization")
		token = strings.TrimPrefix(token, "Bearer ")
	}

	if token == "" {
		slog.WarnContext(r.Context(), "⚠️ [MCP] POST recebido sem token de autenticação")
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	tokenPrefix := token
	if len(tokenPrefix) > 10 {
		tokenPrefix = tokenPrefix[:10]
	}

	valid, tenantId, err := h.authenticator.Validate(r.Context(), token)
	if err != nil {
		slog.ErrorContext(r.Context(), "❌ [MCP] Erro na validação gRPC", slog.String("key_prefix", tokenPrefix), slog.Any("error", err))
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if !valid {
		slog.WarnContext(r.Context(), "⚠️ [MCP] Token inválido ou saldo insuficiente", slog.String("key_prefix", tokenPrefix))
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	sessionID := r.Header.Get("Mcp-Session-Id")
	if sessionID != "" && h.sessionStore != nil {
		_ = h.sessionStore.TouchSession(r.Context(), sessionID, 30*time.Minute)
	}

	slog.InfoContext(r.Context(), "🔑 [MCP] Requisição autenticada", slog.String("tenant_id", tenantId), slog.String("session_id", sessionID))

	// Read body
	body, err := io.ReadAll(r.Body)
	defer r.Body.Close()
	if err != nil {
		http.Error(w, "Failed to read body", http.StatusBadRequest)
		return
	}

	// Parse JSON-RPC request
	var req JSONRPCRequest
	if err := json.Unmarshal(body, &req); err != nil {
		slog.WarnContext(r.Context(), "⚠️ [MCP] Payload JSON inválido", slog.String("tenant_id", tenantId), slog.Any("error", err))
		http.Error(w, "Invalid JSON-RPC", http.StatusBadRequest)
		return
	}

	slog.DebugContext(r.Context(), "⚡ [MCP] Processando comando", slog.String("method", req.Method), slog.Any("id", req.ID), slog.String("tenant_id", tenantId))

	// OpenTelemetry Root Span for MCP Request
	tracer := otel.Tracer("mcp-core/streamable")
	ctx, span := tracer.Start(r.Context(), "mcp.request",
		trace.WithAttributes(
			attribute.String("mcp.session_id", sessionID),
			attribute.String("mcp.method", req.Method),
			attribute.String("mcp.tenant_id", tenantId),
		),
	)
	defer span.End()

	// Process the request
	ctx = context.WithValue(ctx, domain.TenantIDKey, tenantId)
	ctx = context.WithValue(ctx, domain.ApiKeyContextKey, token)

	var result any
	var procErr error

	switch req.Method {
	case "initialize":
		// Create a new session
		newSessionID := fmt.Sprintf("sess_%d", time.Now().UnixNano())
		if h.sessionStore != nil {
			sess := &domain.Session{
				ID:        newSessionID,
				TenantID:  tenantId,
				ApiKey:    token,
				CreatedAt: time.Now(),
				LastSeen:  time.Now(),
			}
			_ = h.sessionStore.CreateSession(ctx, sess, 30*time.Minute)
		}

		result = map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]any{
				"tools":     map[string]any{},
				"resources": map[string]any{},
				"prompts":   map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "support-mcp-server",
				"version": "1.0.0",
			},
		}

		// Send response with Mcp-Session-Id header
		resp := JSONRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
		respBytes, _ := json.Marshal(resp)

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("Mcp-Session-Id", newSessionID)
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(respBytes))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		slog.InfoContext(ctx, "✅ [MCP] Sessão criada (initialize)", slog.String("session_id", newSessionID), slog.String("tenant_id", tenantId))
		return

	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
		slog.DebugContext(ctx, "🔔 [MCP] notifications/initialized recebido (202 Accepted)")
		return

	case "tools/list":
		tools := h.engine.ListTools()
		var resp []map[string]any
		for _, t := range tools {
			resp = append(resp, map[string]any{
				"name":        t.Name(),
				"description": t.Description(),
				"inputSchema": t.GetInputSchema(),
			})
		}
		result = map[string]any{"tools": resp}

	case "resources/list":
		result = map[string]any{"resources": []any{}}

	case "prompts/list":
		result = map[string]any{
			"prompts": []map[string]any{
				{
					"name":        "support_agent_context",
					"description": "Retorna o contexto atual de integrações ativas do usuário. Use no início do fluxo para evitar 'cegueira' de integrações.",
				},
			},
		}

	case "prompts/get":
		var p struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			procErr = fmt.Errorf("parâmetros inválidos para prompts/get")
			break
		}

		if p.Name == "support_agent_context" {
			integrations, err := h.authenticator.ListIntegrations(ctx, token)
			if err != nil {
				procErr = fmt.Errorf("falha ao obter integrações para o prompt: %v", err)
			} else {
				var sb strings.Builder
				sb.WriteString("Contexto Inicial do Usuário (Tenant ID: ")
				sb.WriteString(tenantId)
				sb.WriteString("):\n\nIntegrações Configuradas:\n")
				if len(integrations) == 0 {
					sb.WriteString("- Nenhuma integração ativa.\n")
				} else {
					for _, intg := range integrations {
						status := "Inativo"
						if intg.IsActive {
							status = "Ativo"
						}
						sb.WriteString(fmt.Sprintf("- [%s] %s: %s\n", status, intg.ToolName, intg.Description))
					}
				}
				sb.WriteString("\nNota de Sistema: Sempre considere que este é o estado atual das integrações. Você pode usar a ferramenta `list_my_integrations` a qualquer momento para obter esse JSON bruto ou revalidar o estado.")

				result = map[string]any{
					"description": "Contexto de integrações e ambiente do usuário",
					"messages": []map[string]any{
						{
							"role": "user",
							"content": map[string]any{
								"type": "text",
								"text": sb.String(),
							},
						},
					},
				}
			}
		} else {
			procErr = fmt.Errorf("prompt não encontrado: %s", p.Name)
		}

	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		json.Unmarshal(req.Params, &p)

		span.SetAttributes(attribute.String("mcp.tool_name", p.Name))

		callStart := time.Now()
		content, execErr := h.engine.CallTool(ctx, p.Name, p.Arguments)
		callDuration := time.Since(callStart)

		procErr = execErr
		if procErr == nil {
			result = map[string]any{
				"content": []map[string]any{{"type": "text", "text": content}},
			}
		}

		// Audit log assíncrono (fire-and-forget)
		if h.auditLogger != nil {
			status := "success"
			errMsg := ""
			if procErr != nil {
				status = "error"
				errMsg = procErr.Error()
			}

			h.auditLogger.LogAsync(domain.AuditLogEntry{
				TenantID:        tenantId,
				ApiKeyPrefix:    tokenPrefix,
				SessionID:       sessionID,
				Method:          req.Method,
				ToolName:        p.Name,
				Status:          status,
				ErrorMessage:    errMsg,
				DurationMs:      int32(callDuration.Milliseconds()),
				InputArguments:  masker.MaskArguments(p.Arguments),
				ResponseContent: masker.TruncateContent(content),
			})
		}

		slog.InfoContext(ctx, "🛠️ [MCP Tool Executed]",
			slog.String("tool", p.Name),
			slog.String("tenant_id", tenantId),
			slog.Int64("duration_ms", callDuration.Milliseconds()),
			slog.Bool("success", procErr == nil),
		)

	default:
		slog.WarnContext(ctx, "⚠️ [MCP] Método não suportado", slog.String("method", req.Method), slog.String("tenant_id", tenantId))
		procErr = fmt.Errorf("method not found: %s", req.Method)
	}

	// Record error in OpenTelemetry span if any error occurred
	if procErr != nil {
		span.RecordError(procErr)
		span.SetStatus(codes.Error, procErr.Error())
	}

	// Build JSON-RPC response
	resp := JSONRPCResponse{JSONRPC: "2.0", ID: req.ID}
	if procErr != nil {
		resp.Error = map[string]any{
			"code":    -32601,
			"message": procErr.Error(),
		}
	} else {
		resp.Result = result
	}

	respBytes, _ := json.Marshal(resp)

	// Check if client accepts SSE
	accept := r.Header.Get("Accept")
	if strings.Contains(accept, "text/event-stream") {
		// Respond as SSE stream
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		if sessionID != "" {
			w.Header().Set("Mcp-Session-Id", sessionID)
		}

		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(respBytes))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	} else {
		// Respond as plain JSON
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write(respBytes)
	}
}

// handleGet opens an SSE stream for server-initiated messages (optional per spec).
func (h *StreamableHTTPHandler) handleGet(w http.ResponseWriter, r *http.Request) {
	accept := r.Header.Get("Accept")
	if !strings.Contains(accept, "text/event-stream") {
		http.Error(w, "Must accept text/event-stream", http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	slog.InfoContext(r.Context(), "📡 [MCP] GET SSE stream aberto")

	// Keep the stream alive with heartbeats
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			slog.InfoContext(r.Context(), "🔌 [MCP] GET SSE stream encerrado pelo cliente")
			return
		case <-heartbeat.C:
			fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

// handleDelete terminates a session.
func (h *StreamableHTTPHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	sessionID := r.Header.Get("Mcp-Session-Id")
	if sessionID == "" {
		http.Error(w, "Missing Mcp-Session-Id", http.StatusBadRequest)
		return
	}

	if h.sessionStore != nil {
		_ = h.sessionStore.DeleteSession(r.Context(), sessionID)
	}

	slog.InfoContext(r.Context(), "🗑️ [MCP] Sessão terminada via DELETE", slog.String("session_id", sessionID))
	w.WriteHeader(http.StatusOK)
}
