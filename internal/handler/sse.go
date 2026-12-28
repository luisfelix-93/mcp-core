package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mcp-core/internal/domain"
	"net/http"
	"sync"
	"time"
)

type Session struct {
	ID       string
	TenantId string
	ApiKey   string
	Send     chan []byte // Canal onde colocaremos as respostas para enviar ao cliente
}

type SSEHandler struct {
	engine        domain.Engine
	authenticator domain.Authenticator
	sessions      map[string]*Session
	mu            sync.RWMutex
}

func NewSSEHandler(engine domain.Engine, auth domain.Authenticator) *SSEHandler {
	return &SSEHandler{
		engine:        engine,
		authenticator: auth,
		sessions:      make(map[string]*Session),
	}
}

// HandleSSE é o endpoint GET /sse que mantém a conexão aberta
func (h *SSEHandler) HandleSSE(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
	
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}

	token := r.URL.Query().Get("api_key")
	if token == "" {
		token = r.Header.Get("Authorization")
	}

	fmt.Printf("[SSE] Nova tentativa de conexão. Token recebido: %s...\n", token[:min(len(token), 10)])

	valid, tenentId, err := h.authenticator.Validate(r.Context(), token)
	if err != nil {
		fmt.Printf("[SSE] Erro na validação gRPC: %v\n", err)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	if !valid {
		fmt.Printf("[SSE] Token inválido ou sem saldo para o token: %s...\n", token[:min(len(token), 10)])
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	fmt.Printf("[SSE] Conexão autorizada para o Tenant: %s\n", tenentId)
	// Configurações obrigatórias para o SSE funcionar
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	// Impede buffering por proxies reversos (Nginx, Envoy, etc.)
	w.Header().Set("X-Accel-Buffering", "no")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	sessionID := fmt.Sprintf("sess_%d", time.Now().UnixNano())

	session := &Session{
		ID:       sessionID,
		TenantId: tenentId,
		ApiKey:   token,
		Send:     make(chan []byte, 10),
	}

	h.mu.Lock()
	h.sessions[sessionID] = session
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.sessions, sessionID)
		h.mu.Unlock()
		close(session.Send)
	}()

	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	endpointURI := fmt.Sprintf("%s://%s/message?session_id=%s", scheme, r.Host, sessionID)
	fmt.Fprintf(w, "event: endpoint\ndata: %s\n\n", endpointURI)
	flusher.Flush() // CRÍTICO: envia o evento inicial imediatamente ao cliente
	fmt.Printf("[SSE] Sessão %s criada. Endpoint enviado ao cliente.\n", sessionID)

	// Heartbeat a cada 15s para manter a conexão viva através de proxies
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			fmt.Printf("[SSE] Sessão %s encerrada pelo cliente.\n", sessionID)
			return
		case msg := <-session.Send:
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(msg))
			flusher.Flush()
		case <-heartbeat.C:
			// Comentário SSE (não gera evento no cliente, apenas mantém a conexão viva)
			fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

// HandleMessage é o endpoint POST /message que recebe os comandos da IA
func (h *SSEHandler) HandleMessage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
	
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sessionID := r.URL.Query().Get("session_id")
	h.mu.RLock()
	session, exists := h.sessions[sessionID]
	h.mu.RUnlock()
	if !exists {
		http.Error(w, "Session not found", http.StatusNotFound)
		return
	}

	body, _ := io.ReadAll(r.Body)
	defer r.Body.Close()

	var req JSONRPCRequest
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "Invalid JSON-RPC", http.StatusBadRequest)
		return
	}
	// Como estamos num endpoint HTTP, respondemos com 202 Accepted.
	// O processamento real vai acontecer em background (goroutine)
	w.WriteHeader(http.StatusAccepted)

	go h.processRequest(session, req)
}
// safeSend envia dados para o canal da sessão sem causar panic se o canal estiver fechado.
func (h *SSEHandler) safeSend(session *Session, data []byte) bool {
	h.mu.RLock()
	_, active := h.sessions[session.ID]
	h.mu.RUnlock()

	if !active {
		fmt.Printf("[SSE] Sessão %s já foi encerrada, descartando resposta.\n", session.ID)
		return false
	}

	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("[SSE] Recover: tentativa de envio em canal fechado para sessão %s: %v\n", session.ID, r)
		}
	}()

	session.Send <- data
	return true
}

// A lógica de roteamento interna
func (h *SSEHandler) processRequest(session *Session, req JSONRPCRequest) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("[SSE] RECOVER em processRequest (sessão %s, método %s): %v\n", session.ID, req.Method, r)
		}
	}()

	ctx := context.WithValue(context.Background(), domain.TenantIDKey, session.TenantId)
	ctx = context.WithValue(ctx, domain.ApiKeyContextKey, session.ApiKey)
	var result any
	var err error

	fmt.Printf("[SSE] Processando método '%s' para sessão %s\n", req.Method, session.ID)

	switch req.Method {
	case "initialize":
		// O cliente MCP exige uma resposta de inicialização com capacidades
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
	case "notifications/initialized":
		// Notificações não exigem resposta no JSON-RPC
		return

	case "tools/list":
		/*
		* Reaproveitamos a lógica interna que fizemos no stdio.go
		*/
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
		result = map[string]any{"prompts": []any{}}

	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		json.Unmarshal(req.Params, &p)

		fmt.Printf("[SSE] Executando ferramenta '%s' para sessão %s...\n", p.Name, session.ID)
		content, execErr := h.engine.CallTool(ctx, p.Name, p.Arguments)
		err = execErr
		if err != nil {
			fmt.Printf("[SSE] Ferramenta '%s' falhou para sessão %s: %v\n", p.Name, session.ID, err)
		} else {
			fmt.Printf("[SSE] Ferramenta '%s' concluída com sucesso para sessão %s (%d bytes)\n", p.Name, session.ID, len(content))
			result = map[string]any{
				"content": []map[string]any{{"type": "text", "text": content}},
			}
		}
	}

	resp := JSONRPCResponse{ JSONRPC: "2.0",ID: req.ID }
	if err != nil {
		resp.Error = map[string]string{"message": err.Error()}
	} else {
		resp.Result = result
	}

	respBytes, _ := json.Marshal(resp)
	h.safeSend(session, respBytes)
}