package localauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"mcp-core/internal/domain"
)

const (
	testAPIKey   = "super-secret-local-api-key-12345"
	testBadToken = "wrong-token-value-99999"
)

func canceledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "integrations.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write temp config: %v", err)
	}
	return path
}

func TestConstructors(t *testing.T) {
	t.Run("rejects empty and whitespace API keys", func(t *testing.T) {
		cases := []struct {
			name   string
			apiKey string
		}{
			{name: "empty", apiKey: ""},
			{name: "spaces", apiKey: "   "},
			{name: "tabs and newlines", apiKey: "\t\r\n "},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Act
				authFromFile, errFile := NewLocalConfigAuthenticator(tc.apiKey, "")
				authFromBytes, errBytes := NewLocalConfigAuthenticatorFromBytes(tc.apiKey, nil)

				// Assert
				if authFromFile != nil || !errors.Is(errFile, errEmptyAPIKey) {
					t.Fatalf("NewLocalConfigAuthenticator(%q) = (%v, %v), want (nil, %v)", tc.apiKey, authFromFile, errFile, errEmptyAPIKey)
				}
				if authFromBytes != nil || !errors.Is(errBytes, errEmptyAPIKey) {
					t.Fatalf("NewLocalConfigAuthenticatorFromBytes(%q) = (%v, %v), want (nil, %v)", tc.apiKey, authFromBytes, errBytes, errEmptyAPIKey)
				}
			})
		}
	})

	t.Run("empty configPath initializes with zero integrations and DefaultTenantID", func(t *testing.T) {
		// Act
		auth, err := NewLocalConfigAuthenticator(testAPIKey, "")

		// Assert
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		ok, tenantID, err := auth.Validate(context.Background(), testAPIKey)
		if err != nil || !ok || tenantID != DefaultTenantID {
			t.Fatalf("Validate() = (%v, %q, %v), want (true, %q, nil)", ok, tenantID, err, DefaultTenantID)
		}
		integrations, err := auth.ListIntegrations(context.Background(), testAPIKey)
		if err != nil {
			t.Fatalf("ListIntegrations() unexpected error: %v", err)
		}
		if len(integrations) != 0 {
			t.Fatalf("ListIntegrations() len = %d, want 0", len(integrations))
		}
	})

	t.Run("missing configPath fails", func(t *testing.T) {
		// Arrange
		missingPath := filepath.Join(t.TempDir(), "does-not-exist.yaml")

		// Act
		auth, err := NewLocalConfigAuthenticator(testAPIKey, missingPath)

		// Assert
		if auth != nil || err == nil {
			t.Fatalf("expected error for missing configPath, got (%v, %v)", auth, err)
		}
	})

	t.Run("directory passed as configPath fails", func(t *testing.T) {
		// Arrange
		dir := t.TempDir()

		// Act
		auth, err := NewLocalConfigAuthenticator(testAPIKey, dir)

		// Assert
		if auth != nil || err == nil {
			t.Fatalf("expected error for directory configPath, got (%v, %v)", auth, err)
		}
	})

	t.Run("malformed YAML fails", func(t *testing.T) {
		// Arrange
		badYAML := "tenant_id: local\nintegrations:\n  loki: [unterminated\n"
		path := writeTempConfig(t, badYAML)

		// Act
		authFromFile, errFile := NewLocalConfigAuthenticator(testAPIKey, path)
		authFromBytes, errBytes := NewLocalConfigAuthenticatorFromBytes(testAPIKey, []byte(badYAML))

		// Assert
		if authFromFile != nil || errFile == nil {
			t.Fatalf("expected file constructor error for malformed YAML, got (%v, %v)", authFromFile, errFile)
		}
		if authFromBytes != nil || errBytes == nil {
			t.Fatalf("expected bytes constructor error for malformed YAML, got (%v, %v)", authFromBytes, errBytes)
		}
	})

	t.Run("custom tenant_id supports env expansion and whitespace fallback", func(t *testing.T) {
		t.Setenv("TEST_CUSTOM_TENANT", "acme-prod")
		t.Setenv("TEST_BLANK_TENANT", "   \t ")

		cases := []struct {
			name     string
			yamlBody string
			wantID   string
		}{
			{
				name:     "literal tenant_id",
				yamlBody: "tenant_id: dev-team\n",
				wantID:   "dev-team",
			},
			{
				name:     "env-expanded tenant_id",
				yamlBody: "tenant_id: ${TEST_CUSTOM_TENANT}\n",
				wantID:   "acme-prod",
			},
			{
				name:     "whitespace tenant_id falls back to DefaultTenantID",
				yamlBody: "tenant_id: \"   \"\n",
				wantID:   DefaultTenantID,
			},
			{
				name:     "env-expanded whitespace tenant_id falls back to DefaultTenantID",
				yamlBody: "tenant_id: ${TEST_BLANK_TENANT}\n",
				wantID:   DefaultTenantID,
			},
			{
				name:     "omitted tenant_id falls back to DefaultTenantID",
				yamlBody: "integrations: {}\n",
				wantID:   DefaultTenantID,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Arrange
				auth, err := NewLocalConfigAuthenticatorFromBytes(testAPIKey, []byte(tc.yamlBody))
				if err != nil {
					t.Fatalf("unexpected constructor error: %v", err)
				}

				// Act
				ok, gotID, err := auth.Validate(context.Background(), testAPIKey)

				// Assert
				if err != nil || !ok || gotID != tc.wantID {
					t.Fatalf("Validate() = (%v, %q, %v), want (true, %q, nil)", ok, gotID, err, tc.wantID)
				}
			})
		}
	})
}

func TestExpandEnvSafety(t *testing.T) {
	// Arrange
	multilineSSHKey := "-----BEGIN OPENSSH PRIVATE KEY-----\nline1: \"quoted\" # not-a-comment\nline2: 'single'\n-----END OPENSSH PRIVATE KEY-----"
	specialSecret := `p@ss:word # with "double" and 'single' quotes`
	t.Setenv("TEST_TENANT_ID", "tenant-expanded")
	t.Setenv("TEST_DESC_HOST", "grafana.internal:3000")
	t.Setenv("TEST_SECRET_TOKEN", specialSecret)
	t.Setenv("TEST_SSH_KEY", multilineSSHKey)
	t.Setenv("TEST_ENDPOINT_ONE", "https://one.example.com:8443#frag")
	t.Setenv("TEST_ENDPOINT_TWO", "https://two.example.com")

	yamlConfig := `
tenant_id: "${TEST_TENANT_ID}"
integrations:
  analyze_log_file:
    enabled: true
    description: "Logs on ${TEST_DESC_HOST}"
    config:
      token: "${TEST_SECRET_TOKEN}"
      ssh:
        private_key: "${TEST_SSH_KEY}"
      nested:
        endpoints:
          - "${TEST_ENDPOINT_ONE}"
          - url: "${TEST_ENDPOINT_TWO}"
        retries: 3
        tls: true
`

	// Act
	auth, err := NewLocalConfigAuthenticatorFromBytes(testAPIKey, []byte(yamlConfig))

	// Assert
	if err != nil {
		t.Fatalf("expected YAML with special env values to parse cleanly, got error: %v", err)
	}

	ok, tenantID, err := auth.Validate(context.Background(), testAPIKey)
	if err != nil || !ok || tenantID != "tenant-expanded" {
		t.Fatalf("Validate() = (%v, %q, %v), want (true, %q, nil)", ok, tenantID, err, "tenant-expanded")
	}

	list, err := auth.ListIntegrations(context.Background(), testAPIKey)
	if err != nil {
		t.Fatalf("ListIntegrations() unexpected error: %v", err)
	}
	if len(list) != 1 || list[0].Description != "Logs on grafana.internal:3000" {
		t.Fatalf("unexpected description expansion: %+v", list)
	}

	allowed, cfgJSON, err := auth.AuthorizeToolExecution(context.Background(), testAPIKey, "analyze_log_file", 0)
	if err != nil || !allowed {
		t.Fatalf("AuthorizeToolExecution() = (%v, %q, %v), want (true, json, nil)", allowed, cfgJSON, err)
	}

	var decoded map[string]any
	if err := json.Unmarshal([]byte(cfgJSON), &decoded); err != nil {
		t.Fatalf("failed to unmarshal config JSON: %v", err)
	}
	if got := decoded["token"]; got != specialSecret {
		t.Fatalf("token = %q, want %q", got, specialSecret)
	}
	sshMap := decoded["ssh"].(map[string]any)
	if got := sshMap["private_key"]; got != multilineSSHKey {
		t.Fatalf("private_key = %q, want %q", got, multilineSSHKey)
	}
	nested := decoded["nested"].(map[string]any)
	endpoints := nested["endpoints"].([]any)
	if endpoints[0] != "https://one.example.com:8443#frag" {
		t.Fatalf("endpoints[0] = %q, want expanded URL with ':' and '#'", endpoints[0])
	}
	second := endpoints[1].(map[string]any)
	if second["url"] != "https://two.example.com" {
		t.Fatalf("endpoints[1].url = %q, want https://two.example.com", second["url"])
	}
	if nested["retries"] != float64(3) || nested["tls"] != true {
		t.Fatalf("non-string values altered: retries=%v tls=%v", nested["retries"], nested["tls"])
	}
}

func TestExpandValueMapAnyAny(t *testing.T) {
	// Arrange
	t.Setenv("TEST_ANY_VAL", "expanded-any")
	input := map[any]any{
		"key": "${TEST_ANY_VAL}",
		42:    []any{"static", "${TEST_ANY_VAL}"},
	}

	// Act
	got := expandValue(input)

	// Assert
	want := map[string]any{
		"key": "expanded-any",
		"42":  []any{"static", "expanded-any"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expandValue(map[any]any) = %#v, want %#v", got, want)
	}
}

func TestValidate(t *testing.T) {
	// Arrange
	auth, err := NewLocalConfigAuthenticatorFromBytes("  "+testAPIKey+"  ", []byte("tenant_id: team-a\n"))
	if err != nil {
		t.Fatalf("unexpected constructor error: %v", err)
	}

	t.Run("accepts valid raw and Bearer tokens", func(t *testing.T) {
		cases := []struct {
			name  string
			token string
		}{
			{name: "raw token", token: testAPIKey},
			{name: "raw token with whitespace", token: "  \t" + testAPIKey + "\n "},
			{name: "Bearer prefix", token: "Bearer " + testAPIKey},
			{name: "lowercase bearer with extra whitespace", token: "  bearer   " + testAPIKey + "  "},
			{name: "mixed case BeArEr prefix", token: "BeArEr " + testAPIKey},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Act
				ok, tenantID, err := auth.Validate(context.Background(), tc.token)

				// Assert
				if err != nil || !ok || tenantID != "team-a" {
					t.Fatalf("Validate(%q) = (%v, %q, %v), want (true, %q, nil)", tc.token, ok, tenantID, err, "team-a")
				}
			})
		}
	})

	t.Run("rejects invalid, empty, whitespace, and wrong-length tokens", func(t *testing.T) {
		cases := []struct {
			name  string
			token string
		}{
			{name: "invalid same-length token", token: strings.Repeat("x", len(testAPIKey))},
			{name: "invalid wrong-length token", token: testBadToken},
			{name: "empty token", token: ""},
			{name: "whitespace only", token: "   \t  "},
			{name: "Bearer with empty token", token: "Bearer   "},
			{name: "prefix substring", token: testAPIKey[:len(testAPIKey)-1]},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Act
				ok, tenantID, err := auth.Validate(context.Background(), tc.token)

				// Assert
				if err != nil || ok || tenantID != "" {
					t.Fatalf("Validate(%q) = (%v, %q, %v), want (false, \"\", nil)", tc.token, ok, tenantID, err)
				}
			})
		}
	})

	t.Run("canceled context returns error", func(t *testing.T) {
		// Act
		ok, tenantID, err := auth.Validate(canceledContext(), testAPIKey)

		// Assert
		if !errors.Is(err, context.Canceled) || ok || tenantID != "" {
			t.Fatalf("Validate(canceled) = (%v, %q, %v), want (false, \"\", context.Canceled)", ok, tenantID, err)
		}
	})
}

func TestAuthorizeToolExecution(t *testing.T) {
	// Arrange
	baseYAML := `
tenant_id: local
integrations:
  datadog:
    enabled: true
    description: "Datadog monitoring"
    config:
      api_key: "dd-secret-key"
      site: "datadoghq.com"
  prometheus:
    enabled: false
    description: "Disabled Prometheus"
    config:
      url: "http://prom:9090"
`
	auth, err := NewLocalConfigAuthenticatorFromBytes(testAPIKey, []byte(baseYAML))
	if err != nil {
		t.Fatalf("unexpected constructor error: %v", err)
	}

	t.Run("invalid token returns error without leaking keys", func(t *testing.T) {
		// Act
		allowed, cfgJSON, err := auth.AuthorizeToolExecution(context.Background(), testBadToken, "datadog", 1.0)

		// Assert
		if allowed || cfgJSON != "" || err == nil {
			t.Fatalf("expected denial with error, got (%v, %q, %v)", allowed, cfgJSON, err)
		}
		if strings.Contains(err.Error(), testAPIKey) || strings.Contains(err.Error(), testBadToken) {
			t.Fatalf("error message leaked sensitive token/key: %q", err.Error())
		}
	})

	t.Run("enabled integration returns valid JSON config", func(t *testing.T) {
		// Act
		allowed, cfgJSON, err := auth.AuthorizeToolExecution(context.Background(), "Bearer "+testAPIKey, "datadog", 0.5)

		// Assert
		if err != nil || !allowed {
			t.Fatalf("AuthorizeToolExecution(datadog) = (%v, %q, %v), want (true, json, nil)", allowed, cfgJSON, err)
		}
		var cfg map[string]string
		if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil {
			t.Fatalf("failed to unmarshal config JSON: %v", err)
		}
		if cfg["api_key"] != "dd-secret-key" || cfg["site"] != "datadoghq.com" {
			t.Fatalf("unexpected config map: %#v", cfg)
		}
	})

	t.Run("disabled integration is denied", func(t *testing.T) {
		// Act
		allowed, cfgJSON, err := auth.AuthorizeToolExecution(context.Background(), testAPIKey, "prometheus", 0)

		// Assert
		if allowed || cfgJSON != "" || err == nil {
			t.Fatalf("expected disabled integration to fail, got (%v, %q, %v)", allowed, cfgJSON, err)
		}
	})

	t.Run("missing regular integration is denied", func(t *testing.T) {
		// Act
		allowed, cfgJSON, err := auth.AuthorizeToolExecution(context.Background(), testAPIKey, "loki", 0)

		// Assert
		if allowed || cfgJSON != "" || err == nil {
			t.Fatalf("expected missing integration to fail, got (%v, %q, %v)", allowed, cfgJSON, err)
		}
	})

	t.Run("configless tools absent from YAML are authorized with empty config", func(t *testing.T) {
		for _, tool := range []string{"list_my_integrations", "analyze_log_file"} {
			t.Run(tool, func(t *testing.T) {
				// Act
				allowed, cfgJSON, err := auth.AuthorizeToolExecution(context.Background(), testAPIKey, tool, 0)

				// Assert
				if err != nil || !allowed || cfgJSON != "" {
					t.Fatalf("AuthorizeToolExecution(%q) = (%v, %q, %v), want (true, \"\", nil)", tool, allowed, cfgJSON, err)
				}
			})
		}
	})

	t.Run("analyze_log_file explicitly enabled returns SSH JSON config", func(t *testing.T) {
		// Arrange
		yamlCfg := `
integrations:
  analyze_log_file:
    enabled: true
    description: "Remote SSH log analysis"
    config:
      ssh_host: "app.internal"
      ssh_user: "support"
      ssh_port: 22
`
		sshAuth, err := NewLocalConfigAuthenticatorFromBytes(testAPIKey, []byte(yamlCfg))
		if err != nil {
			t.Fatalf("unexpected constructor error: %v", err)
		}

		// Act
		allowed, cfgJSON, err := sshAuth.AuthorizeToolExecution(context.Background(), testAPIKey, "analyze_log_file", 0)

		// Assert
		if err != nil || !allowed {
			t.Fatalf("AuthorizeToolExecution(analyze_log_file) = (%v, %q, %v), want (true, json, nil)", allowed, cfgJSON, err)
		}
		var cfg map[string]any
		if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil {
			t.Fatalf("failed to unmarshal SSH config JSON: %v", err)
		}
		if cfg["ssh_host"] != "app.internal" || cfg["ssh_user"] != "support" || cfg["ssh_port"] != float64(22) {
			t.Fatalf("unexpected SSH config: %#v", cfg)
		}
	})

	t.Run("analyze_log_file explicitly disabled is denied", func(t *testing.T) {
		// Arrange
		yamlCfg := `
integrations:
  analyze_log_file:
    enabled: false
    description: "Disabled log analysis"
`
		disabledAuth, err := NewLocalConfigAuthenticatorFromBytes(testAPIKey, []byte(yamlCfg))
		if err != nil {
			t.Fatalf("unexpected constructor error: %v", err)
		}

		// Act
		allowed, cfgJSON, err := disabledAuth.AuthorizeToolExecution(context.Background(), testAPIKey, "analyze_log_file", 0)

		// Assert
		if allowed || cfgJSON != "" || err == nil {
			t.Fatalf("expected explicitly disabled analyze_log_file to be denied, got (%v, %q, %v)", allowed, cfgJSON, err)
		}
	})

	t.Run("canceled context returns error", func(t *testing.T) {
		// Act
		allowed, cfgJSON, err := auth.AuthorizeToolExecution(canceledContext(), testAPIKey, "datadog", 0)

		// Assert
		if !errors.Is(err, context.Canceled) || allowed || cfgJSON != "" {
			t.Fatalf("AuthorizeToolExecution(canceled) = (%v, %q, %v), want (false, \"\", context.Canceled)", allowed, cfgJSON, err)
		}
	})
}

func TestListIntegrations(t *testing.T) {
	// Arrange
	secretOne := "ULTRA_SECRET_TOKEN_ALPHA"
	secretTwo := "ULTRA_SECRET_PASSWORD_BETA"
	yamlCfg := fmt.Sprintf(`
integrations:
  zeta_tool:
    enabled: true
    description: "Zeta integration"
    config:
      token: %q
  alpha_tool:
    enabled: true
    description: "Alpha integration"
    config:
      password: %q
  middle_disabled:
    enabled: false
    description: "Should not appear"
    config:
      secret: "HIDDEN_DISABLED_SECRET"
`, secretOne, secretTwo)

	auth, err := NewLocalConfigAuthenticatorFromBytes(testAPIKey, []byte(yamlCfg))
	if err != nil {
		t.Fatalf("unexpected constructor error: %v", err)
	}

	t.Run("invalid token is rejected without leaking key or token", func(t *testing.T) {
		// Act
		list, err := auth.ListIntegrations(context.Background(), testBadToken)

		// Assert
		if list != nil || err == nil {
			t.Fatalf("expected error for invalid token, got (%+v, %v)", list, err)
		}
		if strings.Contains(err.Error(), testAPIKey) || strings.Contains(err.Error(), testBadToken) {
			t.Fatalf("error message leaked sensitive token/key: %q", err.Error())
		}
	})

	t.Run("returns only enabled integrations sorted alphabetically without secret leakage", func(t *testing.T) {
		// Act
		list, err := auth.ListIntegrations(context.Background(), testAPIKey)

		// Assert
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []domain.IntegrationInfo{
			{ToolName: "alpha_tool", IsActive: true, Description: "Alpha integration"},
			{ToolName: "zeta_tool", IsActive: true, Description: "Zeta integration"},
		}
		if !reflect.DeepEqual(list, want) {
			t.Fatalf("ListIntegrations() = %+v, want %+v", list, want)
		}
		serialized, err := json.Marshal(list)
		if err != nil {
			t.Fatalf("failed to marshal IntegrationInfo slice: %v", err)
		}
		for _, secret := range []string{secretOne, secretTwo, "HIDDEN_DISABLED_SECRET", testAPIKey} {
			if strings.Contains(string(serialized), secret) {
				t.Fatalf("IntegrationInfo leaked secret %q: %s", secret, serialized)
			}
		}
	})

	t.Run("mutating returned slice does not affect subsequent calls", func(t *testing.T) {
		// Arrange
		first, err := auth.ListIntegrations(context.Background(), testAPIKey)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// Act
		first[0].ToolName = "mutated_tool"
		first[0].IsActive = false
		first[0].Description = "mutated"

		second, err := auth.ListIntegrations(context.Background(), testAPIKey)

		// Assert
		if err != nil {
			t.Fatalf("unexpected error on second call: %v", err)
		}
		if second[0].ToolName != "alpha_tool" || !second[0].IsActive || second[0].Description != "Alpha integration" {
			t.Fatalf("internal activeList was mutated: %+v", second)
		}
	})

	t.Run("canceled context returns error", func(t *testing.T) {
		// Act
		list, err := auth.ListIntegrations(canceledContext(), testAPIKey)

		// Assert
		if !errors.Is(err, context.Canceled) || list != nil {
			t.Fatalf("ListIntegrations(canceled) = (%+v, %v), want (nil, context.Canceled)", list, err)
		}
	})
}

func TestCheckHealth(t *testing.T) {
	t.Run("valid existing config file returns nil", func(t *testing.T) {
		// Arrange
		path := writeTempConfig(t, "tenant_id: local\n")
		auth, err := NewLocalConfigAuthenticator(testAPIKey, path)
		if err != nil {
			t.Fatalf("unexpected constructor error: %v", err)
		}

		// Act
		err = auth.CheckHealth(context.Background())

		// Assert
		if err != nil {
			t.Fatalf("CheckHealth() unexpected error: %v", err)
		}
	})

	t.Run("empty configPath returns nil", func(t *testing.T) {
		// Arrange
		auth, err := NewLocalConfigAuthenticator(testAPIKey, "")
		if err != nil {
			t.Fatalf("unexpected constructor error: %v", err)
		}

		// Act
		err = auth.CheckHealth(context.Background())

		// Assert
		if err != nil {
			t.Fatalf("CheckHealth() unexpected error: %v", err)
		}
	})

	t.Run("deleted config file returns error", func(t *testing.T) {
		// Arrange
		path := writeTempConfig(t, "tenant_id: local\n")
		auth, err := NewLocalConfigAuthenticator(testAPIKey, path)
		if err != nil {
			t.Fatalf("unexpected constructor error: %v", err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatalf("failed to remove temp config: %v", err)
		}

		// Act
		err = auth.CheckHealth(context.Background())

		// Assert
		if err == nil {
			t.Fatal("expected error for deleted config file, got nil")
		}
	})

	t.Run("config path replaced by directory returns error", func(t *testing.T) {
		// Arrange
		path := writeTempConfig(t, "tenant_id: local\n")
		auth, err := NewLocalConfigAuthenticator(testAPIKey, path)
		if err != nil {
			t.Fatalf("unexpected constructor error: %v", err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatalf("failed to remove temp config: %v", err)
		}
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatalf("failed to create directory at config path: %v", err)
		}

		// Act
		err = auth.CheckHealth(context.Background())

		// Assert
		if err == nil || !strings.Contains(err.Error(), "directory") {
			t.Fatalf("expected directory error, got %v", err)
		}
	})

	t.Run("canceled context returns error", func(t *testing.T) {
		// Arrange
		auth, err := NewLocalConfigAuthenticator(testAPIKey, "")
		if err != nil {
			t.Fatalf("unexpected constructor error: %v", err)
		}

		// Act
		err = auth.CheckHealth(canceledContext())

		// Assert
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("CheckHealth(canceled) = %v, want context.Canceled", err)
		}
	})

	t.Run("zero-value authenticator with empty apiKey returns error", func(t *testing.T) {
		// Arrange
		auth := &LocalConfigAuthenticator{}

		// Act
		err := auth.CheckHealth(context.Background())

		// Assert
		if !errors.Is(err, errEmptyAPIKey) {
			t.Fatalf("CheckHealth() = %v, want %v", err, errEmptyAPIKey)
		}
	})
}

func TestConcurrency(t *testing.T) {
	// Arrange
	yamlCfg := `
tenant_id: concurrent-tenant
integrations:
  datadog:
    enabled: true
    description: "Datadog"
    config:
      site: "datadoghq.com"
  loki:
    enabled: true
    description: "Loki"
    config:
      url: "http://loki:3100"
`
	path := writeTempConfig(t, yamlCfg)
	auth, err := NewLocalConfigAuthenticator(testAPIKey, path)
	if err != nil {
		t.Fatalf("unexpected constructor error: %v", err)
	}

	const goroutines = 20
	const iterations = 50
	ctx := context.Background()
	errCh := make(chan error, goroutines*4)
	var wg sync.WaitGroup

	// Act
	for range goroutines {
		wg.Add(4)

		go func() {
			defer wg.Done()
			for range iterations {
				ok, tenantID, err := auth.Validate(ctx, "Bearer "+testAPIKey)
				if err != nil || !ok || tenantID != "concurrent-tenant" {
					errCh <- fmt.Errorf("Validate unexpected result: (%v, %q, %v)", ok, tenantID, err)
					return
				}
			}
		}()

		go func() {
			defer wg.Done()
			for range iterations {
				ok, cfgJSON, err := auth.AuthorizeToolExecution(ctx, testAPIKey, "datadog", 0)
				if err != nil || !ok || cfgJSON == "" {
					errCh <- fmt.Errorf("AuthorizeToolExecution unexpected result: (%v, %q, %v)", ok, cfgJSON, err)
					return
				}
			}
		}()

		go func() {
			defer wg.Done()
			for range iterations {
				list, err := auth.ListIntegrations(ctx, testAPIKey)
				if err != nil || len(list) != 2 {
					errCh <- fmt.Errorf("ListIntegrations unexpected result: (len=%d, %v)", len(list), err)
					return
				}
				list[0].ToolName = "mutated"
			}
		}()

		go func() {
			defer wg.Done()
			for range iterations {
				if err := auth.CheckHealth(ctx); err != nil {
					errCh <- fmt.Errorf("CheckHealth unexpected error: %v", err)
					return
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)

	// Assert
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestLocalAuditLogger(t *testing.T) {
	t.Run("logs INFO with structured JSON fields on success", func(t *testing.T) {
		// Arrange
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))
		auditLogger := NewLocalAuditLogger(logger)
		entry := domain.AuditLogEntry{
			TenantID:        "tenant-1",
			ApiKeyPrefix:    "sk_loca",
			SessionID:       "sess-42",
			Method:          "tools/call",
			ToolName:        "datadog",
			Status:          "success",
			DurationMs:      125,
			InputArguments:  `{"query":"cpu"}`,
			ResponseContent: "ok response",
		}

		// Act
		auditLogger.LogAsync(entry)

		// Assert
		var record map[string]any
		if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
			t.Fatalf("failed to parse JSON log %q: %v", buf.String(), err)
		}
		if record["level"] != "INFO" {
			t.Fatalf("level = %v, want INFO", record["level"])
		}
		if record["msg"] != auditLogMessage {
			t.Fatalf("msg = %v, want %s", record["msg"], auditLogMessage)
		}
		if record["tenant_id"] != "tenant-1" ||
			record["api_key_prefix"] != "sk_loca" ||
			record["session_id"] != "sess-42" ||
			record["method"] != "tools/call" ||
			record["tool_name"] != "datadog" ||
			record["status"] != "success" ||
			record["input_arguments"] != `{"query":"cpu"}` ||
			record["response_content"] != "ok response" {
			t.Fatalf("unexpected log fields: %#v", record)
		}
		if int64(record["duration_ms"].(float64)) != 125 {
			t.Fatalf("duration_ms = %v, want 125", record["duration_ms"])
		}
		if int(record["response_length"].(float64)) != len(entry.ResponseContent) {
			t.Fatalf("response_length = %v, want %d", record["response_length"], len(entry.ResponseContent))
		}
		if _, hasErr := record["error_message"]; hasErr {
			t.Fatalf("expected error_message to be omitted when empty, got %v", record["error_message"])
		}
	})

	t.Run("logs WARN with error_message when status is error", func(t *testing.T) {
		// Arrange
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))
		auditLogger := NewLocalAuditLogger(logger)
		entry := domain.AuditLogEntry{
			TenantID:     "tenant-1",
			ToolName:     "loki",
			Status:       "error",
			ErrorMessage: "connection refused",
			DurationMs:   12,
		}

		// Act
		auditLogger.LogAsync(entry)

		// Assert
		var record map[string]any
		if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
			t.Fatalf("failed to parse JSON log %q: %v", buf.String(), err)
		}
		if record["level"] != "WARN" {
			t.Fatalf("level = %v, want WARN", record["level"])
		}
		if record["error_message"] != "connection refused" {
			t.Fatalf("error_message = %v, want connection refused", record["error_message"])
		}
		if _, hasInput := record["input_arguments"]; hasInput {
			t.Fatalf("expected input_arguments to be omitted when empty, got %v", record["input_arguments"])
		}
	})

	t.Run("truncates large UTF-8 response cleanly and preserves original response_length", func(t *testing.T) {
		cases := []struct {
			name     string
			response string
		}{
			{
				name:     "2-byte accented char crossing 2048 boundary",
				response: strings.Repeat("a", maxResponseLogBytes-1) + "éção" + strings.Repeat("z", 100),
			},
			{
				name:     "4-byte emoji crossing 2048 boundary",
				response: strings.Repeat("b", maxResponseLogBytes-2) + "🚀🔥✅" + strings.Repeat("x", 100),
			},
			{
				name:     "dense Portuguese accents and emojis",
				response: strings.Repeat("Atenção: erro crítico 🚀 ", 150),
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Arrange
				var buf bytes.Buffer
				logger := slog.New(slog.NewJSONHandler(&buf, nil))
				auditLogger := NewLocalAuditLogger(logger)

				// Act
				auditLogger.LogAsync(domain.AuditLogEntry{
					Status:          "success",
					ResponseContent: tc.response,
				})

				// Assert
				var record map[string]any
				if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
					t.Fatalf("failed to parse JSON log %q: %v", buf.String(), err)
				}
				logged := record["response_content"].(string)
				if !utf8.ValidString(logged) {
					t.Fatalf("truncated response_content is not valid UTF-8: %q", logged)
				}
				if !strings.HasSuffix(logged, truncatedSuffix) {
					t.Fatalf("expected suffix %q on truncated response, got tail %q", truncatedSuffix, logged[len(logged)-20:])
				}
				prefix := strings.TrimSuffix(logged, truncatedSuffix)
				if len(prefix) > maxResponseLogBytes {
					t.Fatalf("truncated prefix length = %d, exceeds max %d", len(prefix), maxResponseLogBytes)
				}
				if !strings.HasPrefix(tc.response, prefix) {
					t.Fatal("truncated prefix does not match start of original response")
				}
				if gotLen := int(record["response_length"].(float64)); gotLen != len(tc.response) {
					t.Fatalf("response_length = %d, want original untruncated length %d", gotLen, len(tc.response))
				}
			})
		}
	})

	t.Run("NewLocalAuditLogger(nil) fallback does not panic", func(t *testing.T) {
		// Arrange
		auditLogger := NewLocalAuditLogger(nil)

		// Act & Assert (must not panic)
		auditLogger.LogAsync(domain.AuditLogEntry{Status: "success", ResponseContent: "hello"})
	})

	t.Run("LogAsync on nil receiver and zero-value logger does not panic", func(t *testing.T) {
		// Arrange
		var nilLogger *LocalAuditLogger
		zeroLogger := &LocalAuditLogger{}

		// Act & Assert (must not panic)
		nilLogger.LogAsync(domain.AuditLogEntry{Status: "error", ErrorMessage: "boom"})
		zeroLogger.LogAsync(domain.AuditLogEntry{Status: "success", ResponseContent: "ok"})
	})
}
