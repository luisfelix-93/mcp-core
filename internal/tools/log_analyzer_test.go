package tools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/logreader"
	"mcp-core/internal/tools"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// MockAuth simulates the auth response with dynamic config injection
type MockAuth struct {
	configJSON string
}

func (m *MockAuth) Validate(ctx context.Context, token string) (bool, string, error) {
	return true, "tenant_1", nil
}

func (m *MockAuth) AuthorizeToolExecution(ctx context.Context, token string, toolName string, cost float64) (bool, string, error) {
	return true, m.configJSON, nil
}

func (m *MockAuth) ListIntegrations(ctx context.Context, token string) ([]domain.IntegrationInfo, error) {
	return []domain.IntegrationInfo{}, nil
}

func (m *MockAuth) CheckHealth(ctx context.Context) error {
	return nil
}

// TestLogAnalyzerTool_Local testa a leitura local com wildcard e extração de stacktrace
func TestLogAnalyzerTool_Local(t *testing.T) {
	tmpDir := t.TempDir()
	logPattern := filepath.Join(tmpDir, "app_test_*.txt")

	f1 := filepath.Join(tmpDir, "app_test_1.txt")
	f2 := filepath.Join(tmpDir, "app_test_2.txt")

	os.WriteFile(f1, []byte("INFO: starting up\n"), 0644)
	time.Sleep(20 * time.Millisecond)

	logData := `[2026-04-20 10:00:00] INFO - System booted
[2026-04-20 10:01:00] WARN - Slow database query
[2026-04-20 10:02:00] ERROR - Failed to fetch user profile
	at com.system.fetchUser(System.java:15)
	at com.system.main(System.java:5)
[2026-04-20 10:03:00] INFO - Shutting down`

	if err := os.WriteFile(f2, []byte(logData), 0644); err != nil {
		t.Fatalf("Failed to write mock log: %v", err)
	}

	// Auth mock retorna config local com log_path explícito
	configJSON, _ := json.Marshal(map[string]any{
		"kind":     "local",
		"log_path": logPattern,
	})

	parser := logreader.NewLogParser()
	auth := &MockAuth{configJSON: string(configJSON)}
	tool := tools.NewLogAnalyzerTool(parser, auth)

	ctx := context.WithValue(context.Background(), domain.ApiKeyContextKey, "fake-key")

	output, err := tool.Execute(ctx, map[string]any{
		"max_lines": 100.0,
		"tail_mode": true,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if !strings.Contains(output, "Erros: 1") {
		t.Errorf("Expected 1 error count, got:\n%s", output)
	}
	if !strings.Contains(output, "Warnings: 1") {
		t.Errorf("Expected 1 warning count, got:\n%s", output)
	}
	if !strings.Contains(output, "STACKTRACES DETECTADOS (1)") {
		t.Errorf("Expected 1 stacktrace, got:\n%s", output)
	}
	if !strings.Contains(output, "com.system.main") {
		t.Errorf("Expected stacktrace content, got:\n%s", output)
	}

	fmt.Println("[Local Test] Output:")
	fmt.Println(output)
}

// TestLogAnalyzerTool_SecurityValidation testa que paths perigosos são bloqueados
func TestLogAnalyzerTool_SecurityValidation(t *testing.T) {
	parser := logreader.NewLogParser()
	auth := &MockAuth{configJSON: ""}
	tool := tools.NewLogAnalyzerTool(parser, auth)

	ctx := context.Background()

	dangerousCases := []struct {
		name    string
		path    string
		filter  string
	}{
		{"path traversal", "/var/log/../../../etc/passwd", ""},
		{"shell injection via path", "/var/log/app.txt; rm -rf /", ""},
		{"injection via ampersand", "/var/log/app.txt && cat /etc/shadow", ""},
		{"injection in filter", "/var/log/app.txt", "ERROR; rm -rf /"},
		{"filter with spaces", "/var/log/app.txt", "WARN INFO"},
	}

	for _, tc := range dangerousCases {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{
				"log_path": tc.path,
			}
			if tc.filter != "" {
				args["filter_level"] = tc.filter
			}

			_, err := tool.Execute(ctx, args)
			if err == nil {
				t.Errorf("Expected security error for case %q, but got nil", tc.name)
			}
		})
	}

	fmt.Println("[Security Test] Todos os casos de injeção foram bloqueados com sucesso.")
}
