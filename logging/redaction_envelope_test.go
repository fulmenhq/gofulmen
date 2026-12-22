package logging

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestRedactionOutputEnvelopePolicies(t *testing.T) {
	for _, path := range []string{"call", "with", "static"} {
		for _, policy := range []string{"keys", "default", "legacy"} {
			t.Run(path+"/"+policy, func(t *testing.T) {
				fields := map[string]any{
					"userId": "user@example.com", "user_id": "alias@example.com",
					"requestId": "request@example.com", "request_id": "request-alias@example.com",
					"operation": "operation@example.com", "tags": []any{"tags@example.com", map[string]any{"secret": "tag-secret-canary", "contact": "tag-nested@example.com"}},
					"error": map[string]any{
						"message": "error@example.com", "password": "extra-secret-canary",
						"details": map[string]any{"token": "details-secret-canary", "contact": "details@example.com"},
						"extra":   "visible",
					},
				}
				middleware := []MiddlewareConfig{{Type: "redaction", Enabled: true, Redaction: DefaultRedactionConfig()}}
				switch policy {
				case "keys":
					middleware[0].Redaction = &RedactionConfig{Fields: []string{"userId", "user_id", "requestId", "request_id", "operation", "error", "tags"}}
				case "legacy":
					middleware = []MiddlewareConfig{{Name: "redact-secrets", Enabled: true}, {Name: "redact-pii", Enabled: true}}
				}
				file := filepath.Join(t.TempDir(), "envelope.jsonl")
				config := &LoggerConfig{
					Profile: ProfileCustom, DefaultLevel: "INFO", Service: "test", Middleware: middleware,
					Sinks: []SinkConfig{{Type: "file", Format: "json", File: &FileSinkConfig{Path: file}}},
				}
				if path == "static" {
					config.StaticFields = fields
				}
				logger, err := New(config)
				if err != nil {
					t.Fatal(err)
				}
				var callFields []zap.Field
				switch path {
				case "call":
					for key, value := range fields {
						callFields = append(callFields, zap.Any(key, value))
					}
				case "with":
					logger = logger.WithFields(fields)
				}
				for range 2 {
					logger.Info("test", callFields...)
				}
				if err := logger.Sync(); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
					result := assertRedactedOutput(t, line, "@example.com", "extra-secret-canary", "details-secret-canary", "tag-secret-canary")
					for _, key := range []string{"userId", "requestId", "operation"} {
						if result[key] != "[REDACTED]" {
							t.Errorf("%s = %v", key, result[key])
						}
					}
					if policy == "keys" {
						if result["error"] != "[REDACTED]" || result["tags"] != "[REDACTED]" {
							t.Errorf("whole field policy bypassed: %v", result)
						}
					} else if value, ok := result["error"].(map[string]any); !ok || value["extra"] != "visible" || value["password"] != "[REDACTED]" {
						t.Errorf("full error tree not processed: %v", result["error"])
					}
					if flags, _ := result["redactionFlags"].([]any); len(flags) == 0 {
						t.Error("missing redaction flags")
					}
				}
			})
		}
	}
}

type failingRedactionJSON struct{}

func (failingRedactionJSON) MarshalJSON() ([]byte, error) {
	return nil, errors.New("failure-secret-canary")
}

func TestRedactionOutputMarshalerFailures(t *testing.T) {
	for _, bound := range []bool{false, true} {
		for _, kind := range []string{"object", "array", "reflected", "inline"} {
			t.Run(kind+map[bool]string{false: "/call", true: "/with"}[bound], func(t *testing.T) {
				redaction, err := NewRedactionMiddleware(&RedactionConfig{Fields: []string{"password"}}, 10)
				if err != nil {
					t.Fatal(err)
				}
				logger, buffer := redactionOutputLogger(t, redaction)
				var field zap.Field
				switch kind {
				case "object":
					field = zap.Object("password", zapcore.ObjectMarshalerFunc(func(e zapcore.ObjectEncoder) error {
						e.AddString("value", "partial-secret-canary")
						return errors.New("failure-secret-canary")
					}))
				case "array":
					field = zap.Array("password", zapcore.ArrayMarshalerFunc(func(e zapcore.ArrayEncoder) error {
						e.AppendString("partial-secret-canary")
						return errors.New("failure-secret-canary")
					}))
				case "reflected":
					field = zap.Reflect("password", failingRedactionJSON{})
				case "inline":
					field = zap.Inline(zapcore.ObjectMarshalerFunc(func(e zapcore.ObjectEncoder) error {
						e.AddString("password", "partial-secret-canary")
						return errors.New("failure-secret-canary")
					}))
				}
				fields := []zap.Field{field}
				if bound {
					logger = logger.With(fields...)
					fields = nil
				}
				for range 2 {
					logger.Info("test", fields...)
				}
				for _, line := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
					result := assertRedactedOutput(t, line, "partial-secret-canary", "failure-secret-canary")
					key := "passwordError"
					if kind == "inline" {
						key = "Error"
					}
					if diagnostic, ok := result[key].(string); !ok || diagnostic != "log field encoding failed" {
						t.Error("missing content-free diagnostic")
					}
				}
			})
		}
	}
}

type orderedOutputMiddleware struct {
	outputMiddleware
	order int
}

func (m orderedOutputMiddleware) Order() int { return m.order }

func TestRedactionOutputEnvelopeMiddlewareOrder(t *testing.T) {
	var calls []string
	before := orderedOutputMiddleware{order: 5, outputMiddleware: outputMiddleware{process: func(e *LogEvent) *LogEvent {
		calls = append(calls, "before")
		e.UserID = "generated@example.com"
		e.Operation = "operation@example.com"
		e.Tags = []string{"tag@example.com"}
		e.Error.Message = "error@example.com"
		e.Error.Details["token"] = "generated-secret-canary"
		return e
	}}}
	redactor, err := NewRedactionMiddleware(DefaultRedactionConfig(), 10)
	if err != nil {
		t.Fatal(err)
	}
	redaction := orderedOutputMiddleware{order: 10, outputMiddleware: outputMiddleware{process: func(e *LogEvent) *LogEvent {
		calls = append(calls, "redaction")
		return redactor.Process(e)
	}}}
	after := orderedOutputMiddleware{order: 20, outputMiddleware: outputMiddleware{process: func(e *LogEvent) *LogEvent {
		calls = append(calls, "after")
		if e.UserID != "[REDACTED]" || e.Operation != "[REDACTED]" || len(e.Tags) != 1 || e.Tags[0] != "[REDACTED]" {
			t.Errorf("stale envelope projection: %+v", e)
		}
		if e.Error.Message != "[REDACTED]" || e.Error.Details["token"] != "[REDACTED]" {
			t.Errorf("stale error projection: %+v", e.Error)
		}
		delete(e.Context, "user_id")
		delete(e.Context["error"].(map[string]any), "details")
		e.Operation = "final-operation"
		return e.With("final", true)
	}}}
	logger, buffer := redactionOutputLogger(t, after, redaction, before)
	logger.With(zap.String("user_id", "initial-user"), zap.Any("error", map[string]any{
		"message": "initial-error", "extra": "extra-secret-canary",
		"details": map[string]any{"token": "initial-secret-canary"},
	})).Info("test")
	result := assertRedactedOutput(t, buffer.String(), "@example.com", "secret-canary", "initial-user")
	if strings.Join(calls, ",") != "before,redaction,after" {
		t.Errorf("pipeline order/count: %v", calls)
	}
	if _, present := result["userId"]; present {
		t.Error("deleted alias restored")
	}
	if result["operation"] != "final-operation" || result["final"] != true {
		t.Errorf("later transformation lost: %v", result)
	}
	if _, present := result["error"].(map[string]any)["details"]; present {
		t.Error("deleted error subtree restored")
	}
	if _, present := result["error"].(map[string]any)["extra"]; present {
		t.Error("property excluded by replacement restored")
	}
}

func TestRedactionOutputEnvelopeAliasKeyPolicies(t *testing.T) {
	for name, outputKey := range map[string]string{
		"userId": "userId", "user_id": "userId", "requestId": "requestId", "request_id": "requestId",
		"operation": "operation", "tags": "tags", "error": "error", "trace_id": "traceId", "span_id": "spanId",
		"parent_span_id": "parentSpanId", "context_id": "contextId", "event_id": "eventId",
		"correlation_id": "correlationId", "duration_ms": "durationMs",
	} {
		t.Run(name, func(t *testing.T) {
			redaction, err := NewRedactionMiddleware(&RedactionConfig{Fields: []string{name}}, 10)
			if err != nil {
				t.Fatal(err)
			}
			logger, buffer := redactionOutputLogger(t, redaction)
			logger.Info("test", zap.String(name, "alias-secret-canary"))
			result := assertRedactedOutput(t, buffer.String(), "alias-secret-canary")
			if result[outputKey] != "[REDACTED]" {
				t.Errorf("alias policy lost: %v", result)
			}
		})
	}
}

func TestRedactionOutputEnvelopeContextRemovals(t *testing.T) {
	remove := outputMiddleware{process: func(e *LogEvent) *LogEvent {
		delete(e.Context, "user_id")
		delete(e.Context, "tags")
		errorFields := e.Context["error"].(map[string]any)
		delete(errorFields, "password")
		delete(errorFields["details"].(map[string]any), "token")
		return e
	}}
	logger, buffer := redactionOutputLogger(t, remove)
	logger.With(zap.String("userId", "stale-secret-canary"), zap.String("user_id", "alias-secret-canary"), zap.Strings("tags", []string{"tag-secret-canary"}), zap.Any("error", map[string]any{
		"message": "visible", "password": "password-secret-canary", "details": map[string]any{"token": "token-secret-canary", "visible": true},
	})).Info("test")
	result := assertRedactedOutput(t, buffer.String(), "secret-canary")
	if result["userId"] != nil || result["tags"] != nil {
		t.Errorf("removed fields restored: %v", result)
	}
}

func TestRedactionOutputEnvelopeAliasPolicySpellings(t *testing.T) {
	for _, configured := range []string{"userId", "user_id"} {
		for _, input := range []string{"userId", "user_id"} {
			t.Run(configured+"/"+input, func(t *testing.T) {
				redaction, err := NewRedactionMiddleware(&RedactionConfig{Fields: []string{configured}}, 10)
				if err != nil {
					t.Fatal(err)
				}
				logger, buffer := redactionOutputLogger(t, redaction)
				logger.With(zap.String(input, "alias-secret-canary")).Info("test")
				result := assertRedactedOutput(t, buffer.String(), "alias-secret-canary")
				if result["userId"] != "[REDACTED]" {
					t.Errorf("alias spelling bypassed policy: %v", result)
				}
				if input == "user_id" && result["user_id"] != "[REDACTED]" {
					t.Errorf("caller alias spelling not redacted: %v", result)
				}
			})
		}
	}
}

func TestStructuredLoggerPreservesCallerAliasSpellings(t *testing.T) {
	corr, err := NewCorrelationMiddleware(nil)
	if err != nil {
		t.Fatal(err)
	}
	logger, buffer := redactionOutputLogger(t, corr)
	logger.Info("test",
		zap.String("trace_id", "trace-123"),
		zap.String("request_id", "req-456"),
		zap.String("user_id", "user-789"),
	)
	result := assertRedactedOutput(t, buffer.String(), "never-present-canary")
	for callerKey, canonicalKey := range map[string]string{
		"trace_id":   "traceId",
		"request_id": "requestId",
		"user_id":    "userId",
	} {
		if result[callerKey] == nil || result[callerKey] != result[canonicalKey] {
			t.Errorf("expected both %s and %s with matching values, got %v", callerKey, canonicalKey, result)
		}
	}
}

func TestRedactionOutputEnvelopeAliasBothSpellingsRedactedAndRemoved(t *testing.T) {
	for _, policyKey := range []string{"trace_id", "traceId"} {
		t.Run("redact/"+policyKey, func(t *testing.T) {
			redaction, err := NewRedactionMiddleware(&RedactionConfig{Fields: []string{policyKey}}, 10)
			if err != nil {
				t.Fatal(err)
			}
			logger, buffer := redactionOutputLogger(t, redaction)
			logger.Info("test", zap.String("trace_id", "trace-secret-canary"))
			result := assertRedactedOutput(t, buffer.String(), "trace-secret-canary")
			if result["trace_id"] != "[REDACTED]" || result["traceId"] != "[REDACTED]" {
				t.Errorf("expected both trace_id and traceId redacted, got %v", result)
			}
		})
	}

	for name, remover := range map[string]func(*LogEvent){
		"context/trace_id": func(e *LogEvent) { delete(e.Context, "trace_id") },
		"envelope/TraceID": func(e *LogEvent) { e.TraceID = "" },
	} {
		t.Run("remove/"+name, func(t *testing.T) {
			remove := outputMiddleware{process: func(e *LogEvent) *LogEvent {
				remover(e)
				return e
			}}
			logger, buffer := redactionOutputLogger(t, remove)
			logger.Info("test", zap.String("trace_id", "trace-remove-canary"))
			result := assertRedactedOutput(t, buffer.String(), "trace-remove-canary")
			if _, ok := result["trace_id"]; ok {
				t.Errorf("removed trace_id still present: %v", result)
			}
			if _, ok := result["traceId"]; ok {
				t.Errorf("removed traceId still present: %v", result)
			}
		})
	}
}
