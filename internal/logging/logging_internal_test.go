package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func decodeLogLine(t *testing.T, line string) map[string]any {
	t.Helper()
	var record map[string]any
	if err := json.Unmarshal([]byte(line), &record); err != nil {
		t.Fatalf("log line is not JSON: %v: %q", err, line)
	}
	return record
}

func TestStructuredLogTruncatesAndSanitizesAttributes(t *testing.T) {
	var buf bytes.Buffer
	logger := newLogger(slog.LevelInfo, &buf)
	longPath := strings.Repeat("a", maxLogAttributeLength+20)
	logger.Info("served", "path", "/media/evil\ninjected\rline", "long", longPath)

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected one JSON line, got %d: %q", len(lines), buf.String())
	}
	record := decodeLogLine(t, lines[0])
	if got := record["path"]; got != "/media/evil injected line" {
		t.Errorf("path = %q", got)
	}
	long, _ := record["long"].(string)
	if len(long) > maxLogAttributeLength+len("...(truncated)") {
		t.Errorf("long value was not truncated: len=%d", len(long))
	}
	if !strings.HasSuffix(long, "...(truncated)") {
		t.Errorf("long value missing truncation suffix: %q", long[len(long)-20:])
	}
}

func TestStructuredLogRedactsSensitiveKeys(t *testing.T) {
	var buf bytes.Buffer
	logger := newLogger(slog.LevelWarn, &buf)
	logger.Warn("download", "url", "https://example.test/video?token=abc", "password", "hunter2", "api_key", "key123")

	record := decodeLogLine(t, strings.TrimSpace(buf.String()))
	for _, key := range []string{"password", "api_key"} {
		if record[key] != "[redacted]" {
			t.Errorf("%s = %v, want [redacted]", key, record[key])
		}
	}
	if record["url"] == "[redacted]" {
		t.Error("non-sensitive url should remain available")
	}
}

func TestStructuredLogRespectsLevel(t *testing.T) {
	var buf bytes.Buffer
	logger := newLogger(slog.LevelWarn, &buf)
	logger.Info("hidden")
	if buf.Len() != 0 {
		t.Fatalf("info should be hidden at warn level: %q", buf.String())
	}
	logger.Warn("shown")
	if !strings.Contains(buf.String(), `"msg":"shown"`) {
		t.Fatalf("warn was not emitted: %q", buf.String())
	}
}

func TestAuditWritesSanitizedJSONRegardlessOfNormalLevel(t *testing.T) {
	var buf bytes.Buffer
	previous := auditLogger
	auditLogger = newLogger(slog.LevelInfo, &buf)
	t.Cleanup(func() { auditLogger = previous })

	Audit(context.Background(), "media_delete", "path", "ok\nforged", "token", "secret-value")

	record := decodeLogLine(t, strings.TrimSpace(buf.String()))
	if record["msg"] != "audit" || record["event"] != "media_delete" {
		t.Errorf("audit record = %#v", record)
	}
	if record["path"] != "ok forged" {
		t.Errorf("path = %q, want sanitized", record["path"])
	}
	if record["token"] != "[redacted]" {
		t.Errorf("token = %v, want [redacted]", record["token"])
	}
}
