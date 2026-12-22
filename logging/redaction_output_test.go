package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fulmenhq/gofulmen/telemetry"
	"github.com/fulmenhq/gofulmen/telemetry/metrics"
	telemetrytesting "github.com/fulmenhq/gofulmen/telemetry/testing"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func redactionOutputLogger(t *testing.T, middleware ...Middleware) (*zap.Logger, *bytes.Buffer) {
	t.Helper()
	buffer := new(bytes.Buffer)
	encoder := zapcore.NewJSONEncoder(zapcore.EncoderConfig{
		MessageKey: "message", EncodeTime: zapcore.RFC3339NanoTimeEncoder,
		EncodeDuration: zapcore.StringDurationEncoder,
	})
	core := &middlewareCore{
		Core:     zapcore.NewCore(encoder, zapcore.Lock(zapcore.AddSync(buffer)), zapcore.DebugLevel),
		pipeline: NewMiddlewarePipeline(middleware), config: &LoggerConfig{Service: "test"},
	}
	return zap.New(core), buffer
}

// Decode tokens rather than only a map: duplicate JSON keys hide plaintext
// from consumers that retain only the last value.
func assertUniqueJSONKeys(t *testing.T, raw string) {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(raw))
	var value func()
	value = func() {
		token, err := decoder.Token()
		if err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		switch token {
		case json.Delim('{'):
			keys := make(map[string]bool)
			for decoder.More() {
				key, err := decoder.Token()
				if err != nil {
					t.Fatal(err)
				}
				name := key.(string)
				if keys[name] {
					t.Errorf("duplicate JSON key %q in %s", name, raw)
				}
				keys[name] = true
				value()
			}
			if _, err := decoder.Token(); err != nil {
				t.Fatal(err)
			}
		case json.Delim('['):
			for decoder.More() {
				value()
			}
			if _, err := decoder.Token(); err != nil {
				t.Fatal(err)
			}
		}
	}
	value()
	if _, err := decoder.Token(); err != io.EOF {
		t.Fatalf("trailing JSON: %v", err)
	}
}

func assertRedactedOutput(t *testing.T, raw string, secrets ...string) map[string]any {
	t.Helper()
	for _, secret := range secrets {
		if strings.Contains(raw, secret) {
			t.Errorf("plaintext %q in output: %s", secret, raw)
		}
	}
	assertUniqueJSONKeys(t, raw)
	var result map[string]any
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestRedactionOutputReplacesFields(t *testing.T) {
	modern, err := NewRedactionMiddleware(DefaultRedactionConfig(), 10)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := NewRedactSecretsMiddleware(nil)
	if err != nil {
		t.Fatal(err)
	}
	pii, err := NewRedactPIIMiddleware(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name              string
		middleware        Middleware
		key, secret, flag string
	}{
		{"modern", modern, "password", "s3cr3t-canary", "redacted"},
		{"legacy", legacy, "password", "s3cr3t-canary", "secrets"},
		{"pii", pii, "contact", "canary@example.com", "pii"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, bound := range []bool{false, true} {
				logger, buffer := redactionOutputLogger(t, tc.middleware)
				fields := []zap.Field{zap.String(tc.key, tc.secret)}
				if bound {
					logger = logger.With(fields...)
					fields = nil
				}
				for range 2 {
					buffer.Reset()
					logger.Info("test", fields...)
					result := assertRedactedOutput(t, buffer.String(), tc.secret)
					if result[tc.key] != "[REDACTED]" {
						t.Errorf("bound=%v: field = %v", bound, result[tc.key])
					}
					if flags, _ := result["redactionFlags"].([]any); len(flags) != 1 || flags[0] != tc.flag {
						t.Errorf("bound=%v: flags = %v", bound, result["redactionFlags"])
					}
				}
			}
		})
	}
}

func TestRedactionOutputNestedPatternsAndDuplicates(t *testing.T) {
	middleware, err := NewRedactionMiddleware(&RedactionConfig{
		Fields: DefaultRedactionFields, Patterns: []string{`canary-[a-z]+`},
	}, 10)
	if err != nil {
		t.Fatal(err)
	}
	logger, buffer := redactionOutputLogger(t, middleware)
	logger.With(zap.String("token", "canary-bound")).Info("canary-message",
		zap.String("password", "canary-first"), zap.String("password", "canary-last"),
		zap.Any("cfg", map[string]any{"secret": "canary-nested", "items": []any{"canary-value"}}),
		zap.Namespace("scope"), zap.String("token", "canary-namespace"),
	)
	result := assertRedactedOutput(t, buffer.String(), "canary-")
	if result["message"] != "[REDACTED]" {
		t.Errorf("message = %v", result["message"])
	}
}

func TestRedactionOutputStaticAndWithFields(t *testing.T) {
	for _, modern := range []bool{true, false} {
		t.Run(fmt.Sprint(modern), func(t *testing.T) {
			collector := telemetrytesting.NewFakeCollector()
			system, err := telemetry.NewSystem(&telemetry.Config{Enabled: true, Emitter: collector})
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "redaction.jsonl")
			config := &LoggerConfig{
				Profile: ProfileCustom, DefaultLevel: "INFO", Service: "test",
				EnableTelemetry: true, TelemetrySystem: system,
				StaticFields: map[string]any{"password": "static-canary", "cfg": map[string]any{"secret": "nested-static"}},
				Sinks:        []SinkConfig{{Type: "file", Format: "json", File: &FileSinkConfig{Path: path}}},
				Middleware:   []MiddlewareConfig{{Type: "redaction", Enabled: true, Redaction: DefaultRedactionConfig()}},
			}
			if !modern {
				config.Middleware = []MiddlewareConfig{{Name: "redact-secrets", Enabled: true}, {Name: "redact-pii", Enabled: true}}
			}
			logger, err := New(config)
			if err != nil {
				t.Fatal(err)
			}
			child := logger.WithFields(map[string]any{"token": "bound-canary", "contact": "static@example.com"}).WithError(errors.New("error@example.com"))
			for range 2 {
				child.Info("test", zap.Int("count", 42))
			}
			if err := child.Sync(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(lines) != 2 {
				t.Fatalf("got %d lines", len(lines))
			}
			for _, line := range lines {
				result := assertRedactedOutput(t, line, "static-canary", "nested-static", "bound-canary", "static@example.com", "error@example.com")
				if result["password"] != "[REDACTED]" || result["token"] != "[REDACTED]" || result["count"] != float64(42) {
					t.Errorf("unexpected fields: %v", result)
				}
			}
			if count := collector.CountMetricsByName(metrics.LoggingEmitCount); count != 2 {
				t.Errorf("telemetry count = %d", count)
			}
		})
	}
}

func TestRedactionOutputPreservesTypedEncoding(t *testing.T) {
	middleware, err := NewRedactionMiddleware(DefaultRedactionConfig(), 10)
	if err != nil {
		t.Fatal(err)
	}
	logger, buffer := redactionOutputLogger(t, middleware)
	now := time.Date(2026, 11, 11, 12, 34, 56, 123, time.UTC)
	fields := []zap.Field{
		zap.Int("integer", 42), zap.Uint64("large", ^uint64(0)),
		zap.Time("time", now), zap.Duration("duration", 1500*time.Millisecond),
		zap.Binary("binary", []byte{0, 1, 255}), zap.ByteString("bytes", []byte("text")),
		zap.Complex128("complex", complex(1, 2)), zap.Float32("float", 1.25),
		zap.Int("requestId", 7), zap.String("error", "ordinary error"),
		zap.Times("times", []time.Time{now}), zap.Durations("durations", []time.Duration{time.Second}),
		zap.Object("object", zapcore.ObjectMarshalerFunc(func(e zapcore.ObjectEncoder) error {
			e.AddTime("time", now)
			e.AddDuration("duration", time.Second)
			return nil
		})),
		zap.Reflect("reflected", map[string]any{"time": now, "duration": time.Second, "large": ^uint64(0)}),
	}
	plain := new(bytes.Buffer)
	encoder := zapcore.NewJSONEncoder(zapcore.EncoderConfig{
		MessageKey: "message", EncodeTime: zapcore.RFC3339NanoTimeEncoder, EncodeDuration: zapcore.StringDurationEncoder,
	})
	zap.New(zapcore.NewCore(encoder, zapcore.AddSync(plain), zapcore.DebugLevel)).Info("test", fields...)
	var expected map[string]json.RawMessage
	if err := json.Unmarshal(plain.Bytes(), &expected); err != nil {
		t.Fatal(err)
	}
	for _, bound := range []bool{false, true} {
		buffer.Reset()
		if bound {
			logger.With(fields...).Info("test")
		} else {
			logger.Info("test", fields...)
		}
		assertUniqueJSONKeys(t, buffer.String())
		var actual map[string]json.RawMessage
		if err := json.Unmarshal(buffer.Bytes(), &actual); err != nil {
			t.Fatal(err)
		}
		delete(actual, "correlationId")
		for key, value := range expected {
			// Objects may reorder keys; compare their lossless JSON values.
			decode := func(raw json.RawMessage) any {
				decoder := json.NewDecoder(bytes.NewReader(raw))
				decoder.UseNumber()
				var value any
				if err := decoder.Decode(&value); err != nil {
					t.Fatal(err)
				}
				return value
			}
			if !reflect.DeepEqual(decode(value), decode(actual[key])) {
				t.Errorf("bound=%v %s: want %s, got %s", bound, key, value, actual[key])
			}
		}
		if len(expected) != len(actual) {
			t.Errorf("unexpected fields: %v", actual)
		}
	}
}

func TestRedactionOutputReservedKeysAndEnvelopeChanges(t *testing.T) {
	mutator := outputMiddleware{process: func(e *LogEvent) *LogEvent {
		switch e.Message {
		case "remove":
			e.Error = nil
		case "replace":
			e.Error.Message = "processed"
		case "context":
			e.Context["error"] = "context-override"
		}
		return e
	}}
	logger, buffer := redactionOutputLogger(t, mutator)
	objectCalls := 0
	logger = logger.With(zap.Object("error", zapcore.ObjectMarshalerFunc(func(e zapcore.ObjectEncoder) error {
		objectCalls++
		e.AddString("message", "original-error")
		e.AddDuration("extra", time.Second)
		return nil
	})))
	for _, message := range []string{"unchanged", "replace", "remove", "context"} {
		buffer.Reset()
		logger.Info(message, zap.String("message", "conflicting-message"), zap.String("severity", "conflicting-severity"))
		result := assertRedactedOutput(t, buffer.String(), "conflicting-message", "conflicting-severity")
		switch message {
		case "remove":
			if result["error"] != nil {
				t.Error("removed error restored")
			}
		case "context":
			if result["error"] != "context-override" {
				t.Error("context override lost")
			}
		default:
			errorValue := result["error"].(map[string]any)
			if message == "unchanged" && (errorValue["message"] != "original-error" || errorValue["extra"] != "1s") {
				t.Errorf("unchanged error altered: %v", result)
			}
			if message == "replace" && errorValue["message"] != "processed" {
				t.Errorf("error change lost: %v", result)
			}
		}
	}
	if objectCalls != 1 {
		t.Errorf("object called %d times", objectCalls)
	}
}

type changingJSON struct{ calls int }

func (m *changingJSON) MarshalJSON() ([]byte, error) {
	m.calls++
	return []byte(fmt.Sprintf(`{"value":"canary-json-%d","password":"json-secret"}`, m.calls)), nil
}

type changingScalarJSON struct{ calls int }

func (m *changingScalarJSON) MarshalJSON() ([]byte, error) {
	m.calls++
	if m.calls == 1 {
		return []byte(`"visible"`), nil
	}
	return []byte(`"canary-reflected"`), nil
}

type changingStringer struct{ calls int }

func (m *changingStringer) String() string {
	m.calls++
	if m.calls == 1 {
		return "visible"
	}
	return "canary-stringer"
}

func TestRedactionOutputUnchangedMarshalersAreNotReevaluated(t *testing.T) {
	for _, bound := range []bool{false, true} {
		t.Run(fmt.Sprint(bound), func(t *testing.T) {
			middleware, err := NewRedactionMiddleware(&RedactionConfig{Patterns: []string{`canary-[a-z]+`}}, 10)
			if err != nil {
				t.Fatal(err)
			}
			logger, buffer := redactionOutputLogger(t, middleware)
			objectCalls, arrayCalls := 0, 0
			jsonValue := &changingScalarJSON{}
			stringValue := &changingStringer{}
			fields := []zap.Field{
				zap.Object("object", zapcore.ObjectMarshalerFunc(func(e zapcore.ObjectEncoder) error {
					objectCalls++
					value := "visible"
					if objectCalls > 1 {
						value = "canary-object"
					}
					e.AddString("value", value)
					return nil
				})),
				zap.Array("array", zapcore.ArrayMarshalerFunc(func(e zapcore.ArrayEncoder) error {
					arrayCalls++
					value := "visible"
					if arrayCalls > 1 {
						value = "canary-array"
					}
					e.AppendString(value)
					return nil
				})),
				zap.Reflect("reflected", jsonValue), zap.Stringer("stringer", stringValue),
			}
			if bound {
				logger = logger.With(fields...)
				fields = nil
				logger.Info("test")
			}
			logger.Info("test", fields...)
			if objectCalls != 1 || arrayCalls != 1 || jsonValue.calls != 1 || stringValue.calls != 1 {
				t.Errorf("marshalers reevaluated: object=%d array=%d reflected=%d stringer=%d", objectCalls, arrayCalls, jsonValue.calls, stringValue.calls)
			}
			for _, line := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
				result := assertRedactedOutput(t, line, "canary-")
				if result["object"].(map[string]any)["value"] != "visible" || result["array"].([]any)[0] != "visible" || result["reflected"] != "visible" || result["stringer"] != "visible" {
					t.Errorf("snapshot changed: %v", result)
				}
			}
		})
	}
}

func TestRedactionOutputMaterializesMarshalersOnce(t *testing.T) {
	for _, bound := range []bool{false, true} {
		t.Run(fmt.Sprint(bound), func(t *testing.T) {
			middleware, err := NewRedactionMiddleware(&RedactionConfig{Fields: DefaultRedactionFields, Patterns: []string{`canary-[a-z]+-\d+`}}, 10)
			if err != nil {
				t.Fatal(err)
			}
			logger, buffer := redactionOutputLogger(t, middleware)
			objectCalls, arrayCalls, inlineCalls := 0, 0, 0
			jsonValue := &changingJSON{}
			fields := []zap.Field{
				zap.Object("object", zapcore.ObjectMarshalerFunc(func(e zapcore.ObjectEncoder) error {
					objectCalls++
					e.AddString("value", fmt.Sprintf("canary-object-%d", objectCalls))
					e.AddString("password", "object-secret")
					e.AddString("duplicate", "overwritten-secret")
					e.AddString("duplicate", "last")
					e.AddTime("time", time.Unix(0, 0).UTC())
					return nil
				})),
				zap.Array("array", zapcore.ArrayMarshalerFunc(func(e zapcore.ArrayEncoder) error {
					arrayCalls++
					e.AppendString(fmt.Sprintf("canary-array-%d", arrayCalls))
					e.AppendDuration(time.Second)
					return e.AppendObject(zapcore.ObjectMarshalerFunc(func(e zapcore.ObjectEncoder) error { e.AddString("token", "array-secret"); return nil }))
				})),
				zap.Inline(zapcore.ObjectMarshalerFunc(func(e zapcore.ObjectEncoder) error {
					inlineCalls++
					e.AddString("inline", fmt.Sprintf("canary-inline-%d", inlineCalls))
					return nil
				})),
				zap.Reflect("json", jsonValue),
			}
			if bound {
				logger = logger.With(fields...)
				fields = nil
			}
			for range 2 {
				logger.Info("test", fields...)
			}
			want := 2
			if bound {
				want = 1
			}
			if objectCalls != want || arrayCalls != want || inlineCalls != want || jsonValue.calls != want {
				t.Errorf("calls: object=%d array=%d inline=%d json=%d, want %d", objectCalls, arrayCalls, inlineCalls, jsonValue.calls, want)
			}
			for _, line := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
				result := assertRedactedOutput(t, line, "canary-", "object-secret", "overwritten-secret", "array-secret", "json-secret")
				if result["array"].([]any)[1] != "1s" {
					t.Errorf("array duration lost encoding: %v", result["array"])
				}
				if result["object"].(map[string]any)["time"] != "1970-01-01T00:00:00Z" {
					t.Errorf("object time lost encoding: %v", result["object"])
				}
			}
		})
	}
}

type outputMiddleware struct{ process func(*LogEvent) *LogEvent }

func (m outputMiddleware) Process(e *LogEvent) *LogEvent { return m.process(e) }
func (m outputMiddleware) Name() string                  { return "output-test" }
func (m outputMiddleware) Order() int                    { return 20 }

func TestRedactionOutputHonorsPipelineAndIsolation(t *testing.T) {
	redaction, err := NewRedactionMiddleware(DefaultRedactionConfig(), 10)
	if err != nil {
		t.Fatal(err)
	}
	mutator := outputMiddleware{process: func(e *LogEvent) *LogEvent {
		if e.Message == "drop" {
			return nil
		}
		delete(e.Context, "remove")
		e.Context["replace"] = "transformed"
		cfg := e.Context["cfg"].(map[string]any)
		cfg["count"] = cfg["count"].(json.Number).String() + "!"
		delete(cfg, "remove")
		e.RequestID = "processed-request"
		e.TraceID = ""
		return e
	}}
	logger, buffer := redactionOutputLogger(t, redaction, mutator)
	input := map[string]any{"count": 1, "remove": "nested-remove", "secret": "nested-secret"}
	parent := logger.With(zap.Any("cfg", input), zap.String("replace", "original"), zap.String("remove", "bound-remove"))
	left := parent.With(zap.String("child", "left"), zap.String("token", "left-secret"))
	right := parent.With(zap.String("child", "right"), zap.String("token", "right-secret"))
	left.Info("drop")
	if buffer.Len() != 0 {
		t.Fatal("dropped event was written")
	}
	var wg sync.WaitGroup
	for _, logger := range []*zap.Logger{parent, left, right} {
		wg.Add(1)
		go func(logger *zap.Logger) {
			defer wg.Done()
			for range 20 {
				logger.Info("test", zap.String("request_id", "original-request"), zap.String("traceId", "removed-trace"))
			}
		}(logger)
	}
	wg.Wait()
	lines := strings.Split(strings.TrimSpace(buffer.String()), "\n")
	if len(lines) != 60 {
		t.Fatalf("got %d lines", len(lines))
	}
	children := map[any]int{}
	for _, line := range lines {
		result := assertRedactedOutput(t, line, "nested-remove", "nested-secret", "bound-remove", "left-secret", "right-secret", "original", "removed-trace")
		if result["replace"] != "transformed" || result["requestId"] != "processed-request" {
			t.Errorf("transform lost: %v", result)
		}
		if result["cfg"].(map[string]any)["count"] != "1!" {
			t.Errorf("mutation leaked across events: %v", result)
		}
		children[result["child"]]++
		if result["child"] == nil && result["token"] != nil {
			t.Error("child field leaked to parent")
		}
	}
	if children[nil] != 20 || children["left"] != 20 || children["right"] != 20 {
		t.Errorf("child isolation: %v", children)
	}
	if input["count"] != 1 || input["secret"] != "nested-secret" || input["remove"] != "nested-remove" {
		t.Errorf("input mutated: %v", input)
	}
}

func TestRedactionOutputBoundNamespaces(t *testing.T) {
	middleware, err := NewRedactionMiddleware(DefaultRedactionConfig(), 10)
	if err != nil {
		t.Fatal(err)
	}
	logger, buffer := redactionOutputLogger(t, middleware)
	parent := logger.With(zap.Namespace("scope"), zap.String("password", "bound-secret"))
	child := parent.With(zap.String("token", "child-secret"))
	child.Info("child", zap.String("password", "call-secret"), zap.String("label", "child"))
	parent.Info("parent", zap.String("label", "parent"))
	logger.Info("root", zap.String("label", "root"))
	lines := strings.Split(strings.TrimSpace(buffer.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines", len(lines))
	}
	for i, line := range lines {
		result := assertRedactedOutput(t, line, "bound-secret", "child-secret", "call-secret")
		if i < 2 {
			scope := result["scope"].(map[string]any)
			if scope["password"] != "[REDACTED]" {
				t.Errorf("namespace not redacted: %v", result)
			}
			if i == 1 && scope["token"] != nil {
				t.Error("child namespace leaked")
			}
			if result["correlationId"] == nil || result["redactionFlags"] == nil {
				t.Errorf("metadata nested in namespace: %v", result)
			}
		} else if result["scope"] != nil {
			t.Error("namespace leaked to root")
		}
	}
}
