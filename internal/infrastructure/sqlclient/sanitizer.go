package sqlclient

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Dialect represents a supported SQL database dialect.
type Dialect string

const (
	DialectSQLServer Dialect = "sqlserver"
	DialectPostgres  Dialect = "postgres"
	DialectMySQL     Dialect = "mysql"
)

// SanitizeResult contains the sanitized query and metadata.
type SanitizeResult struct {
	Query       string   `json:"query"`
	WasModified bool     `json:"was_modified"`
	Warnings    []string `json:"warnings"`
}

const (
	defaultMaxRows  = 100
	absoluteMaxRows = 500
)

var (
	blockedStatements = []string{
		"UPDATE", "DELETE", "INSERT", "DROP", "ALTER",
		"EXEC", "EXECUTE", "TRUNCATE", "MERGE", "CREATE",
		"GRANT", "REVOKE",
	}

	dangerousKeywordsSQLServer = []string{
		"XP_", "SP_", "OPENROWSET", "OPENDATASOURCE",
		"INTO", "WAITFOR", "BULK", "BACKUP", "RESTORE",
	}

	dangerousKeywordsPostgres = []string{
		"PG_SLEEP", "PG_TERMINATE_BACKEND", "PG_CANCEL_BACKEND",
		"COPY", "INTO", "DO", "LISTEN", "NOTIFY", "VACUUM", "ANALYZE", "CALL",
	}

	dangerousKeywordsMySQL = []string{
		"SLEEP", "BENCHMARK", "INTO OUTFILE", "INTO DUMPFILE",
		"LOAD_FILE", "DO", "CALL",
	}

	// Matches table references after FROM / JOIN keywords.
	// Captures optional schema + table name with quotes, backticks or brackets.
	tableRefRe = regexp.MustCompile(
		"(?i)\\b(?:FROM|JOIN)\\s+([\\[`\"]?\\w+[\\]`\"]?\\.?[\\[`\"]?\\w+[\\]`\"]?)",
	)

	// Detects existing TOP clause right after SELECT (SQL Server).
	topRe = regexp.MustCompile(`(?i)\bSELECT\s+(DISTINCT\s+)?TOP\s+\d+`)

	// Detects existing LIMIT clause near the end of query (Postgres / MySQL).
	limitRe = regexp.MustCompile(`(?i)\bLIMIT\s+(\d+)`)

	// Detects existing NOLOCK hint for a given table (SQL Server).
	nolockAfterTableRe = regexp.MustCompile(
		`(?i)\bWITH\s*\(\s*NOLOCK\s*\)`,
	)

	// Detects existing OPTION (MAXDOP ...) at the end (SQL Server).
	maxdopRe = regexp.MustCompile(`(?i)\bOPTION\s*\(.*MAXDOP\b`)

	// Regex to inject NOLOCK after each table reference (FROM / JOIN ... alias?).
	tableWithAliasRe = regexp.MustCompile(
		`(?i)\b(FROM|JOIN)\s+(\[?\w+\]?\.?\[?\w+\]?)(\s+(?:AS\s+)?(\w+))?(?:\s+WITH\s*\(\s*NOLOCK\s*\))?`,
	)

	multiSpaceRe = regexp.MustCompile(`\s+`)

	// CTE name extractor: WITH name AS (...)
	cteNameRe = regexp.MustCompile(`(?i)\bWITH\s+(\w+)\s+AS\s*\(`)
)

// Sanitize validates a SQL query for SQL Server (backward compatibility).
func Sanitize(rawSQL string, maxRows int, allowedTables []string) (*SanitizeResult, error) {
	return SanitizeWithDialect(rawSQL, maxRows, allowedTables, DialectSQLServer)
}

// SanitizeWithDialect validates a SQL query and injects production guardrails according to dialect.
func SanitizeWithDialect(rawSQL string, maxRows int, allowedTables []string, dialect Dialect) (*SanitizeResult, error) {
	// Step 1: trim + normalize whitespace
	query := strings.TrimSpace(rawSQL)
	query = multiSpaceRe.ReplaceAllString(query, " ")

	if query == "" {
		return nil, fmt.Errorf("consulta SQL vazia: forneça uma consulta SELECT válida")
	}

	upper := strings.ToUpper(query)

	// Step 2: statement whitelist
	if err := validateStatementType(upper); err != nil {
		return nil, err
	}

	// Step 3: multi-statement block
	if strings.Contains(query, ";") {
		// Allow trailing semicolon if it's at the very end
		trimmed := strings.TrimSpace(strings.TrimRight(query, ";"))
		if strings.Contains(trimmed, ";") {
			return nil, fmt.Errorf(
				"consulta com múltiplas instruções não é permitida: o caractere ';' foi detectado. Envie apenas uma instrução SELECT por vez",
			)
		}
		query = trimmed
		upper = strings.ToUpper(query)
	}

	// Step 4: dangerous keywords per dialect
	if err := checkDangerousKeywords(upper, dialect); err != nil {
		return nil, err
	}

	// Step 5: table whitelist validation
	if err := validateTables(query, allowedTables, dialect); err != nil {
		return nil, err
	}

	// --- mutation phase ---
	warnings := make([]string, 0)
	modified := false

	if maxRows <= 0 {
		maxRows = defaultMaxRows
	}
	if maxRows > absoluteMaxRows {
		maxRows = absoluteMaxRows
	}

	switch dialect {
	case DialectPostgres, DialectMySQL:
		// Inject LIMIT clause for Postgres and MySQL
		var limitModified bool
		var limitWarning string
		query, limitModified, limitWarning = injectLimit(query, maxRows)
		if limitModified {
			modified = true
		}
		if limitWarning != "" {
			warnings = append(warnings, limitWarning)
		}

	default: // DialectSQLServer
		// Step 6: TOP N injection
		var topModified bool
		var topWarning string
		query, topModified, topWarning = injectTop(query, maxRows)
		if topModified {
			modified = true
		}
		if topWarning != "" {
			warnings = append(warnings, topWarning)
		}

		// Step 7: NOLOCK hint
		var nolockModified bool
		var nolockWarnings []string
		query, nolockModified, nolockWarnings = injectNolock(query)
		if nolockModified {
			modified = true
		}
		warnings = append(warnings, nolockWarnings...)

		// Step 8: OPTION (MAXDOP 1)
		var maxdopModified bool
		query, maxdopModified = injectMaxdop(query)
		if maxdopModified {
			modified = true
			warnings = append(warnings, "OPTION (MAXDOP 1) adicionado para limitar paralelismo")
		}
	}

	return &SanitizeResult{
		Query:       query,
		WasModified: modified,
		Warnings:    warnings,
	}, nil
}

func validateStatementType(upper string) error {
	first := firstWord(upper)
	if first == "SELECT" || first == "WITH" {
		return nil
	}

	for _, blocked := range blockedStatements {
		if first == blocked {
			return fmt.Errorf(
				"instrução '%s' não é permitida: apenas consultas SELECT (ou WITH para CTEs) são aceitas. "+
					"Operações de escrita/alteração estão bloqueadas por segurança",
				blocked,
			)
		}
	}

	return fmt.Errorf(
		"instrução '%s' não é reconhecida: apenas consultas SELECT (ou WITH para CTEs) são aceitas",
		first,
	)
}

func checkDangerousKeywords(upper string, dialect Dialect) error {
	var keywords []string
	switch dialect {
	case DialectPostgres:
		keywords = dangerousKeywordsPostgres
	case DialectMySQL:
		keywords = dangerousKeywordsMySQL
	default:
		keywords = dangerousKeywordsSQLServer
	}

	for _, kw := range keywords {
		if containsWord(upper, kw) {
			return fmt.Errorf(
				"palavra-chave perigosa '%s' detectada na consulta: este comando pode ser usado para "+
					"acessar recursos do sistema, causar bloqueios ou efeitos colaterais, e foi bloqueado por segurança",
				kw,
			)
		}
	}
	return nil
}

func validateTables(query string, allowedTables []string, dialect Dialect) error {
	if len(allowedTables) == 0 {
		return nil
	}

	whitelist := make(map[string]bool, len(allowedTables))
	for _, t := range allowedTables {
		whitelist[strings.ToUpper(cleanQuotes(t))] = true
	}

	// Collect CTE names so we can exclude them from table validation.
	cteNames := make(map[string]bool)
	for _, match := range cteNameRe.FindAllStringSubmatch(query, -1) {
		cteNames[strings.ToUpper(cleanQuotes(match[1]))] = true
	}

	tables := extractTableNames(query)
	for _, table := range tables {
		upperTable := strings.ToUpper(table)

		// Skip CTE references — they are virtual, not real tables.
		if cteNames[upperTable] {
			continue
		}

		// Direct match in whitelist.
		if whitelist[upperTable] {
			continue
		}

		// Schema-fallback checks according to dialect.
		if !strings.Contains(upperTable, ".") {
			switch dialect {
			case DialectPostgres:
				if whitelist["PUBLIC."+upperTable] {
					continue
				}
			case DialectMySQL:
				// For MySQL, allow match if whitelist contains database.table or plain table
				matched := false
				for allowed := range whitelist {
					parts := strings.Split(allowed, ".")
					if len(parts) == 2 && parts[1] == upperTable {
						matched = true
						break
					}
				}
				if matched {
					continue
				}
			default: // SQL Server
				if whitelist["DBO."+upperTable] {
					continue
				}
			}
		}

		return fmt.Errorf(
			"tabela '%s' não está na lista de tabelas permitidas: verifique se o nome da tabela "+
				"está devidamente autorizado para consulta",
			table,
		)
	}
	return nil
}

func extractTableNames(query string) []string {
	matches := tableRefRe.FindAllStringSubmatch(query, -1)
	seen := make(map[string]bool)
	var tables []string

	for _, m := range matches {
		table := cleanQuotes(m[1])
		upper := strings.ToUpper(table)
		if !seen[upper] {
			seen[upper] = true
			tables = append(tables, table)
		}
	}
	return tables
}

func injectLimit(query string, maxRows int) (string, bool, string) {
	match := limitRe.FindStringSubmatch(query)
	if len(match) > 1 {
		currentLimit, err := strconv.Atoi(match[1])
		if err == nil {
			if currentLimit <= maxRows {
				return query, false, ""
			}
			// Current limit is larger than allowed maxRows - clamp it
			replaced := limitRe.ReplaceAllString(query, "LIMIT "+strconv.Itoa(maxRows))
			warning := fmt.Sprintf("LIMIT %d reduzido para %d para respeitar o teto máximo permitido", currentLimit, maxRows)
			return replaced, true, warning
		}
	}

	result := query + " LIMIT " + strconv.Itoa(maxRows)
	warning := fmt.Sprintf("LIMIT %d adicionado para limitar o número de linhas retornadas", maxRows)
	return result, true, warning
}

func injectTop(query string, maxRows int) (string, bool, string) {
	if topRe.MatchString(query) {
		return query, false, ""
	}

	if maxRows <= 0 {
		maxRows = defaultMaxRows
	}
	if maxRows > absoluteMaxRows {
		maxRows = absoluteMaxRows
	}

	// Find the first SELECT (not inside a CTE definition) and inject TOP.
	re := regexp.MustCompile(`(?i)\bSELECT(\s+DISTINCT)?`)
	injected := false
	result := re.ReplaceAllStringFunc(query, func(match string) string {
		if injected {
			return match
		}
		injected = true
		return match + " TOP " + strconv.Itoa(maxRows)
	})

	warning := fmt.Sprintf("TOP %d adicionado para limitar o número de linhas retornadas", maxRows)
	return result, true, warning
}

func injectNolock(query string) (string, bool, []string) {
	modified := false
	var warnings []string

	result := tableWithAliasRe.ReplaceAllStringFunc(query, func(match string) string {
		if nolockAfterTableRe.MatchString(match) {
			return match
		}

		sub := tableWithAliasRe.FindStringSubmatch(match)
		if sub == nil {
			return match
		}

		keyword := sub[1]  // FROM or JOIN
		table := sub[2]    // table name
		aliasPart := sub[3] // optional alias part (e.g., " o" or " AS o")
		
		if len(sub) > 4 && strings.ToUpper(strings.TrimSpace(sub[4])) == "WITH" {
			return match
		}

		if strings.HasPrefix(strings.TrimSpace(table), "(") {
			return match
		}

		modified = true
		warnings = append(warnings, fmt.Sprintf("WITH (NOLOCK) adicionado para tabela %s", table))

		if strings.TrimSpace(aliasPart) != "" {
			return keyword + " " + table + " WITH (NOLOCK)" + aliasPart
		}
		return keyword + " " + table + " WITH (NOLOCK)"
	})

	return result, modified, warnings
}

func injectMaxdop(query string) (string, bool) {
	if maxdopRe.MatchString(query) {
		return query, false
	}
	return query + " OPTION (MAXDOP 1)", true
}

// --- helpers ---

func firstWord(s string) string {
	s = strings.TrimSpace(s)
	idx := strings.IndexByte(s, ' ')
	if idx == -1 {
		return s
	}
	return s[:idx]
}

func containsWord(upper, keyword string) bool {
	// For prefix-style keywords like XP_ and SP_, match as substring.
	if strings.HasSuffix(keyword, "_") {
		return strings.Contains(upper, keyword)
	}
	// For full keywords, use word-boundary matching.
	re := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(keyword) + `\b`)
	return re.MatchString(upper)
}

func cleanQuotes(s string) string {
	s = strings.ReplaceAll(s, "[", "")
	s = strings.ReplaceAll(s, "]", "")
	s = strings.ReplaceAll(s, "`", "")
	s = strings.ReplaceAll(s, "\"", "")
	return s
}
