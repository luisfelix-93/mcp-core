package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/logreader"
	"path/filepath"
	"regexp"
	"strings"
)

// allowedPathChars valida que o path contém apenas caracteres seguros (suporta Windows e Unix)
var allowedPathChars = regexp.MustCompile(`^[a-zA-Z0-9/\\_\-.*:]+$`)

type LogAnalyzerTool struct {
	parser        *logreader.LogParser
	authenticator domain.Authenticator
}

func NewLogAnalyzerTool(parser *logreader.LogParser, auth domain.Authenticator) *LogAnalyzerTool {
	return &LogAnalyzerTool{
		parser:        parser,
		authenticator: auth,
	}
}

func (t *LogAnalyzerTool) Name() string {
	return "analyze_log_file"
}

func (t *LogAnalyzerTool) Description() string {
	return "Analisa um arquivo de log .txt (local ou remoto via SSH) extraindo erros, avisos e stacktraces."
}

func (t *LogAnalyzerTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"log_path": map[string]any{
				"type":        "string",
				"description": "Caminho do arquivo (opcional se configurado no tenant, tente omitir se não souber)",
			},
			"max_lines": map[string]any{
				"type":        "integer",
				"description": "Quantidade máxima de linhas a ler (padrão 1000)",
			},
			"tail_mode": map[string]any{
				"type":        "boolean",
				"description": "Se true, lê as últimas linhas. Se false, lê do início (padrão true)",
			},
			"filter_level": map[string]any{
				"type":        "string",
				"description": "Filtro de nível opcional (ex: ERROR, WARN, INFO)",
			},
		},
	}
}

// validatePath protege contra shell injection e path traversal no caminho do log
func validatePath(path string) error {
	if strings.Contains(path, "..") {
		return fmt.Errorf("path não pode conter '..' (path traversal bloqueado)")
	}
	if !allowedPathChars.MatchString(path) {
		return fmt.Errorf("path contém caracteres inválidos ou potencialmente perigosos")
	}
	if ext := filepath.Ext(strings.TrimRight(path, "*")); ext != "" && ext != ".txt" && ext != ".log" {
		return fmt.Errorf("apenas arquivos .txt ou .log são suportados (recebido: %s)", ext)
	}
	return nil
}

// validateFilterLevel rejeita tentativas de injection via filter_level
func validateFilterLevel(level string) error {
	if level == "" {
		return nil
	}
	safe := regexp.MustCompile(`^[a-zA-Z]+$`)
	if !safe.MatchString(level) {
		return fmt.Errorf("filter_level contém caracteres inválidos: %q", level)
	}
	return nil
}

// buildReader retorna o LogReader adequado com base no config do Auth
func buildReader(configJSON string) (logreader.LogReader, string, error) {
	if configJSON == "" {
		return logreader.NewLocalLogReader(), "", nil
	}

	var config map[string]any
	if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
		return nil, "", fmt.Errorf("falha ao parsear config do tenant: %w", err)
	}

	kind, _ := config["kind"].(string)
	logPath, _ := config["log_path"].(string)

	if kind == "ssh" {
		host, _ := config["host"].(string)
		user, _ := config["user"].(string)
		privateKey, _ := config["private_key"].(string)

		if host == "" || user == "" || privateKey == "" {
			return nil, logPath, fmt.Errorf("config SSH incompleto: host, user e private_key são obrigatórios")
		}

		sshReader := logreader.NewSSHLogReader(logreader.SSHConfig{
			Host:       host,
			User:       user,
			PrivateKey: privateKey,
		})
		return sshReader, logPath, nil
	}

	// Sem kind ou kind "local"
	return logreader.NewLocalLogReader(), logPath, nil
}

func (t *LogAnalyzerTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	var configJSON string

	apiKey, ok := ctx.Value(domain.ApiKeyContextKey).(string)
	if ok && apiKey != "" {
		valid, cfg, err := t.authenticator.AuthorizeToolExecution(ctx, apiKey, t.Name(), 1.0)
		if err != nil || !valid {
			return "", fmt.Errorf("autorização negada para %s: %v", t.Name(), err)
		}
		configJSON = cfg
	}

	reader, tenantLogPath, err := buildReader(configJSON)
	if err != nil {
		return "", err
	}

	// Resolve o log_path: prioridade ao tenant config, fallback ao argumento da IA
	logPath, _ := args["log_path"].(string)
	if tenantLogPath != "" {
		logPath = tenantLogPath // Tenant config sobrescreve (segurança > conveniência)
	}

	if logPath == "" {
		return "", fmt.Errorf("log_path é obrigatório e não foi configurado no tenant nem passado como argumento")
	}

	// TASK-6.2: Sanitizar inputs antes de qualquer uso em comandos shell
	if err := validatePath(logPath); err != nil {
		return "", fmt.Errorf("path inválido: %w", err)
	}

	filterLevel, _ := args["filter_level"].(string)
	if err := validateFilterLevel(filterLevel); err != nil {
		return "", fmt.Errorf("filter_level inválido: %w", err)
	}

	maxLines := 1000
	if val, ok := args["max_lines"].(float64); ok && val > 0 {
		maxLines = int(val)
	}

	tailMode := true
	if val, ok := args["tail_mode"].(bool); ok {
		tailMode = val
	}

	opts := logreader.ReadOptions{
		MaxLines:    maxLines,
		TailMode:    tailMode,
		FilterLevel: filterLevel,
	}

	content, err := reader.Read(ctx, logPath, opts)
	if err != nil {
		return "", fmt.Errorf("erro lendo arquivo: %v", err)
	}

	summary := t.parser.Parse(content)

	output := fmt.Sprintf("📊 SUMÁRIO DO LOG: %s\n──────────────────────────────────────────\n", logPath)
	output += fmt.Sprintf("Total de linhas computadas (buffer reader): %d\n", summary.TotalLines)
	output += fmt.Sprintf("Tamanho do arquivo: %d bytes\n", content.FileSizeBytes)
	output += fmt.Sprintf("Linhas extraídas nesta análise: %d\n", content.ReadLines)

	if summary.TimeRange != "" {
		output += fmt.Sprintf("Período lido: %s\n", summary.TimeRange)
	}
	output += fmt.Sprintf("Erros: %d | Warnings: %d | Info: %d\n\n", summary.ErrorCount, summary.WarnCount, summary.InfoCount)

	if len(summary.Stacktraces) > 0 {
		output += fmt.Sprintf("🔴 STACKTRACES DETECTADOS (%d):\n─────────────────────────────\n", len(summary.Stacktraces))
		for i, st := range summary.Stacktraces {
			output += fmt.Sprintf("%d. L%d: %s\n", i+1, st.LineNumber, st.ErrorMessage)
			for j, sl := range st.Lines {
				if j >= 10 {
					output += "   [...]\n"
					break
				}
				output += "   " + sl + "\n"
			}
			output += "\n"
		}
	}

	if len(summary.LastErrors) > 0 {
		output += "⚠️ ÚLTIMOS ERROS BRUTOS:\n────────────────────\n"
		for _, e := range summary.LastErrors {
			output += e + "\n"
		}
		output += "\n"
	}

	output += "📄 CONTEÚDO BRUTO (Amostra do final lido):\n────────────────────────────────────────────────\n"
	startPrint := len(content.Lines) - 50
	if startPrint < 0 {
		startPrint = 0
	}
	for i := startPrint; i < len(content.Lines); i++ {
		output += content.Lines[i] + "\n"
	}

	return output, nil
}
