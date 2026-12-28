package sqlclient

import (
	"sort"
	"testing"
)

func TestIsPIIColumn(t *testing.T) {
	tests := []struct {
		name           string
		tenantColumns  []string
		columnName     string
		expectedResult bool
	}{
		// Built-in patterns - exact match
		{name: "cpf lowercase", columnName: "cpf", expectedResult: true},
		{name: "CPF uppercase", columnName: "CPF", expectedResult: true},
		{name: "email", columnName: "email", expectedResult: true},
		{name: "telefone", columnName: "telefone", expectedResult: true},
		{name: "nome_completo", columnName: "nome_completo", expectedResult: true},
		{name: "senha", columnName: "senha", expectedResult: true},
		{name: "password", columnName: "password", expectedResult: true},
		{name: "data_nascimento", columnName: "data_nascimento", expectedResult: true},

		// Built-in patterns - substring match
		{name: "customer_email contains email", columnName: "customer_email", expectedResult: true},
		{name: "user_cpf contains cpf", columnName: "user_cpf", expectedResult: true},
		{name: "StatusName contains name", columnName: "StatusName", expectedResult: true},
		{name: "customer_name contains name", columnName: "customer_name", expectedResult: true},
		{name: "filename contains name", columnName: "filename", expectedResult: true},
		{name: "full_name_display", columnName: "full_name_display", expectedResult: true},
		{name: "user_phone_number", columnName: "user_phone_number", expectedResult: true},

		// Non-PII columns
		{name: "OrderId is not PII", columnName: "OrderId", expectedResult: false},
		{name: "Status is not PII", columnName: "Status", expectedResult: false},
		{name: "CreatedAt is not PII", columnName: "CreatedAt", expectedResult: false},
		{name: "Amount is not PII", columnName: "Amount", expectedResult: false},
		{name: "Quantity is not PII", columnName: "Quantity", expectedResult: false},
		{name: "Id is not PII", columnName: "Id", expectedResult: false},

		// Tenant-configured columns
		{
			name:           "tenant configured custom_field",
			tenantColumns:  []string{"custom_field"},
			columnName:     "custom_field",
			expectedResult: true,
		},
		{
			name:           "tenant configured case insensitive",
			tenantColumns:  []string{"MySpecialField"},
			columnName:     "myspecialfield",
			expectedResult: true,
		},
		{
			name:           "non-matching with tenant config",
			tenantColumns:  []string{"custom_field"},
			columnName:     "Amount",
			expectedResult: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			masker := NewPIIMasker(tc.tenantColumns)
			got := masker.IsPIIColumn(tc.columnName)
			if got != tc.expectedResult {
				t.Errorf("IsPIIColumn(%q) = %v, want %v", tc.columnName, got, tc.expectedResult)
			}
		})
	}
}

func TestMaskValue(t *testing.T) {
	tests := []struct {
		name     string
		value    any
		expected any
	}{
		{name: "nil value", value: nil, expected: nil},
		{name: "empty string", value: "", expected: ""},

		// CPF masking
		{name: "CPF format", value: "123.456.789-00", expected: "***.456.***-**"},
		{name: "another CPF", value: "000.111.222-33", expected: "***.111.***-**"},

		// CNPJ masking
		{name: "CNPJ format", value: "12.345.678/0001-90", expected: "**.345.***/****-**"},

		// Email masking
		{name: "simple email", value: "joao@empresa.com", expected: "j***@e***.com"},
		{name: "email with dots", value: "maria.silva@dominio.com.br", expected: "m***@d***.com.br"},

		// Phone masking
		{name: "phone formatted", value: "(11) 98765-4321", expected: "11*******21"},
		{name: "phone raw digits", value: "11987654321", expected: "11*******21"},

		// Generic masking
		{name: "single word name", value: "João", expected: "J***"},
		{name: "multi-word name", value: "João da Silva", expected: "J*** d*** S***"},
		{name: "short value", value: "AB", expected: "A***"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := maskValue(tc.value)
			if got != tc.expected {
				t.Errorf("maskValue(%v) = %v, want %v", tc.value, got, tc.expected)
			}
		})
	}
}

func TestMaskResults(t *testing.T) {
	t.Run("masks PII columns and preserves non-PII", func(t *testing.T) {
		masker := NewPIIMasker(nil)
		columns := []string{"cpf", "email", "nome", "Status"}
		rows := []map[string]any{
			{"cpf": "123.456.789-00", "email": "joao@empresa.com", "nome": "João da Silva", "Status": "Active"},
		}

		masked, maskedCols := masker.MaskResults(rows, columns)

		if masked[0]["Status"] != "Active" {
			t.Errorf("Status should not be masked, got %v", masked[0]["Status"])
		}
		if masked[0]["cpf"] != "***.456.***-**" {
			t.Errorf("CPF masking incorrect, got %v", masked[0]["cpf"])
		}
		if masked[0]["email"] != "j***@e***.com" {
			t.Errorf("Email masking incorrect, got %v", masked[0]["email"])
		}
		if masked[0]["nome"] != "J*** d*** S***" {
			t.Errorf("Nome masking incorrect, got %v", masked[0]["nome"])
		}

		sort.Strings(maskedCols)
		expectedCols := []string{"cpf", "email", "nome"}
		sort.Strings(expectedCols)
		if len(maskedCols) != len(expectedCols) {
			t.Fatalf("Expected %d masked columns, got %d: %v", len(expectedCols), len(maskedCols), maskedCols)
		}
		for i, col := range maskedCols {
			if col != expectedCols[i] {
				t.Errorf("Masked column mismatch at %d: got %q, want %q", i, col, expectedCols[i])
			}
		}
	})

	t.Run("nil value in PII column stays nil", func(t *testing.T) {
		masker := NewPIIMasker(nil)
		columns := []string{"cpf"}
		rows := []map[string]any{
			{"cpf": nil},
		}

		masked, _ := masker.MaskResults(rows, columns)

		if masked[0]["cpf"] != nil {
			t.Errorf("nil PII value should stay nil, got %v", masked[0]["cpf"])
		}
	})

	t.Run("empty rows returns empty", func(t *testing.T) {
		masker := NewPIIMasker(nil)
		rows := []map[string]any{}
		columns := []string{"cpf"}

		masked, maskedCols := masker.MaskResults(rows, columns)

		if len(masked) != 0 {
			t.Errorf("Expected empty result, got %v", masked)
		}
		if maskedCols != nil {
			t.Errorf("Expected nil masked columns for empty rows, got %v", maskedCols)
		}
	})

	t.Run("no PII columns returns original rows", func(t *testing.T) {
		masker := NewPIIMasker(nil)
		columns := []string{"OrderId", "Status", "Amount"}
		rows := []map[string]any{
			{"OrderId": 1, "Status": "Active", "Amount": 99.90},
		}

		masked, maskedCols := masker.MaskResults(rows, columns)

		if masked[0]["OrderId"] != 1 {
			t.Errorf("OrderId should not change, got %v", masked[0]["OrderId"])
		}
		if masked[0]["Status"] != "Active" {
			t.Errorf("Status should not change, got %v", masked[0]["Status"])
		}
		if maskedCols != nil {
			t.Errorf("Expected nil masked columns when no PII, got %v", maskedCols)
		}
	})

	t.Run("tenant configured column is masked", func(t *testing.T) {
		masker := NewPIIMasker([]string{"custom_sensitive"})
		columns := []string{"custom_sensitive", "OrderId"}
		rows := []map[string]any{
			{"custom_sensitive": "secret data", "OrderId": 42},
		}

		masked, maskedCols := masker.MaskResults(rows, columns)

		if masked[0]["OrderId"] != 42 {
			t.Errorf("OrderId should not change, got %v", masked[0]["OrderId"])
		}
		if masked[0]["custom_sensitive"] == "secret data" {
			t.Errorf("Tenant-configured column should be masked, got %v", masked[0]["custom_sensitive"])
		}
		if len(maskedCols) != 1 || maskedCols[0] != "custom_sensitive" {
			t.Errorf("Expected masked columns [custom_sensitive], got %v", maskedCols)
		}
	})

	t.Run("multiple rows all masked consistently", func(t *testing.T) {
		masker := NewPIIMasker(nil)
		columns := []string{"email", "Status"}
		rows := []map[string]any{
			{"email": "ana@test.com", "Status": "Active"},
			{"email": "bob@test.com", "Status": "Inactive"},
			{"email": nil, "Status": "Pending"},
		}

		masked, _ := masker.MaskResults(rows, columns)

		if masked[0]["email"] != "a***@t***.com" {
			t.Errorf("Row 0 email masking incorrect, got %v", masked[0]["email"])
		}
		if masked[1]["email"] != "b***@t***.com" {
			t.Errorf("Row 1 email masking incorrect, got %v", masked[1]["email"])
		}
		if masked[2]["email"] != nil {
			t.Errorf("Row 2 nil email should stay nil, got %v", masked[2]["email"])
		}
		for i := 0; i < 3; i++ {
			if masked[i]["Status"] != rows[i]["Status"] {
				t.Errorf("Row %d Status should not change", i)
			}
		}
	})

	t.Run("does not mutate original rows", func(t *testing.T) {
		masker := NewPIIMasker(nil)
		columns := []string{"email"}
		originalEmail := "test@example.com"
		rows := []map[string]any{
			{"email": originalEmail},
		}

		masker.MaskResults(rows, columns)

		if rows[0]["email"] != originalEmail {
			t.Errorf("Original row was mutated: got %v, want %v", rows[0]["email"], originalEmail)
		}
	})
}

func TestNewPIIMasker(t *testing.T) {
	t.Run("nil tenant columns creates empty map", func(t *testing.T) {
		masker := NewPIIMasker(nil)
		if masker.configuredColumns == nil {
			t.Error("configuredColumns should be initialized, not nil")
		}
		if len(masker.configuredColumns) != 0 {
			t.Errorf("Expected 0 configured columns, got %d", len(masker.configuredColumns))
		}
	})

	t.Run("stores tenant columns in lowercase", func(t *testing.T) {
		masker := NewPIIMasker([]string{"MyColumn", "OTHER"})
		if !masker.configuredColumns["mycolumn"] {
			t.Error("Expected 'mycolumn' in configured columns")
		}
		if !masker.configuredColumns["other"] {
			t.Error("Expected 'other' in configured columns")
		}
	})
}
