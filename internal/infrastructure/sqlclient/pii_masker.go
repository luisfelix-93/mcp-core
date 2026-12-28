package sqlclient

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// builtinPIIPatterns are column name substrings that indicate PII fields.
// Matching is case-insensitive substring-based. Principle: when in doubt, mask.
var builtinPIIPatterns = []string{
	// Brazilian documents
	"cpf", "cnpj", "rg", "pis", "titulo_eleitor",
	// Names
	"nome", "name", "first_name", "last_name", "sobrenome",
	"nome_completo", "full_name", "razao_social",
	// Contact
	"email", "e_mail", "telefone", "phone", "celular",
	"mobile", "fone", "tel",
	// Address
	"endereco", "address", "logradouro", "cep", "zip_code",
	"complemento", "bairro", "numero",
	// Financial
	"conta", "account", "agencia", "cartao", "card_number",
	// Auth
	"senha", "password", "token", "secret", "hash",
	// Dates that could be PII
	"data_nascimento", "birth_date", "date_of_birth",
}

var (
	cpfRegex   = regexp.MustCompile(`^\d{3}\.\d{3}\.\d{3}-\d{2}$`)
	cnpjRegex  = regexp.MustCompile(`^\d{2}\.\d{3}\.\d{3}/\d{4}-\d{2}$`)
	emailRegex = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	phoneRegex = regexp.MustCompile(`^[\(\+]?\d[\d\s\(\)\-\.]{8,}\d$`)
)

// PIIMasker handles LGPD-compliant data masking for query results.
type PIIMasker struct {
	// configuredColumns are tenant-specific PII column names from auth-api
	configuredColumns map[string]bool
}

// NewPIIMasker creates a masker with tenant-configured PII columns
// combined with built-in heuristic column names.
func NewPIIMasker(tenantPIIColumns []string) *PIIMasker {
	configured := make(map[string]bool, len(tenantPIIColumns))
	for _, col := range tenantPIIColumns {
		configured[strings.ToLower(col)] = true
	}
	return &PIIMasker{configuredColumns: configured}
}

// IsPIIColumn checks if a column name is considered PII
// either by heuristic substring match or tenant configuration.
func (m *PIIMasker) IsPIIColumn(columnName string) bool {
	lower := strings.ToLower(columnName)

	if m.configuredColumns[lower] {
		return true
	}

	for _, pattern := range builtinPIIPatterns {
		if strings.Contains(lower, pattern) {
			return true
		}
	}

	return false
}

// MaskResults masks PII values in query results before returning to LLM.
// Returns the masked rows and a deduplicated list of column names that were masked.
func (m *PIIMasker) MaskResults(rows []map[string]any, columns []string) ([]map[string]any, []string) {
	if len(rows) == 0 {
		return rows, nil
	}

	piiColumns := make(map[string]bool)
	for _, col := range columns {
		if m.IsPIIColumn(col) {
			piiColumns[col] = true
		}
	}

	if len(piiColumns) == 0 {
		return rows, nil
	}

	masked := make([]map[string]any, len(rows))
	for i, row := range rows {
		newRow := make(map[string]any, len(row))
		for k, v := range row {
			if piiColumns[k] {
				newRow[k] = maskValue(v)
			} else {
				newRow[k] = v
			}
		}
		masked[i] = newRow
	}

	maskedList := make([]string, 0, len(piiColumns))
	for col := range piiColumns {
		maskedList = append(maskedList, col)
	}

	return masked, maskedList
}

// maskValue applies the appropriate masking based on value content.
func maskValue(value any) any {
	if value == nil {
		return nil
	}

	str := fmt.Sprintf("%v", value)
	if str == "" {
		return ""
	}

	switch {
	case cpfRegex.MatchString(str):
		return maskCPF(str)
	case cnpjRegex.MatchString(str):
		return maskCNPJ(str)
	case emailRegex.MatchString(str):
		return maskEmail(str)
	case phoneRegex.MatchString(str):
		return maskPhone(str)
	default:
		return maskGeneric(str)
	}
}

// maskCPF masks a CPF value preserving middle 3 digits: 123.456.789-00 → ***.456.***-**
func maskCPF(cpf string) string {
	// Format: ###.###.###-##
	if len(cpf) != 14 {
		return maskGeneric(cpf)
	}
	return "***." + cpf[4:7] + ".***-**"
}

// maskCNPJ masks a CNPJ value preserving middle 3 digits: 12.345.678/0001-90 → **.345.***/****-**
func maskCNPJ(cnpj string) string {
	// Format: ##.###.###/####-##
	if len(cnpj) != 18 {
		return maskGeneric(cnpj)
	}
	return "**." + cnpj[3:6] + ".***" + "/****-**"
}

// maskEmail masks an email: joao@empresa.com → j***@e***.com
func maskEmail(email string) string {
	parts := strings.SplitN(email, "@", 2)
	if len(parts) != 2 {
		return maskGeneric(email)
	}

	local := parts[0]
	domainPart := parts[1]

	maskedLocal := firstRune(local) + "***"

	dotIdx := strings.Index(domainPart, ".")
	if dotIdx <= 0 {
		return maskedLocal + "@" + maskGeneric(domainPart)
	}

	domainName := domainPart[:dotIdx]
	tld := domainPart[dotIdx:] // includes the dot

	maskedDomain := firstRune(domainName) + "***" + tld

	return maskedLocal + "@" + maskedDomain
}

// maskPhone masks a phone preserving area code and last 2 digits.
// Input examples: (11) 98765-4321, +5511987654321, 11987654321
func maskPhone(phone string) string {
	digits := extractDigits(phone)
	n := len(digits)

	if n < 10 {
		return maskGeneric(phone)
	}

	// Preserve first 2 digits (area code) and last 2 digits
	return digits[:2] + strings.Repeat("*", n-4) + digits[n-2:]
}

// maskGeneric applies a generic mask: first char + *** for single words,
// preserves word structure for multi-word values.
func maskGeneric(s string) string {
	words := strings.Fields(s)

	if len(words) <= 1 {
		first := firstRune(s)
		return first + "***"
	}

	masked := make([]string, len(words))
	for i, word := range words {
		masked[i] = firstRune(word) + "***"
	}
	return strings.Join(masked, " ")
}

// firstRune returns the first UTF-8 rune of s as a string, or empty if s is empty.
func firstRune(s string) string {
	if s == "" {
		return ""
	}
	r, _ := utf8.DecodeRuneInString(s)
	return string(r)
}

// extractDigits returns only the digit characters from s.
func extractDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
