package localauth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"mcp-core/internal/domain"
)

const (
	// DefaultTenantID is used when tenant_id is omitted or empty in local config.
	DefaultTenantID = "local"
	bearerPrefix    = "Bearer "
)

var (
	errEmptyAPIKey  = errors.New("local authenticator requires a non-empty API key")
	errUnauthorized = errors.New("unauthorized: invalid API key")

	configlessTools = map[string]struct{}{
		"list_my_integrations": {},
		"analyze_log_file":     {},
	}
)

var _ domain.Authenticator = (*LocalConfigAuthenticator)(nil)

// Config represents the root YAML schema for local authentication and integrations.
type Config struct {
	TenantID     string                       `yaml:"tenant_id"`
	Integrations map[string]IntegrationConfig `yaml:"integrations"`
}

// IntegrationConfig defines a single tool integration entry in the local YAML config.
type IntegrationConfig struct {
	Enabled     bool           `yaml:"enabled"`
	Description string         `yaml:"description"`
	Config      map[string]any `yaml:"config"`
}

type parsedIntegration struct {
	enabled     bool
	description string
	configJSON  string
}

// LocalConfigAuthenticator implements domain.Authenticator using a local API key
// and an optional YAML integration configuration file.
type LocalConfigAuthenticator struct {
	apiKey       string
	configPath   string
	tenantID     string
	integrations map[string]parsedIntegration
	activeList   []domain.IntegrationInfo
}

// NewLocalConfigAuthenticator constructs an authenticator from an API key and optional YAML file path.
// If configPath is empty, it initializes with DefaultTenantID and zero integrations.
func NewLocalConfigAuthenticator(apiKey string, configPath string) (*LocalConfigAuthenticator, error) {
	trimmedKey, err := validateAPIKey(apiKey)
	if err != nil {
		return nil, err
	}

	var yamlData []byte
	if configPath != "" {
		yamlData, err = os.ReadFile(configPath)
		if err != nil {
			return nil, fmt.Errorf("read local config %q: %w", configPath, err)
		}
	}

	return buildAuthenticator(trimmedKey, configPath, yamlData)
}

// NewLocalConfigAuthenticatorFromBytes constructs an authenticator from an API key and raw YAML bytes.
func NewLocalConfigAuthenticatorFromBytes(apiKey string, yamlData []byte) (*LocalConfigAuthenticator, error) {
	trimmedKey, err := validateAPIKey(apiKey)
	if err != nil {
		return nil, err
	}

	return buildAuthenticator(trimmedKey, "", yamlData)
}

// Validate checks the context and validates the provided token in constant time.
func (a *LocalConfigAuthenticator) Validate(ctx context.Context, token string) (bool, string, error) {
	if err := ctx.Err(); err != nil {
		return false, "", err
	}
	if !a.isValidToken(token) {
		return false, "", nil
	}
	return true, a.tenantID, nil
}

// AuthorizeToolExecution verifies the token and returns the pre-marshaled JSON config for the tool.
func (a *LocalConfigAuthenticator) AuthorizeToolExecution(ctx context.Context, token string, toolName string, _ float64) (bool, string, error) {
	if err := ctx.Err(); err != nil {
		return false, "", err
	}
	if !a.isValidToken(token) {
		return false, "", errUnauthorized
	}

	intg, exists := a.integrations[toolName]
	if exists {
		if !intg.enabled {
			return false, "", fmt.Errorf("integration %q is disabled in local config", toolName)
		}
		return true, intg.configJSON, nil
	}

	if _, ok := configlessTools[toolName]; ok {
		return true, "", nil
	}

	return false, "", fmt.Errorf("integration %q is not configured in local config", toolName)
}

// ListIntegrations returns a fresh slice of active integrations sorted by ToolName without sensitive config data.
func (a *LocalConfigAuthenticator) ListIntegrations(ctx context.Context, token string) ([]domain.IntegrationInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !a.isValidToken(token) {
		return nil, errUnauthorized
	}

	result := make([]domain.IntegrationInfo, len(a.activeList))
	copy(result, a.activeList)
	return result, nil
}

// CheckHealth verifies the authenticator has an API key and, when configured, that the config file exists.
func (a *LocalConfigAuthenticator) CheckHealth(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.apiKey == "" {
		return errEmptyAPIKey
	}
	if a.configPath != "" {
		info, err := os.Stat(a.configPath)
		if err != nil {
			return fmt.Errorf("local config file unavailable: %w", err)
		}
		if info.IsDir() {
			return fmt.Errorf("local config path is a directory: %q", a.configPath)
		}
	}
	return nil
}

func (a *LocalConfigAuthenticator) isValidToken(token string) bool {
	normalized := normalizeToken(token)
	if normalized == "" || a.apiKey == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(normalized), []byte(a.apiKey)) == 1
}

func validateAPIKey(apiKey string) (string, error) {
	trimmed := strings.TrimSpace(apiKey)
	if trimmed == "" {
		return "", errEmptyAPIKey
	}
	return trimmed, nil
}

func normalizeToken(token string) string {
	trimmed := strings.TrimSpace(token)
	if len(trimmed) >= len(bearerPrefix) && strings.EqualFold(trimmed[:len(bearerPrefix)], bearerPrefix) {
		trimmed = strings.TrimSpace(trimmed[len(bearerPrefix):])
	}
	return trimmed
}

func buildAuthenticator(apiKey string, configPath string, yamlData []byte) (*LocalConfigAuthenticator, error) {
	var cfg Config
	if len(yamlData) > 0 {
		if err := yaml.Unmarshal(yamlData, &cfg); err != nil {
			return nil, fmt.Errorf("parse local config YAML: %w", err)
		}
	}

	tenantID := strings.TrimSpace(os.ExpandEnv(cfg.TenantID))
	if tenantID == "" {
		tenantID = DefaultTenantID
	}

	integrations, activeList, err := compileIntegrations(cfg.Integrations)
	if err != nil {
		return nil, err
	}

	return &LocalConfigAuthenticator{
		apiKey:       apiKey,
		configPath:   configPath,
		tenantID:     tenantID,
		integrations: integrations,
		activeList:   activeList,
	}, nil
}

func compileIntegrations(raw map[string]IntegrationConfig) (map[string]parsedIntegration, []domain.IntegrationInfo, error) {
	parsed := make(map[string]parsedIntegration, len(raw))
	active := make([]domain.IntegrationInfo, 0, len(raw))

	for toolName, intg := range raw {
		desc := os.ExpandEnv(intg.Description)

		configJSON, err := marshalExpandedConfig(toolName, intg.Config)
		if err != nil {
			return nil, nil, err
		}

		parsed[toolName] = parsedIntegration{
			enabled:     intg.Enabled,
			description: desc,
			configJSON:  configJSON,
		}

		if intg.Enabled {
			active = append(active, domain.IntegrationInfo{
				ToolName:    toolName,
				IsActive:    true,
				Description: desc,
			})
		}
	}

	sort.Slice(active, func(i, j int) bool {
		return active[i].ToolName < active[j].ToolName
	})

	return parsed, active, nil
}

func marshalExpandedConfig(toolName string, cfg map[string]any) (string, error) {
	if len(cfg) == 0 {
		return "", nil
	}

	expanded := expandValue(cfg)
	data, err := json.Marshal(expanded)
	if err != nil {
		return "", fmt.Errorf("marshal config for integration %q: %w", toolName, err)
	}
	return string(data), nil
}

func expandValue(v any) any {
	switch val := v.(type) {
	case string:
		return os.ExpandEnv(val)
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = expandValue(elem)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, elem := range val {
			out[k] = expandValue(elem)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(val))
		for k, elem := range val {
			out[fmt.Sprint(k)] = expandValue(elem)
		}
		return out
	default:
		return val
	}
}
