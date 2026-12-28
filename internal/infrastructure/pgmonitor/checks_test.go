package pgmonitor

import (
	"testing"
)

func TestRegistryReturns12Checks(t *testing.T) {
	checks := Registry()
	if len(checks) != 12 {
		t.Errorf("expected 12 checks, got %d", len(checks))
	}
}

func TestAllCheckKeysIncludes13Entries(t *testing.T) {
	keys := AllCheckKeys()
	// 12 checks + "all"
	if len(keys) != 13 {
		t.Errorf("expected 13 keys (12 checks + 'all'), got %d", len(keys))
	}

	// Verify "all" is included
	found := false
	for _, k := range keys {
		if k == "all" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected 'all' key in AllCheckKeys()")
	}
}

func TestCheckByKeyFound(t *testing.T) {
	check, err := CheckByKey("connections")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if check.Key != "connections" {
		t.Errorf("expected key 'connections', got '%s'", check.Key)
	}
	if check.Query == "" {
		t.Error("expected non-empty query")
	}
}

func TestCheckByKeyNotFound(t *testing.T) {
	_, err := CheckByKey("nonexistent")
	if err == nil {
		t.Error("expected error for nonexistent check")
	}
}

func TestAllChecksHaveRequiredFields(t *testing.T) {
	for _, check := range Registry() {
		if check.Key == "" {
			t.Error("check has empty key")
		}
		if check.Name == "" {
			t.Errorf("check '%s' has empty name", check.Key)
		}
		if check.Description == "" {
			t.Errorf("check '%s' has empty description", check.Key)
		}
		if check.Query == "" {
			t.Errorf("check '%s' has empty query", check.Key)
		}
	}
}

func TestUniqueCheckKeys(t *testing.T) {
	seen := make(map[string]bool)
	for _, check := range Registry() {
		if seen[check.Key] {
			t.Errorf("duplicate check key: '%s'", check.Key)
		}
		seen[check.Key] = true
	}
}

func TestSlowQueriesRequiresExtension(t *testing.T) {
	check, err := CheckByKey("slow_queries")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if check.RequiresExt != "pg_stat_statements" {
		t.Errorf("expected RequiresExt='pg_stat_statements', got '%s'", check.RequiresExt)
	}
}

func TestConnectionsNoExtensionRequired(t *testing.T) {
	check, err := CheckByKey("connections")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if check.RequiresExt != "" {
		t.Errorf("connections check should not require an extension, got '%s'", check.RequiresExt)
	}
}

func TestFormatterMarkdownOutput(t *testing.T) {
	results := []CheckResult{
		{
			Key:         "database_size",
			Name:        "Tamanho do Banco",
			Description: "Tamanho total do banco de dados atual.",
			Columns:     []string{"database_name", "total_size"},
			Rows: []map[string]any{
				{"database_name": "mydb", "total_size": "15 MB"},
			},
			RowCount:   1,
			Status:     "ok",
			DurationMs: 12,
		},
		{
			Key:         "slow_queries",
			Name:        "Queries Mais Lentas",
			Description: "Top 10 queries por tempo médio de execução.",
			Status:      "unavailable",
			Message:     "Extensão 'pg_stat_statements' não está instalada neste banco.",
		},
	}

	md := FormatMarkdown(results, "neon-prod")

	// Verify structure
	if md == "" {
		t.Fatal("expected non-empty markdown output")
	}
	if !contains(md, "neon-prod") {
		t.Error("expected alias in markdown output")
	}
	if !contains(md, "🟢") {
		t.Error("expected OK icon in markdown output")
	}
	if !contains(md, "⚪") {
		t.Error("expected unavailable icon in markdown output")
	}
	if !contains(md, "mydb") {
		t.Error("expected row data in markdown output")
	}
}

func TestFormatterJSONOutput(t *testing.T) {
	results := []CheckResult{
		{
			Key:        "connections",
			Name:       "Conexões Ativas",
			Status:     "ok",
			RowCount:   2,
			DurationMs: 5,
		},
	}

	data := FormatJSON(results, "supabase-dev")

	alias, ok := data["database_alias"].(string)
	if !ok || alias != "supabase-dev" {
		t.Errorf("expected alias 'supabase-dev', got '%v'", data["database_alias"])
	}

	summary, ok := data["summary"].(map[string]any)
	if !ok {
		t.Fatal("expected summary map")
	}
	if summary["total_checks"] != 1 {
		t.Errorf("expected total_checks=1, got %v", summary["total_checks"])
	}
	if summary["ok"] != 1 {
		t.Errorf("expected ok=1, got %v", summary["ok"])
	}
}

func TestEnsureSSLAddsSSLMode(t *testing.T) {
	url := ensureSSL("postgres://user:pass@host:5432/db")
	if !contains(url, "sslmode=require") {
		t.Errorf("expected sslmode=require in URL, got '%s'", url)
	}
}

func TestEnsureSSLPreservesExistingSSLMode(t *testing.T) {
	url := ensureSSL("postgres://user:pass@host:5432/db?sslmode=disable")
	if contains(url, "sslmode=require") {
		t.Errorf("should not override existing sslmode, got '%s'", url)
	}
}

func TestSanitizeURLForLog(t *testing.T) {
	sanitized := sanitizeURLForLog("postgres://user:secretpass@host:5432/db")
	if containsStr(sanitized, "secretpass") {
		t.Errorf("password should be masked, got '%s'", sanitized)
	}
	// url.UserPassword URL-encodes the *** as %2A%2A%2A
	if !containsStr(sanitized, "%2A%2A%2A") && !containsStr(sanitized, "***") {
		t.Errorf("expected masked password in sanitized URL, got '%s'", sanitized)
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsStr(s, substr))
}

func containsStr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
