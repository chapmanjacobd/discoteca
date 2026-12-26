// Package logging provides the process-wide structured logger used by all
// discoteca packages.
package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/chapmanjacobd/discoteca/internal/db"
)

const maxLogAttributeLength = 512

// Logger is the structured logging interface used throughout the application.
type Logger interface {
	Info(msg string, args ...any)
	InfoContext(ctx context.Context, msg string, args ...any)
	Debug(msg string, args ...any)
	Warn(msg string, args ...any)
	Error(msg string, args ...any)
	With(args ...any) Logger
}

// Log is the process-wide logger. It is replaced by [SetupLogging].
var Log Logger = newLogger(slog.LevelWarn, os.Stderr)

// auditLogger always records audit events regardless of the CLI verbosity.
var auditLogger Logger = newLogger(slog.LevelInfo, os.Stderr)

// SetupLogging configures the process-wide logger for the given verbosity.
func SetupLogging(verbosity int) {
	// Create handler with appropriate level
	var level slog.Level
	if verbosity >= 2 {
		level = slog.LevelDebug
		db.SetDebugMode(true)
	} else if verbosity == 1 {
		level = slog.LevelInfo
	} else {
		// Default to Warn (hides Info and Debug, shows Warn and Error)
		level = slog.LevelWarn
	}

	Log = newLogger(level, os.Stderr)
}

func newLogger(level slog.Level, w io.Writer) Logger {
	return &slogLogger{newSlogLogger(level, w)}
}

func newSlogLogger(level slog.Level, w io.Writer) *slog.Logger {
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: sanitizeAttr,
	})
	return slog.New(handler)
}

// Audit records a security-relevant state change. Audit lines use the same
// structured JSON format as the application log and are emitted even when the
// normal log level is Warn.
func Audit(ctx context.Context, event string, args ...any) {
	attrs := make([]any, 0, len(args)+2)
	attrs = append(attrs, "event", event)
	attrs = append(attrs, args...)
	auditLogger.InfoContext(ctx, "audit", attrs...)
}

func sanitizeAttr(_ []string, attr slog.Attr) slog.Attr {
	if isSensitiveKey(attr.Key) {
		return slog.String(attr.Key, "[redacted]")
	}

	switch attr.Value.Kind() {
	case slog.KindString:
		return slog.String(attr.Key, sanitizeString(attr.Value.String()))
	case slog.KindAny:
		if err, ok := attr.Value.Any().(error); ok {
			return slog.String(attr.Key, sanitizeString(err.Error()))
		}
	case slog.KindBool, slog.KindDuration, slog.KindFloat64, slog.KindInt64,
		slog.KindTime, slog.KindUint64, slog.KindGroup, slog.KindLogValuer:
	}
	return attr
}

func isSensitiveKey(key string) bool {
	normalized := strings.ToLower(strings.TrimSpace(key))
	normalized = strings.NewReplacer("-", "_", ".", "_").Replace(normalized)
	for _, marker := range []string{
		"password", "secret", "token", "authorization", "cookie",
		"api_key", "apikey", "credential",
	} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func sanitizeString(value string) string {
	var b strings.Builder
	b.Grow(min(len(value), maxLogAttributeLength))
	count := 0
	for _, r := range value {
		if count >= maxLogAttributeLength {
			break
		}
		if r == utf8.RuneError || unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			r = ' '
		}
		b.WriteRune(r)
		count++
	}
	if len(value) > maxLogAttributeLength {
		return b.String() + "...(truncated)"
	}
	return b.String()
}

// slogLogger wraps [slog.Logger] and implements Logger interface.
type slogLogger struct {
	*slog.Logger
}

func (l *slogLogger) Info(msg string, args ...any) {
	l.Logger.Info(msg, args...)
}

func (l *slogLogger) InfoContext(ctx context.Context, msg string, args ...any) {
	l.Logger.InfoContext(ctx, msg, args...)
}

func (l *slogLogger) Debug(msg string, args ...any) {
	l.Logger.Debug(msg, args...)
}

func (l *slogLogger) Warn(msg string, args ...any) {
	l.Logger.Warn(msg, args...)
}

func (l *slogLogger) Error(msg string, args ...any) {
	l.Logger.Error(msg, args...)
}

func (l *slogLogger) With(args ...any) Logger {
	return &slogLogger{l.Logger.With(args...)}
}
