package logging

import (
	"errors"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestRedactionOutputNestedInlineDiagnostics(t *testing.T) {
	for _, bound := range []bool{false, true} {
		for _, container := range []string{"object", "array-object", "inline", "namespace"} {
			mode := "call"
			if bound {
				mode = "with"
			}
			t.Run(container+"/"+mode, func(t *testing.T) {
				redaction, err := NewRedactionMiddleware(&RedactionConfig{Fields: []string{"password"}}, 10)
				if err != nil {
					t.Fatal(err)
				}
				logger, buffer := redactionOutputLogger(t, redaction)
				calls := 0
				outer := zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
					if container == "namespace" {
						enc.OpenNamespace("scope")
					}
					zap.Inline(zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
						calls++
						enc.AddString("password", "nested-password-canary")
						return errors.New("nested-diagnostic-canary")
					})).AddTo(enc)
					enc.AddString("visible", "retained")
					return nil // zap consumed the nested error; the outer succeeds.
				})
				var field zap.Field
				switch container {
				case "array-object":
					field = zap.Array("outer", zapcore.ArrayMarshalerFunc(func(enc zapcore.ArrayEncoder) error {
						return enc.AppendObject(outer)
					}))
				case "inline":
					field = zap.Inline(outer)
				default:
					field = zap.Object("outer", outer)
				}
				fields := []zap.Field{field}
				if bound {
					logger = logger.With(fields...)
					fields = nil
				}
				for range 2 {
					logger.Info("test", fields...)
				}
				wantCalls := 2
				if bound {
					wantCalls = 1
				}
				if calls != wantCalls {
					t.Errorf("marshaler called %d times, want %d", calls, wantCalls)
				}
				for _, line := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
					result := assertRedactedOutput(t, line, "nested-password-canary", "nested-diagnostic-canary")
					var object map[string]any
					switch container {
					case "array-object":
						object = result["outer"].([]any)[0].(map[string]any)
					case "inline":
						object = result
					case "namespace":
						object = result["outer"].(map[string]any)["scope"].(map[string]any)
					default:
						object = result["outer"].(map[string]any)
					}
					if object["Error"] != "log field encoding failed" || object["password"] != "[REDACTED]" || object["visible"] != "retained" {
						t.Errorf("unexpected nested fields: %v", object)
					}
					if flags, _ := result["redactionFlags"].([]any); len(flags) != 1 || flags[0] != "redacted" {
						t.Errorf("flags = %v", result["redactionFlags"])
					}
				}
			})
		}
	}
}

func TestRedactionOutputMarshalerDiagnosticKeyBoundary(t *testing.T) {
	redaction, err := NewRedactionMiddleware(&RedactionConfig{Fields: []string{"password"}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	logger, buffer := redactionOutputLogger(t, redaction)
	logger.With(zap.String("Error", "bound-user-value")).Info("test",
		zap.String("requestError", "call-user-value"),
		zap.Object("object", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
			// These calls are indistinguishable from zap-generated diagnostics.
			enc.AddString("Error", "explicit-marshaler-canary")
			enc.AddString("requestError", "explicit-marshaler-canary")
			enc.AddString("error", "lowercase-value")
			enc.AddString("ErrorCode", "ordinary-value")
			enc.AddInt("countError", 42)
			return enc.AddReflected("reflected", map[string]any{"Error": "reflected-value"})
		})),
	)
	result := assertRedactedOutput(t, buffer.String(), "explicit-marshaler-canary")
	if result["Error"] != "bound-user-value" || result["requestError"] != "call-user-value" {
		t.Errorf("ordinary user fields changed: %v", result)
	}
	object := result["object"].(map[string]any)
	if object["Error"] != "log field encoding failed" || object["requestError"] != "log field encoding failed" {
		t.Errorf("ambiguous diagnostics not sanitized: %v", object)
	}
	if object["error"] != "lowercase-value" || object["ErrorCode"] != "ordinary-value" || object["countError"] != float64(42) {
		t.Errorf("non-diagnostic fields changed: %v", object)
	}
	if object["reflected"].(map[string]any)["Error"] != "reflected-value" {
		t.Errorf("reflected value changed: %v", object)
	}
}
