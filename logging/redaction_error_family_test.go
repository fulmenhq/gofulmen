package logging

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type panicLogStringer struct{}

func (panicLogStringer) String() string { panic("panic-stringer-canary") }

type panicLogError struct{}

func (panicLogError) Error() string { panic("panic-error-canary") }

type verboseLogError struct{ basic string }

func (e verboseLogError) Error() string { return e.basic }
func (e verboseLogError) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "verbose-error-canary")
}

type groupedLogError struct{}

func (groupedLogError) Error() string   { return "basic-error" }
func (groupedLogError) Errors() []error { return []error{errors.New("group-error-canary")} }

type richGroupedLogError struct{}

func (richGroupedLogError) Error() string   { return "group-visible" }
func (richGroupedLogError) Errors() []error { return []error{verboseLogError{basic: "[REDACTED]"}} }

type visibleLogStringer struct{}

func (visibleLogStringer) String() string { return "stringer-visible" }

func TestRedactionOutputErrorFamilies(t *testing.T) {
	for _, path := range []string{"call", "static", "with", "with-error"} {
		for _, mode := range []string{"modern", "legacy", "correlation", "disabled", "none"} {
			for _, kind := range []string{"stringer-panic", "error-panic", "verbose", "group"} {
				t.Run(path+"/"+mode+"/"+kind, func(t *testing.T) {
					if path == "with-error" && (kind == "stringer-panic" || mode == "legacy") {
						t.Skip("WithError accepts errors; legacy policy does not name error")
					}
					key := "password"
					if path == "with-error" {
						key = "error"
					}
					var value any
					switch kind {
					case "stringer-panic":
						value = panicLogStringer{}
					case "error-panic":
						value = panicLogError{}
					case "verbose":
						value = verboseLogError{basic: "basic-error"}
					case "group":
						value = groupedLogError{}
					}
					file := filepath.Join(t.TempDir(), "error.jsonl")
					cfg := &LoggerConfig{Profile: ProfileCustom, DefaultLevel: "INFO", Service: "test",
						Sinks: []SinkConfig{{Type: "file", Format: "json", File: &FileSinkConfig{Path: file}}}}
					protected := mode == "modern" || mode == "legacy"
					switch mode {
					case "modern":
						cfg.Middleware = []MiddlewareConfig{{Type: "redaction", Enabled: true, Redaction: &RedactionConfig{Fields: []string{key}}}}
					case "legacy":
						cfg.Middleware = []MiddlewareConfig{{Name: "redact-secrets", Enabled: true}}
					case "correlation":
						cfg.Profile = ProfileStructured
					case "disabled":
						cfg.Profile = ProfileStructured
						cfg.Middleware = []MiddlewareConfig{{Type: "redaction", Enabled: false}}
					}
					if path == "static" {
						cfg.StaticFields = map[string]any{key: value}
					}
					logger, err := New(cfg)
					if err != nil {
						t.Fatal(err)
					}
					var fields []zap.Field
					switch path {
					case "call":
						fields = []zap.Field{zap.Any(key, value)}
					case "with":
						logger = logger.WithFields(map[string]any{key: value})
					case "with-error":
						logger = logger.WithError(value.(error))
					}
					for range 2 {
						logger.Info("test", fields...)
					}
					if err := logger.Sync(); err != nil {
						t.Fatal(err)
					}
					data, err := os.ReadFile(file)
					if err != nil {
						t.Fatal(err)
					}
					for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
						var forbidden []string
						if protected {
							forbidden = []string{"panic-stringer-canary", "panic-error-canary", "verbose-error-canary", "group-error-canary"}
						}
						result := assertRedactedOutput(t, line, forbidden...)
						if !protected {
							canary := map[string]string{"stringer-panic": "panic-stringer-canary", "error-panic": "panic-error-canary", "verbose": "verbose-error-canary", "group": "group-error-canary"}[kind]
							if !strings.Contains(line, canary) {
								t.Errorf("original error behavior lost: %s", line)
							}
						} else if kind == "verbose" || kind == "group" {
							if result[key] != "[REDACTED]" {
								t.Errorf("origin not redacted: %v", result)
							}
						}
					}
				})
			}
		}
	}
}

func TestRedactionOutputErrorFamilyMutations(t *testing.T) {
	for _, mutation := range []string{"redact", "remove", "replace", "already-redacted", "overwrite-derived", "overwrite-origin"} {
		t.Run(mutation, func(t *testing.T) {
			redactor, err := NewRedactionMiddleware(&RedactionConfig{Fields: []string{"password"}}, 10)
			if err != nil {
				t.Fatal(err)
			}
			var middleware Middleware = redactor
			if mutation == "remove" || mutation == "replace" {
				middleware = outputMiddleware{process: func(e *LogEvent) *LogEvent {
					delete(e.Context, "password")
					if mutation == "replace" {
						e.Context["password"] = "changed"
					}
					return e
				}}
			}
			logger, buffer := redactionOutputLogger(t, middleware)
			basic := "basic-error"
			if mutation == "already-redacted" {
				basic = "[REDACTED]"
			}
			logger = logger.With(zap.NamedError("password", verboseLogError{basic: basic}))
			fields := []zap.Field{zap.String("unrelatedVerbose", "keep-verbose"), zap.String("unrelatedCauses", "keep-causes"), zap.Duration("elapsed", time.Second)}
			if mutation == "overwrite-derived" {
				fields = append(fields, zap.String("passwordVerbose", "caller-value"))
			}
			if mutation == "overwrite-origin" {
				fields = append(fields, zap.String("password", "new-origin"))
			}
			logger.Info("test", fields...)
			result := assertRedactedOutput(t, buffer.String(), "verbose-error-canary")
			if mutation == "overwrite-derived" && result["passwordVerbose"] != "caller-value" {
				t.Error("unrelated overriding caller field removed")
			}
			if result["unrelatedVerbose"] != "keep-verbose" || result["unrelatedCauses"] != "keep-causes" || result["elapsed"] != "1s" {
				t.Errorf("unrelated fields changed: %v", result)
			}
			if mutation == "remove" && result["password"] != nil {
				t.Error("removed origin restored")
			}
			if mutation == "replace" && result["password"] != "changed" {
				t.Error("transformation lost")
			}
		})
	}
}

// This API witness explains the conservative custom-marshaler boundary: nested
// zap error expansions and explicit lookalikes expose identical encoder writes.
// TestRedactionOutputInferredRichErrors and its preservation controls exercise
// the actual protected output; this witness is not a redaction acceptance test.
func TestNestedErrorFamilyEncoderBoundary(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		generated, explicit := zapcore.NewMapObjectEncoder(), zapcore.NewMapObjectEncoder()
		if grouped {
			zap.NamedError("password", groupedLogError{}).AddTo(generated)
			explicit.AddString("password", "basic-error")
			err := explicit.AddArray("passwordCauses", zapcore.ArrayMarshalerFunc(func(e zapcore.ArrayEncoder) error {
				return e.AppendObject(zapcore.ObjectMarshalerFunc(func(e zapcore.ObjectEncoder) error { e.AddString("error", "group-error-canary"); return nil }))
			}))
			if err != nil {
				t.Fatal(err)
			}
		} else {
			zap.NamedError("password", verboseLogError{basic: "basic-error"}).AddTo(generated)
			explicit.AddString("password", "basic-error")
			explicit.AddString("passwordVerbose", "verbose-error-canary")
		}
		if !reflect.DeepEqual(generated.Fields, explicit.Fields) {
			t.Errorf("unexpected encoder boundary: %v / %v", generated.Fields, explicit.Fields)
		}
	}
}

func TestRedactionOutputErrorFamilyProvenance(t *testing.T) {
	redactor, err := NewRedactionMiddleware(&RedactionConfig{Fields: []string{"password", "error"}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	logger, buffer := redactionOutputLogger(t, redactor)
	logger.With(zap.Namespace("scope"), zap.NamedError("password", verboseLogError{basic: "basic-error"})).Info("test",
		zap.String("passwordVerbose", "caller-override"),
		zap.String("passwordCauses", "caller-causes"),
		zap.Stringer("requestError", visibleLogStringer{}),
		zap.NamedError("ordinaryError", errors.New("ordinary-visible")),
		zap.NamedError("group", richGroupedLogError{}),
		zap.Duration("elapsed", 1500*time.Millisecond),
	)
	result := assertRedactedOutput(t, buffer.String(), "verbose-error-canary", "basic-error")
	scope := result["scope"].(map[string]any)
	for key, want := range map[string]any{
		"password": "[REDACTED]", "passwordVerbose": "caller-override", "passwordCauses": "caller-causes",
		"requestError": "stringer-visible", "ordinaryError": "ordinary-visible", "elapsed": "1.5s", "group": "group-visible",
	} {
		if scope[key] != want {
			t.Errorf("%s = %v, want %v", key, scope[key], want)
		}
	}
	cause := scope["groupCauses"].([]any)[0].(map[string]any)
	if cause["error"] != "[REDACTED]" || cause["errorVerbose"] != nil {
		t.Errorf("group child policy not inherited: %v", cause)
	}
}

func TestRedactionOutputErrorFamilyStageOrdering(t *testing.T) {
	remove := orderedOutputMiddleware{order: 1, outputMiddleware: outputMiddleware{process: func(e *LogEvent) *LogEvent {
		delete(e.Context, "failure")
		return e
	}}}
	restore := orderedOutputMiddleware{order: 2, outputMiddleware: outputMiddleware{process: func(e *LogEvent) *LogEvent {
		if _, present := e.Context["failureVerbose"]; present {
			t.Error("companion survived earlier origin removal")
		}
		e.Context["failure"] = "basic-error"
		return e
	}}}
	logger, buffer := redactionOutputLogger(t, remove, restore)
	logger.With(zap.NamedError("failure", verboseLogError{basic: "basic-error"})).Info("test")
	result := assertRedactedOutput(t, buffer.String(), "verbose-error-canary")
	if result["failure"] != "basic-error" {
		t.Error("later source transformation lost")
	}
}
