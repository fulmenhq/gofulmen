package logging

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type nestedGroupedLogError struct{ basic string }

func (e nestedGroupedLogError) Error() string { return e.basic }
func (nestedGroupedLogError) Errors() []error { return []error{errors.New("nested-group-canary")} }

func TestRedactionOutputInferredRichErrors(t *testing.T) {
	for _, policy := range []string{"key", "value", "legacy-secrets", "legacy-pii"} {
		for _, container := range []string{"object", "inline", "array-object", "namespace"} {
			for _, binding := range []string{"call", "with", "static-options"} {
				t.Run(policy+"/"+container+"/"+binding, func(t *testing.T) {
					key, basic := "password", "basic-error"
					var middleware Middleware
					var err error
					switch policy {
					case "key":
						middleware, err = NewRedactionMiddleware(&RedactionConfig{Fields: []string{key}}, 10)
					case "value":
						middleware, err = NewRedactionMiddleware(&RedactionConfig{Patterns: []string{"basic-error"}}, 10)
					case "legacy-secrets":
						middleware, err = NewRedactSecretsMiddleware(nil)
					case "legacy-pii":
						key, basic = "contact", "person@example.com"
						middleware, err = NewRedactPIIMiddleware(nil)
					}
					if err != nil {
						t.Fatal(err)
					}
					logger, buffer := redactionOutputLogger(t, middleware)
					calls := 0
					writer := zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
						calls++
						if container == "namespace" {
							enc.OpenNamespace("scope")
						}
						zap.NamedError(key, verboseLogError{basic: basic}).AddTo(enc)
						zap.NamedError(key, nestedGroupedLogError{basic: basic}).AddTo(enc)
						enc.AddDuration("elapsed", time.Second)
						return nil
					})
					field := zap.Object("outer", writer)
					switch container {
					case "inline":
						field = zap.Inline(writer)
					case "array-object":
						field = zap.Array("outer", zapcore.ArrayMarshalerFunc(func(enc zapcore.ArrayEncoder) error { return enc.AppendObject(writer) }))
					}
					fields := []zap.Field{field}
					switch binding {
					case "with":
						logger = logger.With(fields...)
						fields = nil
					case "static-options":
						logger = logger.WithOptions(zap.Fields(fields...))
						fields = nil
					}
					for range 2 {
						logger.Info("test", fields...)
					}
					wantCalls := 1
					if binding == "call" {
						wantCalls = 2
					}
					if calls != wantCalls {
						t.Errorf("marshaler calls=%d want %d", calls, wantCalls)
					}
					for _, line := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
						result := assertRedactedOutput(t, line, "verbose-error-canary", "nested-group-canary", basic)
						var object map[string]any
						switch container {
						case "inline":
							object = result
						case "array-object":
							object = result["outer"].([]any)[0].(map[string]any)
						case "namespace":
							object = result["outer"].(map[string]any)["scope"].(map[string]any)
						default:
							object = result["outer"].(map[string]any)
						}
						if object[key] != "[REDACTED]" || object["elapsed"] != "1s" {
							t.Errorf("processed fields: %v", object)
						}
						for _, suffix := range []string{"Verbose", "Causes"} {
							if _, exists := object[key+suffix]; exists {
								t.Errorf("companion %s retained", suffix)
							}
						}
					}
				})
			}
		}
	}
}

func TestRedactionOutputInferredStaticFields(t *testing.T) {
	file := filepath.Join(t.TempDir(), "static.jsonl")
	logger, err := New(&LoggerConfig{Profile: ProfileCustom, DefaultLevel: "INFO", Service: "test",
		Sinks:      []SinkConfig{{Type: "file", Format: "json", File: &FileSinkConfig{Path: file}}},
		Middleware: []MiddlewareConfig{{Type: "redaction", Enabled: true, Redaction: &RedactionConfig{Fields: []string{"password"}}}},
		StaticFields: map[string]any{"outer": zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
			zap.NamedError("password", verboseLogError{basic: "basic-error"}).AddTo(enc)
			zap.NamedError("password", nestedGroupedLogError{basic: "basic-error"}).AddTo(enc)
			return nil
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		logger.Info("test")
	}
	if err := logger.Sync(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		assertRedactedOutput(t, line, "verbose-error-canary", "nested-group-canary", "basic-error")
	}
}

func TestRedactionOutputInferredLookalikeBoundary(t *testing.T) {
	redactor, err := NewRedactionMiddleware(&RedactionConfig{Fields: []string{"password"}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, override := range []bool{false, true} {
		logger, buffer := redactionOutputLogger(t, redactor)
		logger = logger.With(zap.Inline(zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
			enc.AddString("password", "protected-value")
			enc.AddString("passwordVerbose", "lookalike-canary")
			enc.AddString("passwordCauses", "lookalike-canary")
			enc.AddString("independentDiagnostic", "keep-independent")
			if err := enc.AddObject("separate", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
				enc.AddString("passwordVerbose", "keep-separate")
				return nil
			})); err != nil {
				return err
			}
			return enc.AddReflected("reflected", map[string]any{"password": "protected-value", "passwordVerbose": "keep-reflected", "passwordCauses": "keep-reflected"})
		})))
		var fields []zap.Field
		if override {
			fields = []zap.Field{zap.String("passwordVerbose", "keep-override"), zap.String("passwordCauses", "keep-override")}
		}
		logger.Info("test", fields...)
		result := assertRedactedOutput(t, buffer.String(), "protected-value", "lookalike-canary")
		if override {
			if result["passwordVerbose"] != "keep-override" || result["passwordCauses"] != "keep-override" {
				t.Errorf("known override suppressed: %v", result)
			}
		} else if result["passwordVerbose"] != nil || result["passwordCauses"] != nil {
			t.Errorf("lookalike not removed: %v", result)
		}
		if result["independentDiagnostic"] != "keep-independent" || result["separate"].(map[string]any)["passwordVerbose"] != "keep-separate" {
			t.Errorf("independent diagnostics lost: %v", result)
		}
		reflected := result["reflected"].(map[string]any)
		if reflected["passwordVerbose"] != "keep-reflected" || reflected["passwordCauses"] != "keep-reflected" {
			t.Errorf("reflected properties inferred: %v", reflected)
		}
	}
}

func TestRedactionOutputInferredPreservationControls(t *testing.T) {
	for _, mode := range []string{"none", "correlation", "disabled", "other-source", "transform-before", "transform-after", "remove-before", "remove-after", "remove-before-selected"} {
		t.Run(mode, func(t *testing.T) {
			var middleware []Middleware
			if mode == "correlation" {
				correlation, err := NewCorrelationMiddleware(nil)
				if err != nil {
					t.Fatal(err)
				}
				middleware = append(middleware, correlation)
			}
			if mode != "none" && mode != "correlation" {
				fields := []string{"other"}
				if mode == "disabled" || mode == "remove-before-selected" {
					fields = []string{"source"}
				}
				redactor, err := NewRedactionMiddleware(&RedactionConfig{Fields: fields}, 10)
				if err != nil {
					t.Fatal(err)
				}
				if mode == "disabled" {
					redactor.enabled = false
				}
				middleware = append(middleware, redactor)
			}
			if strings.HasPrefix(mode, "transform-") || strings.HasPrefix(mode, "remove-") {
				order := 5
				if strings.HasSuffix(mode, "after") {
					order = 20
				}
				middleware = append(middleware, orderedOutputMiddleware{order: order, outputMiddleware: outputMiddleware{process: func(e *LogEvent) *LogEvent {
					if strings.HasPrefix(mode, "remove-") {
						delete(e.Context, "source")
					} else {
						e.Context["source"] = "[REDACTED]"
					}
					return e
				}}})
			}
			logger, buffer := redactionOutputLogger(t, middleware...)
			logger = logger.With(zap.Inline(zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
				enc.AddString("source", "ordinary-source")
				enc.AddString("sourceVerbose", "independent-verbose")
				enc.AddString("sourceCauses", "independent-causes")
				enc.AddString("other", "other-value")
				return nil
			})))
			for range 2 {
				logger.Info("test")
			}
			for _, line := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
				result := assertRedactedOutput(t, line)
				if result["sourceVerbose"] != "independent-verbose" || result["sourceCauses"] != "independent-causes" {
					t.Errorf("unprotected companions suppressed: %v", result)
				}
				if strings.HasPrefix(mode, "remove-") && result["source"] != nil {
					t.Errorf("source removal lost: %v", result)
				}
				if strings.HasPrefix(mode, "transform-") && result["source"] != "[REDACTED]" {
					t.Errorf("source transformation lost: %v", result)
				}
			}
		})
	}
}

func TestRedactionOutputInferredWriteOriginAndScope(t *testing.T) {
	redactor, err := NewRedactionMiddleware(&RedactionConfig{Fields: []string{"password", "exact", "caller"}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	logger, buffer := redactionOutputLogger(t, redactor)
	logger = logger.With(
		zap.NamedError("exact", verboseLogError{basic: "exact-source"}),
		zap.String("caller", "caller-source"),
		zap.String("passwordVerbose", "old-caller-value"),
		zap.Inline(zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
			enc.AddString("exactVerbose", "keep-independent-exact-override")
			enc.AddString("callerVerbose", "keep-independent-caller-companion")
			enc.AddString("password", "[REDACTED]") // key selection still protects it
			enc.AddString("passwordVerbose", "new-marshaler-canary")
			enc.AddString("passwordVerboseVerbose", "keep-not-directly-protected")
			enc.AddString("passwordCauses", "root-companion-canary")
			enc.OpenNamespace("scope")
			enc.AddString("password", "namespaced-source")
			enc.AddString("passwordVerbose", "namespaced-companion-canary")
			enc.AddString("passwordCauses", "namespaced-companion-canary")
			return nil
		})),
	)
	// Still in the bound namespace, this ordinary caller override is known
	// independent even though an earlier marshaler wrote the same key.
	logger.Info("test", zap.String("passwordVerbose", "keep-namespaced-override"), zap.String("passwordCauses", "keep-namespaced-override"))
	result := assertRedactedOutput(t, buffer.String(), "new-marshaler-canary", "root-companion-canary", "namespaced-companion-canary", "namespaced-source", "old-caller-value", "exact-source", "caller-source")
	if result["exactVerbose"] != "keep-independent-exact-override" || result["callerVerbose"] != "keep-independent-caller-companion" {
		t.Errorf("known source provenance overridden by inference: %v", result)
	}
	if result["passwordVerboseVerbose"] != "keep-not-directly-protected" {
		t.Errorf("inference cascaded beyond redactor changes: %v", result)
	}
	scope := result["scope"].(map[string]any)
	if scope["passwordVerbose"] != "keep-namespaced-override" || scope["passwordCauses"] != "keep-namespaced-override" {
		t.Errorf("per-write namespace provenance lost: %v", scope)
	}
}

func TestRedactionOutputInferredNamespaceIsolation(t *testing.T) {
	redactor, err := NewRedactionMiddleware(&RedactionConfig{Fields: []string{"password"}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	logger, buffer := redactionOutputLogger(t, redactor)
	logger.Info("test", zap.Object("outer", zapcore.ObjectMarshalerFunc(func(enc zapcore.ObjectEncoder) error {
		enc.AddString("password", "root-secret")
		enc.AddString("passwordVerbose", "root-companion-canary")
		enc.OpenNamespace("nested")
		enc.AddString("passwordVerbose", "keep-other-namespace")
		enc.AddString("passwordCauses", "keep-other-namespace")
		return nil
	})))
	result := assertRedactedOutput(t, buffer.String(), "root-secret", "root-companion-canary")
	outer := result["outer"].(map[string]any)
	if outer["password"] != "[REDACTED]" {
		t.Errorf("source not redacted: %v", outer)
	}
	nested := outer["nested"].(map[string]any)
	if nested["passwordVerbose"] != "keep-other-namespace" || nested["passwordCauses"] != "keep-other-namespace" {
		t.Errorf("inference crossed namespace: %v", nested)
	}
}
