package logging

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

func logLines(output string) []string {
	return strings.Split(strings.TrimSuffix(output, "\n"), "\n")
}

func TestLogTruncatesAndSanitizesAttributes(t *testing.T) {
	var buf bytes.Buffer
	logger := newLogger(slog.LevelInfo, &buf)
	longPath := strings.Repeat("a", maxLogAttributeLength+20)
	logger.Info("served", "path", "/media/evil\ninjected\rline", "long", longPath)

	lines := logLines(buf.String())
	if len(lines) != 3 {
		t.Fatalf("expected message and two indented attributes, got %d: %q", len(lines), buf.String())
	}
	if lines[0] != "served" {
		t.Errorf("message = %q", lines[0])
	}
	if lines[1] != "    path=/media/evil injected line" {
		t.Errorf("path line = %q", lines[1])
	}
	long := strings.TrimPrefix(lines[2], "    long=")
	if len(long) > maxLogAttributeLength+len("...(truncated)") {
		t.Errorf("long value was not truncated: len=%d", len(long))
	}
	if !strings.HasSuffix(long, "...(truncated)") {
		t.Errorf("long value missing truncation suffix: %q", long[len(long)-20:])
	}
}

func TestLogRedactsSensitiveKeys(t *testing.T) {
	var buf bytes.Buffer
	logger := newLogger(slog.LevelWarn, &buf)
	logger.Warn("download", "url", "https://example.test/video?token=abc", "password", "hunter2", "api_key", "key123")

	output := buf.String()
	for _, line := range []string{"    password=[redacted]", "    api_key=[redacted]"} {
		if !strings.Contains(output, line) {
			t.Errorf("missing %q in %q", line, output)
		}
	}
	if !strings.Contains(output, "    url=https://example.test/video?token=abc") {
		t.Error("non-sensitive url should remain available")
	}
}

func TestLogRespectsLevel(t *testing.T) {
	var buf bytes.Buffer
	logger := newLogger(slog.LevelWarn, &buf)
	logger.Info("hidden")
	if buf.Len() != 0 {
		t.Fatalf("info should be hidden at warn level: %q", buf.String())
	}
	logger.Warn("shown")
	if !strings.Contains(buf.String(), "shown\n") {
		t.Fatalf("warn was not emitted: %q", buf.String())
	}
}

func TestAuditWritesSanitizedOutputRegardlessOfNormalLevel(t *testing.T) {
	var buf bytes.Buffer
	previous := auditLogger
	auditLogger = newLogger(slog.LevelInfo, &buf)
	t.Cleanup(func() { auditLogger = previous })

	Audit(context.Background(), "media_delete", "path", "ok\nforged", "token", "secret-value")

	output := buf.String()
	if !strings.Contains(output, "audit\n") || !strings.Contains(output, "    event=media_delete") {
		t.Errorf("audit output = %q", output)
	}
	if !strings.Contains(output, "    path=ok forged") {
		t.Errorf("path was not sanitized: %q", output)
	}
	if !strings.Contains(output, "    token=[redacted]") {
		t.Errorf("token was not redacted: %q", output)
	}
}
