package masker

import (
	"encoding/json"
	"strings"
)

// sensitiveKeys são chaves cujos valores devem ser mascarados nos logs de auditoria
var sensitiveKeys = []string{
	"password", "senha", "secret", "token",
	"api_key", "apikey", "api-key",
	"private_key", "privatekey", "private-key",
	"access_token", "refresh_token",
	"authorization", "auth",
	"credential", "credentials",
}

const maskedValue = "[MASKED]"
const maxContentLength = 2000

// MaskSensitiveFields recebe um JSON serializado (string) e retorna uma versão
// com valores de chaves sensíveis substituídos por [MASKED].
func MaskSensitiveFields(input string) string {
	if input == "" {
		return ""
	}

	var data map[string]any
	if err := json.Unmarshal([]byte(input), &data); err != nil {
		// Se não é JSON válido, retorna o valor truncado sem mascaramento
		return truncate(input, maxContentLength)
	}

	masked := maskMap(data)
	result, err := json.Marshal(masked)
	if err != nil {
		return truncate(input, maxContentLength)
	}

	return truncate(string(result), maxContentLength)
}

// MaskArguments recebe um map de argumentos e retorna uma string JSON mascarada
func MaskArguments(args map[string]any) string {
	if args == nil || len(args) == 0 {
		return ""
	}

	masked := maskMap(args)
	result, err := json.Marshal(masked)
	if err != nil {
		return "{}"
	}

	return truncate(string(result), maxContentLength)
}

// TruncateContent trunca o conteúdo de resposta a um tamanho máximo
func TruncateContent(content string) string {
	return truncate(content, maxContentLength)
}

func maskMap(data map[string]any) map[string]any {
	result := make(map[string]any, len(data))

	for key, value := range data {
		if isSensitiveKey(key) {
			result[key] = maskedValue
			continue
		}

		switch v := value.(type) {
		case map[string]any:
			result[key] = maskMap(v)
		case []any:
			result[key] = maskSlice(v)
		default:
			result[key] = value
		}
	}

	return result
}

func maskSlice(data []any) []any {
	result := make([]any, len(data))
	for i, item := range data {
		switch v := item.(type) {
		case map[string]any:
			result[i] = maskMap(v)
		default:
			result[i] = item
		}
	}
	return result
}

func isSensitiveKey(key string) bool {
	lower := strings.ToLower(key)
	for _, sensitive := range sensitiveKeys {
		if lower == sensitive || strings.Contains(lower, sensitive) {
			return true
		}
	}
	return false
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "...[truncated]"
}
