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

func TestRedactionOutputDiagnosticMode(t *testing.T) {
	for _, mode := range []string{"none", "correlation", "disabled-modern", "disabled-legacy", "modern", "legacy-secrets", "legacy-pii"} {
		for _, bound := range []bool{false, true} {
			name := mode + "/call"
			if bound {
				name = mode + "/with"
			}
			t.Run(name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "output.jsonl")
				config := &LoggerConfig{Profile: ProfileCustom, DefaultLevel: "INFO", Service: "test",
					Sinks: []SinkConfig{{Type: "file", Format: "json", File: &FileSinkConfig{Path: path}}},
				}
				secured := false
				switch mode {
				case "correlation":
					config.Profile = ProfileStructured // adds correlation automatically
				case "disabled-modern":
					config.Profile = ProfileStructured
					config.Middleware = []MiddlewareConfig{{Type: "redaction", Enabled: false}}
				case "disabled-legacy":
					config.Profile = ProfileStructured
					config.Middleware = []MiddlewareConfig{{Name: "redact-secrets", Enabled: false}}
				case "modern":
					secured = true
					config.Middleware = []MiddlewareConfig{{Type: "redaction", Enabled: true, Redaction: DefaultRedactionConfig()}}
				case "legacy-secrets":
					secured = true
					config.Middleware = []MiddlewareConfig{{Name: "redact-secrets", Enabled: true, Priority: 33}}
				case "legacy-pii":
					secured = true
					config.Middleware = []MiddlewareConfig{{Name: "redact-pii", Enabled: true, Priority: 34}}
				}
				logger, err := New(config)
				if err != nil {
					t.Fatal(err)
				}
				object := zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
					enc.AddString("requestError", "legitimate-value")
					enc.AddString("visible", "retained")
					return nil
				})
				fields := []zap.Field{
					zap.String("ordinaryError", "ordinary-value"),
					zap.Object("object", object), zap.Inline(object),
					zap.Array("array", zapcore.ArrayMarshalerFunc(func(enc zapcore.ArrayEncoder) error { return enc.AppendObject(object) })),
					zap.Object("failedObject", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error { return errors.New("diagnostic-value") })),
					zap.Array("failedArray", zapcore.ArrayMarshalerFunc(func(enc zapcore.ArrayEncoder) error { return errors.New("diagnostic-value") })),
					zap.Reflect("failedReflected", failingRedactionJSON{}),
					zap.Inline(zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error { return errors.New("diagnostic-value") })),
					zap.Object("nested", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
						zap.Inline(zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error { return errors.New("diagnostic-value") })).AddTo(enc)
						return nil
					})),
				}
				output := logger.zap
				if bound {
					output = output.With(fields...)
					fields = nil
				}
				for range 2 {
					output.Info("test", fields...)
				}
				if err := output.Sync(); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
					var secrets []string
					if secured {
						secrets = []string{"legitimate-value", "diagnostic-value", "failure-secret-canary"}
					}
					result := assertRedactedOutput(t, line, secrets...)
					wantValue, wantError := "legitimate-value", "diagnostic-value"
					if secured {
						wantValue, wantError = "log field encoding failed", "log field encoding failed"
					}
					for _, object := range []map[string]any{result, result["object"].(map[string]any), result["array"].([]any)[0].(map[string]any)} {
						if object["requestError"] != wantValue || object["visible"] != "retained" {
							t.Errorf("unexpected object: %v", object)
						}
					}
					for _, key := range []string{"failedObjectError", "failedArrayError", "Error"} {
						if result[key] != wantError {
							t.Errorf("%s=%v want %s", key, result[key], wantError)
						}
					}
					if result["nested"].(map[string]any)["Error"] != wantError {
						t.Errorf("nested diagnostic: %v", result["nested"])
					}
					reflected, _ := result["failedReflectedError"].(string)
					if secured && reflected != wantError || !secured && !strings.Contains(reflected, "failure-secret-canary") {
						t.Errorf("reflected diagnostic: %s", reflected)
					}
					if result["ordinaryError"] != "ordinary-value" {
						t.Error("ordinary string changed")
					}
				}
			})
		}
	}
}
