package tools

import (
	"context"
	"strings"
	"testing"
)

func TestPostgresQueryTool_Metadata(t *testing.T) {
	tool := NewPostgresQueryTool(nil)

	if tool.Name() != "query_postgres" {
		t.Errorf("expected 'query_postgres', got '%s'", tool.Name())
	}

	if tool.Description() == "" {
		t.Error("expected non-empty description")
	}

	schema := tool.GetInputSchema()
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("expected properties in schema")
	}

	for _, field := range []string{"query", "max_rows", "output_format"} {
		if _, exists := props[field]; !exists {
			t.Errorf("field %q missing from schema properties", field)
		}
	}

	required, ok := schema["required"].([]string)
	if !ok || len(required) != 1 || required[0] != "query" {
		t.Errorf("expected required to contain ['query'], got %v", required)
	}
}

func TestPostgresQueryTool_ExecutionValidation(t *testing.T) {
	mockAuth := &testAuthenticator{
		authorized: true,
		configJSON: `{"sql_host":"localhost","sql_port":5432,"sql_database":"testdb","sql_user":"postgres","sql_pass":"secret","allowed_tables":["orders"]}`,
	}
	tool := NewPostgresQueryTool(mockAuth)
	ctx := testContextWithAPIKey(context.Background())

	t.Run("empty query returns error", func(t *testing.T) {
		_, err := tool.Execute(ctx, map[string]any{"query": ""})
		if err == nil {
			t.Fatal("expected error for empty query")
		}
	})

	t.Run("blocked DML returns rejection", func(t *testing.T) {
		_, err := tool.Execute(ctx, map[string]any{"query": "DELETE FROM orders"})
		if err == nil {
			t.Fatal("expected error for DELETE query")
		}
		if !strings.Contains(err.Error(), "query rejeitada") {
			t.Errorf("expected 'query rejeitada' in error, got: %v", err)
		}
	})

	t.Run("disallowed table returns rejection", func(t *testing.T) {
		_, err := tool.Execute(ctx, map[string]any{"query": "SELECT * FROM secret_salaries"})
		if err == nil {
			t.Fatal("expected error for disallowed table")
		}
		if !strings.Contains(err.Error(), "query rejeitada") {
			t.Errorf("expected 'query rejeitada' in error, got: %v", err)
		}
	})
}

func TestPostgresSchemaDiscoveryTool_Metadata(t *testing.T) {
	tool := NewPostgresSchemaDiscoveryTool(nil)

	if tool.Name() != "discover_postgres_schema" {
		t.Errorf("expected 'discover_postgres_schema', got '%s'", tool.Name())
	}

	if tool.Description() == "" {
		t.Error("expected non-empty description")
	}

	schema := tool.GetInputSchema()
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("expected properties in schema")
	}

	for _, field := range []string{"table_name", "schema_name", "output_format"} {
		if _, exists := props[field]; !exists {
			t.Errorf("field %q missing from schema properties", field)
		}
	}
}

func TestPostgresSchemaDiscoveryTool_WhitelistCheck(t *testing.T) {
	mockAuth := &testAuthenticator{
		authorized: true,
		configJSON: `{"sql_host":"localhost","sql_port":5432,"sql_database":"testdb","sql_user":"postgres","sql_pass":"secret","allowed_tables":["public.orders"]}`,
	}
	tool := NewPostgresSchemaDiscoveryTool(mockAuth)
	ctx := testContextWithAPIKey(context.Background())

	t.Run("disallowed table inspection is blocked before db query", func(t *testing.T) {
		_, err := tool.Execute(ctx, map[string]any{"table_name": "forbidden_table"})
		if err == nil {
			t.Fatal("expected error inspecting table outside whitelist")
		}
		if !strings.Contains(err.Error(), "não está na lista de tabelas permitidas") {
			t.Errorf("expected whitelist error, got: %v", err)
		}
	})
}
