package tools

import (
	"context"
	"strings"
	"testing"
)

func TestMySQLQueryTool_Metadata(t *testing.T) {
	tool := NewMySQLQueryTool(nil)

	if tool.Name() != "query_mysql" {
		t.Errorf("expected 'query_mysql', got '%s'", tool.Name())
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

func TestMySQLQueryTool_ExecutionValidation(t *testing.T) {
	mockAuth := &testAuthenticator{
		authorized: true,
		configJSON: `{"sql_host":"localhost","sql_port":3306,"sql_database":"testdb","sql_user":"root","sql_pass":"secret","allowed_tables":["orders"]}`,
	}
	tool := NewMySQLQueryTool(mockAuth)
	ctx := testContextWithAPIKey(context.Background())

	t.Run("empty query returns error", func(t *testing.T) {
		_, err := tool.Execute(ctx, map[string]any{"query": ""})
		if err == nil {
			t.Fatal("expected error for empty query")
		}
	})

	t.Run("blocked DML returns rejection", func(t *testing.T) {
		_, err := tool.Execute(ctx, map[string]any{"query": "UPDATE orders SET status = 'cancelled'"})
		if err == nil {
			t.Fatal("expected error for UPDATE query")
		}
		if !strings.Contains(err.Error(), "query rejeitada") {
			t.Errorf("expected 'query rejeitada' in error, got: %v", err)
		}
	})

	t.Run("disallowed table returns rejection", func(t *testing.T) {
		_, err := tool.Execute(ctx, map[string]any{"query": "SELECT * FROM `mysql`.`user`"})
		if err == nil {
			t.Fatal("expected error for disallowed table")
		}
		if !strings.Contains(err.Error(), "query rejeitada") {
			t.Errorf("expected 'query rejeitada' in error, got: %v", err)
		}
	})
}

func TestMySQLSchemaDiscoveryTool_Metadata(t *testing.T) {
	tool := NewMySQLSchemaDiscoveryTool(nil)

	if tool.Name() != "discover_mysql_schema" {
		t.Errorf("expected 'discover_mysql_schema', got '%s'", tool.Name())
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

func TestMySQLSchemaDiscoveryTool_WhitelistCheck(t *testing.T) {
	mockAuth := &testAuthenticator{
		authorized: true,
		configJSON: `{"sql_host":"localhost","sql_port":3306,"sql_database":"testdb","sql_user":"root","sql_pass":"secret","allowed_tables":["orders"]}`,
	}
	tool := NewMySQLSchemaDiscoveryTool(mockAuth)
	ctx := testContextWithAPIKey(context.Background())

	t.Run("disallowed table inspection is blocked before db query", func(t *testing.T) {
		_, err := tool.Execute(ctx, map[string]any{"table_name": "passwords"})
		if err == nil {
			t.Fatal("expected error inspecting table outside whitelist")
		}
		if !strings.Contains(err.Error(), "não está na lista de tabelas permitidas") {
			t.Errorf("expected whitelist error, got: %v", err)
		}
	})
}
