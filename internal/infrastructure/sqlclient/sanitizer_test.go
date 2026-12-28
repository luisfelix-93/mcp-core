package sqlclient

import (
	"strings"
	"testing"
)

var defaultWhitelist = []string{"dbo.Orders", "dbo.Items", "dbo.Products"}

func TestSanitize(t *testing.T) {
	t.Run("Accept", func(t *testing.T) {
		tests := []struct {
			name          string
			input         string
			maxRows       int
			whitelist     []string
			wantSubstring []string // substrings that MUST appear in the result
		}{
			{
				name:      "simple select injects TOP NOLOCK MAXDOP",
				input:     "SELECT * FROM dbo.Orders",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantSubstring: []string{
					"TOP 100",
					"WITH (NOLOCK)",
					"OPTION (MAXDOP 1)",
				},
			},
			{
				name:      "existing TOP is preserved",
				input:     "SELECT TOP 10 Id FROM dbo.Orders",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantSubstring: []string{
					"TOP 10",
					"WITH (NOLOCK)",
					"OPTION (MAXDOP 1)",
				},
			},
			{
				name:      "join validates both tables and adds NOLOCK to both",
				input:     "SELECT o.Id, o.Status FROM dbo.Orders o JOIN dbo.Items i ON o.Id = i.OrderId",
				maxRows:   50,
				whitelist: defaultWhitelist,
				wantSubstring: []string{
					"dbo.Orders WITH (NOLOCK)",
					"dbo.Items WITH (NOLOCK)",
					"OPTION (MAXDOP 1)",
				},
			},
			{
				name:      "CTE query is accepted",
				input:     "WITH cte AS (SELECT Id FROM dbo.Orders) SELECT * FROM cte",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantSubstring: []string{
					"TOP 100",
					"OPTION (MAXDOP 1)",
				},
			},
			{
				name:      "WHERE clause passes normally",
				input:     "SELECT * FROM dbo.Orders WHERE Status = 'Active'",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantSubstring: []string{
					"TOP 100",
					"WITH (NOLOCK)",
					"OPTION (MAXDOP 1)",
				},
			},
			{
				name:      "case insensitive select",
				input:     "select * from dbo.Orders",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantSubstring: []string{
					"TOP 100",
					"WITH (NOLOCK)",
					"OPTION (MAXDOP 1)",
				},
			},
			{
				name:      "default maxRows when zero",
				input:     "SELECT * FROM dbo.Orders",
				maxRows:   0,
				whitelist: defaultWhitelist,
				wantSubstring: []string{
					"TOP 100",
				},
			},
			{
				name:      "maxRows capped at 500",
				input:     "SELECT * FROM dbo.Orders",
				maxRows:   9999,
				whitelist: defaultWhitelist,
				wantSubstring: []string{
					"TOP 500",
				},
			},
			{
				name:      "nil whitelist allows all tables",
				input:     "SELECT * FROM dbo.AnyTable",
				maxRows:   100,
				whitelist: nil,
				wantSubstring: []string{
					"TOP 100",
				},
			},
			{
				name:      "empty whitelist allows all tables",
				input:     "SELECT * FROM dbo.AnyTable",
				maxRows:   100,
				whitelist: []string{},
				wantSubstring: []string{
					"TOP 100",
				},
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				result, err := Sanitize(tc.input, tc.maxRows, tc.whitelist)
				if err != nil {
					t.Fatalf("expected no error, got: %v", err)
				}

				for _, sub := range tc.wantSubstring {
					if !strings.Contains(result.Query, sub) {
						t.Errorf("expected query to contain %q\ngot: %s", sub, result.Query)
					}
				}
			})
		}
	})

	t.Run("Reject", func(t *testing.T) {
		tests := []struct {
			name      string
			input     string
			maxRows   int
			whitelist []string
			wantErr   string // substring expected in error message
		}{
			{
				name:      "UPDATE statement",
				input:     "UPDATE dbo.Orders SET Status = 'Done'",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantErr:   "UPDATE",
			},
			{
				name:      "DELETE statement",
				input:     "DELETE FROM dbo.Orders",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantErr:   "DELETE",
			},
			{
				name:      "DROP statement",
				input:     "DROP TABLE dbo.Orders",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantErr:   "DROP",
			},
			{
				name:      "INSERT statement",
				input:     "INSERT INTO dbo.Orders VALUES(1)",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantErr:   "INSERT",
			},
			{
				name:      "EXEC statement",
				input:     "EXEC sp_executesql N'SELECT 1'",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantErr:   "EXEC",
			},
			{
				name:      "multi-statement with semicolon",
				input:     "SELECT * FROM dbo.Orders; DROP TABLE dbo.Orders",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantErr:   ";",
			},
			{
				name:      "table not in whitelist",
				input:     "SELECT * FROM dbo.Secrets",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantErr:   "dbo.Secrets",
			},
			{
				name:      "OPENROWSET dangerous keyword",
				input:     "SELECT * FROM OPENROWSET('SQLNCLI', 'Server=hack')",
				maxRows:   100,
				whitelist: nil,
				wantErr:   "OPENROWSET",
			},
			{
				name:      "INTO keyword blocked",
				input:     "SELECT * INTO #temp FROM dbo.Orders",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantErr:   "INTO",
			},
			{
				name:      "WAITFOR keyword blocked",
				input:     "SELECT * FROM dbo.Orders WAITFOR DELAY '00:01:00'",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantErr:   "WAITFOR",
			},
			{
				name:      "empty query",
				input:     "   ",
				maxRows:   100,
				whitelist: nil,
				wantErr:   "vazia",
			},
			{
				name:      "xp_ prefix blocked",
				input:     "SELECT xp_cmdshell('dir')",
				maxRows:   100,
				whitelist: nil,
				wantErr:   "XP_",
			},
			{
				name:      "TRUNCATE statement",
				input:     "TRUNCATE TABLE dbo.Orders",
				maxRows:   100,
				whitelist: defaultWhitelist,
				wantErr:   "TRUNCATE",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				result, err := Sanitize(tc.input, tc.maxRows, tc.whitelist)
				if err == nil {
					t.Fatalf("expected error containing %q, got nil (result: %+v)", tc.wantErr, result)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("expected error to contain %q\ngot: %v", tc.wantErr, err)
				}
			})
		}
	})

	t.Run("WhitelistValidation", func(t *testing.T) {
		whitelist := []string{"dbo.Orders", "dbo.Items", "dbo.Products"}

		t.Run("single allowed table passes", func(t *testing.T) {
			_, err := Sanitize("SELECT * FROM dbo.Orders", 100, whitelist)
			if err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}
		})

		t.Run("disallowed table is rejected", func(t *testing.T) {
			_, err := Sanitize("SELECT * FROM dbo.Secrets", 100, whitelist)
			if err == nil {
				t.Fatal("expected error for disallowed table, got nil")
			}
			if !strings.Contains(err.Error(), "dbo.Secrets") {
				t.Errorf("error should mention the rejected table, got: %v", err)
			}
		})

		t.Run("join with one disallowed table is rejected", func(t *testing.T) {
			query := "SELECT * FROM dbo.Orders o JOIN dbo.Secrets s ON o.Id = s.OrderId"
			_, err := Sanitize(query, 100, whitelist)
			if err == nil {
				t.Fatal("expected error for disallowed table in JOIN, got nil")
			}
			if !strings.Contains(err.Error(), "dbo.Secrets") {
				t.Errorf("error should mention the rejected table, got: %v", err)
			}
		})

		t.Run("join with all allowed tables passes", func(t *testing.T) {
			query := "SELECT * FROM dbo.Orders o JOIN dbo.Items i ON o.Id = i.OrderId"
			_, err := Sanitize(query, 100, whitelist)
			if err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}
		})
	})

	t.Run("EmptyWhitelist", func(t *testing.T) {
		t.Run("nil whitelist allows any table", func(t *testing.T) {
			_, err := Sanitize("SELECT * FROM dbo.RandomTable", 100, nil)
			if err != nil {
				t.Fatalf("expected no error with nil whitelist, got: %v", err)
			}
		})

		t.Run("empty slice whitelist allows any table", func(t *testing.T) {
			_, err := Sanitize("SELECT * FROM dbo.RandomTable", 100, []string{})
			if err != nil {
				t.Fatalf("expected no error with empty whitelist, got: %v", err)
			}
		})
	})

	t.Run("Idempotency", func(t *testing.T) {
		t.Run("existing TOP is not duplicated", func(t *testing.T) {
			result, err := Sanitize("SELECT TOP 10 * FROM dbo.Orders", 100, defaultWhitelist)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			count := strings.Count(strings.ToUpper(result.Query), "TOP")
			if count != 1 {
				t.Errorf("expected exactly 1 TOP clause, found %d in: %s", count, result.Query)
			}
		})

		t.Run("existing NOLOCK is not duplicated", func(t *testing.T) {
			result, err := Sanitize(
				"SELECT * FROM dbo.Orders WITH (NOLOCK)",
				100, defaultWhitelist,
			)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			count := strings.Count(strings.ToUpper(result.Query), "NOLOCK")
			if count != 1 {
				t.Errorf("expected exactly 1 NOLOCK, found %d in: %s", count, result.Query)
			}
		})

		t.Run("existing MAXDOP is not duplicated", func(t *testing.T) {
			result, err := Sanitize(
				"SELECT * FROM dbo.Orders OPTION (MAXDOP 1)",
				100, defaultWhitelist,
			)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			count := strings.Count(strings.ToUpper(result.Query), "MAXDOP")
			if count != 1 {
				t.Errorf("expected exactly 1 MAXDOP, found %d in: %s", count, result.Query)
			}
		})
	})

	t.Run("WasModified", func(t *testing.T) {
		t.Run("simple query is modified", func(t *testing.T) {
			result, err := Sanitize("SELECT * FROM dbo.Orders", 100, defaultWhitelist)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !result.WasModified {
				t.Error("expected WasModified to be true")
			}
		})

		t.Run("fully decorated query is still modified for NOLOCK", func(t *testing.T) {
			result, err := Sanitize(
				"SELECT TOP 10 * FROM dbo.Orders WITH (NOLOCK) OPTION (MAXDOP 1)",
				100, defaultWhitelist,
			)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result.WasModified {
				t.Error("expected WasModified to be false for fully decorated query")
			}
		})
	})

	t.Run("Warnings", func(t *testing.T) {
		result, err := Sanitize("SELECT * FROM dbo.Orders", 100, defaultWhitelist)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(result.Warnings) == 0 {
			t.Error("expected warnings to be populated when query is modified")
		}
	})

	t.Run("PortugueseErrors", func(t *testing.T) {
		_, err := Sanitize("DELETE FROM dbo.Orders", 100, defaultWhitelist)
		if err == nil {
			t.Fatal("expected error")
		}
		// Verify error message is in Portuguese
		msg := err.Error()
		if !strings.Contains(msg, "não é permitida") {
			t.Errorf("error message should be in Portuguese, got: %s", msg)
		}
	})
}

func TestSanitize_Postgres(t *testing.T) {
	pgWhitelist := []string{"public.orders", "public.items", "users"}

	t.Run("Accept", func(t *testing.T) {
		res, err := SanitizeWithDialect("SELECT id, name FROM public.orders", 100, pgWhitelist, DialectPostgres)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.HasSuffix(res.Query, "LIMIT 100") {
			t.Errorf("expected query to end with LIMIT 100, got: %s", res.Query)
		}
		if strings.Contains(res.Query, "TOP") || strings.Contains(res.Query, "NOLOCK") {
			t.Errorf("postgres query should not have TOP or NOLOCK, got: %s", res.Query)
		}
	})

	t.Run("Preserve smaller limit", func(t *testing.T) {
		res, err := SanitizeWithDialect("SELECT id FROM public.orders LIMIT 25", 100, pgWhitelist, DialectPostgres)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(res.Query, "LIMIT 25") {
			t.Errorf("expected query to preserve LIMIT 25, got: %s", res.Query)
		}
	})

	t.Run("Clamp larger limit", func(t *testing.T) {
		res, err := SanitizeWithDialect("SELECT id FROM public.orders LIMIT 999", 50, pgWhitelist, DialectPostgres)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(res.Query, "LIMIT 50") {
			t.Errorf("expected query to clamp to LIMIT 50, got: %s", res.Query)
		}
	})

	t.Run("Quotes and public fallback", func(t *testing.T) {
		res, err := SanitizeWithDialect(`SELECT * FROM "orders"`, 100, pgWhitelist, DialectPostgres)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(res.Query, "LIMIT 100") {
			t.Errorf("expected query with quotes to pass and have LIMIT 100, got: %s", res.Query)
		}
	})

	t.Run("Reject dangerous keywords", func(t *testing.T) {
		dangerous := []string{
			"SELECT pg_sleep(5) FROM public.orders",
			"SELECT pg_terminate_backend(1234) FROM public.orders",
			"COPY public.orders TO '/tmp/data.csv'",
		}
		for _, q := range dangerous {
			_, err := SanitizeWithDialect(q, 100, pgWhitelist, DialectPostgres)
			if err == nil {
				t.Errorf("expected error for query %s, got nil", q)
			}
		}
	})
}

func TestSanitize_MySQL(t *testing.T) {
	myWhitelist := []string{"mydb.orders", "mydb.items", "users"}

	t.Run("Accept with backticks", func(t *testing.T) {
		res, err := SanitizeWithDialect("SELECT id, total FROM `mydb`.`orders`", 100, myWhitelist, DialectMySQL)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.HasSuffix(res.Query, "LIMIT 100") {
			t.Errorf("expected query to end with LIMIT 100, got: %s", res.Query)
		}
		if strings.Contains(res.Query, "TOP") || strings.Contains(res.Query, "NOLOCK") {
			t.Errorf("mysql query should not have TOP or NOLOCK, got: %s", res.Query)
		}
	})

	t.Run("Reject dangerous keywords", func(t *testing.T) {
		dangerous := []string{
			"SELECT sleep(5) FROM `mydb`.`orders`",
			"SELECT benchmark(1000000, MD5(1)) FROM `mydb`.`orders`",
			"SELECT * FROM `mydb`.`orders` INTO OUTFILE '/tmp/out.csv'",
		}
		for _, q := range dangerous {
			_, err := SanitizeWithDialect(q, 100, myWhitelist, DialectMySQL)
			if err == nil {
				t.Errorf("expected error for query %s, got nil", q)
			}
		}
	})
}
