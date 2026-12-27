// Package logging provides the process-wide structured logger used by all
// discoteca packages.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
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
	return &slogLogger{slog.New(newPlainHandler(level, w))}
}

type plainHandler struct {
	level  slog.Level
	out    io.Writer
	attrs  []slog.Attr
	groups []string
	mu     *sync.Mutex
}

func newPlainHandler(level slog.Level, w io.Writer) slog.Handler {
	return &plainHandler{
		level: level,
		out:   w,
		mu:    &sync.Mutex{},
	}
}

func (h *plainHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

func (h *plainHandler) Handle(_ context.Context, r slog.Record) error {
	var line strings.Builder
	line.WriteString(sanitizeString(r.Message))

	for _, attr := range h.attrs {
		appendPlainAttr(&line, attr, nil)
	}
	r.Attrs(func(attr slog.Attr) bool {
		appendPlainAttr(&line, attr, h.groups)
		return true
	})

	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := fmt.Fprintln(h.out, line.String())
	return err
}

func (h *plainHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}

	owned := make([]slog.Attr, 0, len(attrs))
	for _, attr := range attrs {
		owned = append(owned, wrapPlainAttr(attr, h.groups))
	}
	all := make([]slog.Attr, 0, len(h.attrs)+len(owned))
	all = append(all, h.attrs...)
	all = append(all, owned...)
	return &plainHandler{
		level:  h.level,
		out:    h.out,
		attrs:  all,
		groups: append([]string(nil), h.groups...),
		mu:     h.mu,
	}
}

func (h *plainHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	groups := append(append([]string(nil), h.groups...), name)
	return &plainHandler{
		level:  h.level,
		out:    h.out,
		attrs:  append([]slog.Attr(nil), h.attrs...),
		groups: groups,
		mu:     h.mu,
	}
}

func wrapPlainAttr(attr slog.Attr, groups []string) slog.Attr {
	for _, group := range slices.Backward(groups) {
		attr = slog.GroupAttrs(group, attr)
	}
	return attr
}

func appendPlainAttr(line *strings.Builder, attr slog.Attr, groups []string) {
	if attr.Equal(slog.Attr{}) {
		return
	}

	value := attr.Value.Resolve()
	if value.Kind() == slog.KindGroup {
		nextGroups := groups
		if attr.Key != "" {
			nextGroups = append(append([]string(nil), groups...), attr.Key)
		}
		for _, child := range value.Group() {
			appendPlainAttr(line, child, nextGroups)
		}
		return
	}

	attr.Value = value
	attr = sanitizeAttr(nil, attr)
	key := attr.Key
	if len(groups) > 0 {
		key = strings.Join(append(append([]string(nil), groups...), key), ".")
	}
	fmt.Fprintf(line, "\n    %s=%s", sanitizeString(key), plainValue(attr.Value))
}

func plainValue(value slog.Value) string {
	if value.Kind() == slog.KindString {
		return value.String()
	}
	return sanitizeString(fmt.Sprint(value.Any()))
}

// Audit records a security-relevant state change. Audit lines use the same
// sanitized hanging-indent format as the application log and are emitted even
// when the normal log level is Warn.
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
