package localauth

import (
	"context"
	"log/slog"
	"unicode/utf8"

	"mcp-core/internal/domain"
)

const (
	auditLogMessage     = "mcp_audit"
	maxResponseLogBytes = 2048
	truncatedSuffix     = "...(truncated)"
)

var _ domain.AuditLogger = (*LocalAuditLogger)(nil)

// LocalAuditLogger implements domain.AuditLogger by writing structured entries via log/slog.
type LocalAuditLogger struct {
	logger *slog.Logger
}

// NewLocalAuditLogger returns a LocalAuditLogger using logger, or slog.Default() when nil.
func NewLocalAuditLogger(logger *slog.Logger) *LocalAuditLogger {
	if logger == nil {
		logger = slog.Default()
	}
	return &LocalAuditLogger{logger: logger}
}

// LogAsync writes an audit entry synchronously via slog without spawning background goroutines.
// It is panic-safe and safe to call on a nil receiver.
func (l *LocalAuditLogger) LogAsync(entry domain.AuditLogEntry) {
	defer func() {
		_ = recover()
	}()

	if l == nil {
		return
	}

	logger := l.logger
	if logger == nil {
		logger = slog.Default()
	}

	level := slog.LevelInfo
	if entry.Status == "error" {
		level = slog.LevelWarn
	}

	ctx := context.Background()
	if !logger.Enabled(ctx, level) {
		return
	}

	attrs := make([]slog.Attr, 0, 11)
	attrs = append(attrs,
		slog.String("tenant_id", entry.TenantID),
		slog.String("api_key_prefix", entry.ApiKeyPrefix),
		slog.String("session_id", entry.SessionID),
		slog.String("method", entry.Method),
		slog.String("tool_name", entry.ToolName),
		slog.String("status", entry.Status),
		slog.Int64("duration_ms", int64(entry.DurationMs)),
	)
	if entry.ErrorMessage != "" {
		attrs = append(attrs, slog.String("error_message", entry.ErrorMessage))
	}
	if entry.InputArguments != "" {
		attrs = append(attrs, slog.String("input_arguments", entry.InputArguments))
	}
	attrs = append(attrs,
		slog.Int("response_length", len(entry.ResponseContent)),
		slog.String("response_content", truncateUTF8(entry.ResponseContent, maxResponseLogBytes)),
	)

	logger.LogAttrs(ctx, level, auditLogMessage, attrs...)
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + truncatedSuffix
}
