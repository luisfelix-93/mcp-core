package pgmonitor

import (
	"fmt"
	"strings"
	"time"
)

// FormatJSON returns the check results as a structured JSON-friendly map.
func FormatJSON(results []CheckResult, alias string) map[string]any {
	checksOutput := make([]map[string]any, 0, len(results))
	totalChecks := len(results)
	okCount := 0
	warnCount := 0
	errCount := 0
	unavailCount := 0

	for _, r := range results {
		entry := map[string]any{
			"key":         r.Key,
			"name":        r.Name,
			"description": r.Description,
			"status":      r.Status,
			"duration_ms": r.DurationMs,
		}

		switch r.Status {
		case "ok":
			okCount++
			entry["row_count"] = r.RowCount
			entry["columns"] = r.Columns
			entry["rows"] = r.Rows
		case "warning":
			warnCount++
			entry["message"] = r.Message
			entry["row_count"] = r.RowCount
			entry["columns"] = r.Columns
			entry["rows"] = r.Rows
		case "error":
			errCount++
			entry["message"] = r.Message
		case "unavailable":
			unavailCount++
			entry["message"] = r.Message
		}

		checksOutput = append(checksOutput, entry)
	}

	return map[string]any{
		"database_alias": alias,
		"timestamp":      time.Now().UTC().Format(time.RFC3339),
		"summary": map[string]any{
			"total_checks": totalChecks,
			"ok":           okCount,
			"warnings":     warnCount,
			"errors":       errCount,
			"unavailable":  unavailCount,
		},
		"checks": checksOutput,
	}
}

// FormatMarkdown returns the check results as a human-readable Markdown report.
func FormatMarkdown(results []CheckResult, alias string) string {
	var b strings.Builder

	b.WriteString(fmt.Sprintf("# 🐘 PostgreSQL Health Report — `%s`\n\n", alias))
	b.WriteString(fmt.Sprintf("> Gerado em: %s\n\n", time.Now().UTC().Format("2006-01-02 15:04:05 UTC")))

	// Summary
	ok, warn, err, unavail := 0, 0, 0, 0
	for _, r := range results {
		switch r.Status {
		case "ok":
			ok++
		case "warning":
			warn++
		case "error":
			err++
		case "unavailable":
			unavail++
		}
	}

	b.WriteString("## 📊 Resumo\n\n")
	b.WriteString(fmt.Sprintf("| Status | Count |\n|--------|-------|\n"))
	b.WriteString(fmt.Sprintf("| 🟢 OK | %d |\n", ok))
	if warn > 0 {
		b.WriteString(fmt.Sprintf("| 🟡 Warnings | %d |\n", warn))
	}
	if err > 0 {
		b.WriteString(fmt.Sprintf("| 🔴 Errors | %d |\n", err))
	}
	if unavail > 0 {
		b.WriteString(fmt.Sprintf("| ⚪ Indisponíveis | %d |\n", unavail))
	}
	b.WriteString("\n---\n\n")

	// Individual check results
	for _, r := range results {
		icon := statusIcon(r.Status)
		b.WriteString(fmt.Sprintf("## %s %s\n\n", icon, r.Name))
		b.WriteString(fmt.Sprintf("_%s_\n\n", r.Description))

		switch r.Status {
		case "unavailable":
			b.WriteString(fmt.Sprintf("> ⚠️ %s\n\n", r.Message))
		case "error":
			b.WriteString(fmt.Sprintf("> 🔴 %s\n\n", r.Message))
		case "ok", "warning":
			if r.RowCount == 0 {
				b.WriteString("_Nenhum resultado encontrado._\n\n")
			} else {
				writeMarkdownTable(&b, r.Columns, r.Rows)
				b.WriteString("\n")
			}
			if r.Message != "" {
				b.WriteString(fmt.Sprintf("> ⚠️ %s\n\n", r.Message))
			}
		}

		if r.DurationMs > 0 {
			b.WriteString(fmt.Sprintf("> ⏱ %dms\n\n", r.DurationMs))
		}

		b.WriteString("---\n\n")
	}

	return b.String()
}

// writeMarkdownTable writes a result set as a markdown table.
func writeMarkdownTable(b *strings.Builder, columns []string, rows []map[string]any) {
	if len(columns) == 0 || len(rows) == 0 {
		return
	}

	// Header
	b.WriteString("|")
	for _, col := range columns {
		b.WriteString(fmt.Sprintf(" %s |", col))
	}
	b.WriteString("\n|")
	for range columns {
		b.WriteString("--------|")
	}
	b.WriteString("\n")

	// Rows
	for _, row := range rows {
		b.WriteString("|")
		for _, col := range columns {
			val := row[col]
			b.WriteString(fmt.Sprintf(" %s |", formatValue(val)))
		}
		b.WriteString("\n")
	}
}

// formatValue formats a value for markdown display.
func formatValue(val any) string {
	if val == nil {
		return "NULL"
	}
	switch v := val.(type) {
	case time.Time:
		if v.IsZero() {
			return "never"
		}
		return v.Format("2006-01-02 15:04")
	case float64:
		if v == float64(int64(v)) {
			return fmt.Sprintf("%.0f", v)
		}
		return fmt.Sprintf("%.2f", v)
	case int64:
		return fmt.Sprintf("%d", v)
	default:
		return fmt.Sprintf("%v", v)
	}
}

// statusIcon returns the emoji for a check status.
func statusIcon(status string) string {
	switch status {
	case "ok":
		return "🟢"
	case "warning":
		return "🟡"
	case "error":
		return "🔴"
	case "unavailable":
		return "⚪"
	default:
		return "❓"
	}
}
