package handler

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mcp-core/internal/domain"
	"os"
)

type JSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type JSONRPCResponse struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id"`
	Result  any    `json:"result,omitempty"`
	Error   any    `json:"error,omitempty"`
}

type StdioHandler struct {
	engine domain.Engine
}

func NewStdioHandler(engine domain.Engine) *StdioHandler {
	return &StdioHandler{engine: engine}
}

func (h *StdioHandler) Start() {
	reader := bufio.NewReader(os.Stdin)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			if err != io.EOF {
				fmt.Fprintln(os.Stderr, "erro ao ler stdin:", err)
			}
			break
		}

		var req JSONRPCRequest
		if err := json.Unmarshal(line, &req); err != nil {
			continue
		}

		go h.handleRequest(req)
	}
}

func (h *StdioHandler) handleRequest(req JSONRPCRequest) {
	ctx := context.Background()
	var result any
	var err error

	switch req.Method {
	case "initialize":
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
		return
	case "tools/list":
		result = h.handleListTools()
	case "resources/list":
		result = map[string]any{"resources": []any{}}
	case "prompts/list":
		result = map[string]any{"prompts": []any{}}
	case "tools/call":
		result, err = h.handleCallTool(ctx, req.Params)
	default:
		err = fmt.Errorf("método desconhecido: %s", req.Method)
	}

	h.sendResponse(req.ID, result, err)
}

func (h *StdioHandler) handleListTools() any {
	tools := h.engine.ListTools()
	type toolResponse struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		InputSchema map[string]any `json:"inputSchema"`
	}

	var resp []toolResponse
	for _, t := range tools {
		resp = append(resp, toolResponse{
			Name:        t.Name(),
			Description: t.Description(),
			InputSchema: t.GetInputSchema(),
		})
	}
	return map[string]any{"tools": resp}
}

func (h *StdioHandler) handleCallTool(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}

	content, err := h.engine.CallTool(ctx, p.Name, p.Arguments)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": content},
		},
	}, nil
}

func (h *StdioHandler) sendResponse(id any, result any, err error) {
	resp := JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
	}

	if err != nil {
	resp.Error = map[string]string{"message": err.Error()}
	} else {
		resp.Result = result
	}
	
	out, _ := json.Marshal(resp)
	fmt.Println(string(out))
}
