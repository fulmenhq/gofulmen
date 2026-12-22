package logging

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/fulmenhq/gofulmen/telemetry"
	"github.com/fulmenhq/gofulmen/telemetry/metrics"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

// Logger wraps zap with Fulmen configuration and middleware
type Logger struct {
	zap             *zap.Logger
	config          *LoggerConfig
	atomicLevel     zap.AtomicLevel
	staticFields    map[string]any
	pipeline        *MiddlewarePipeline
	telemetrySystem interface{}
	inTelemetry     bool
}

// New creates a new logger from configuration
func New(config *LoggerConfig) (*Logger, error) {
	if config == nil {
		return nil, fmt.Errorf("config cannot be nil")
	}

	// Initialize profile-specific defaults FIRST
	if err := initializeProfileDefaults(config); err != nil {
		return nil, fmt.Errorf("profile initialization failed: %w", err)
	}

	// Load and enforce policy if specified
	if config.PolicyFile != "" {
		policy, err := LoadPolicy(config.PolicyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load policy: %w", err)
		}
		if err := EnforcePolicy(config, policy, config.Environment, ""); err != nil {
			return nil, fmt.Errorf("policy enforcement failed: %w", err)
		}
	}

	// Validate profile requirements AFTER defaults applied
	// Filter to only enabled middleware for validation
	enabledMiddleware := make([]MiddlewareConfig, 0, len(config.Middleware))
	for _, mw := range config.Middleware {
		if mw.Enabled {
			enabledMiddleware = append(enabledMiddleware, mw)
		}
	}

	throttlingEnabled := config.Throttling != nil && config.Throttling.Enabled
	policyEnabled := config.PolicyFile != ""
	errs := ValidateProfileRequirements(
		config.Profile,
		config.Sinks,
		enabledMiddleware, // Only validate enabled middleware
		"",                // format not used in current implementation
		throttlingEnabled,
		policyEnabled,
	)
	if len(errs) > 0 {
		return nil, fmt.Errorf("profile requirements validation failed: %v", errs[0])
	}

	// Build middleware pipeline
	pipeline, err := buildMiddlewarePipeline(config)
	if err != nil {
		return nil, fmt.Errorf("failed to build middleware pipeline: %w", err)
	}

	// Parse default level
	level := ParseSeverity(config.DefaultLevel).ToZapLevel()
	atomicLevel := zap.NewAtomicLevelAt(level)

	// Build encoder config
	encoderConfig := zapcore.EncoderConfig{
		TimeKey:        "timestamp",
		LevelKey:       "severity",
		NameKey:        "logger",
		MessageKey:     "message",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    severityEncoder,
		EncodeTime:     zapcore.RFC3339NanoTimeEncoder,
		EncodeDuration: zapcore.StringDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}

	// Build cores for each sink
	var cores []zapcore.Core
	for _, sinkConfig := range config.Sinks {
		core, err := buildCore(sinkConfig, encoderConfig, atomicLevel)
		if err != nil {
			return nil, fmt.Errorf("failed to build sink %s: %w", sinkConfig.Type, err)
		}
		cores = append(cores, core)
	}

	// Combine cores
	core := zapcore.NewTee(cores...)

	// Wrap core with telemetry if enabled
	if config.EnableTelemetry && config.TelemetrySystem != nil {
		core = &telemetryCore{
			Core:            core,
			config:          config,
			telemetrySystem: config.TelemetrySystem,
		}
	}

	// Wrap core with middleware pipeline if present
	if pipeline != nil && len(pipeline.middleware) > 0 {
		core = &middlewareCore{
			Core:            core,
			pipeline:        pipeline,
			config:          config,
			telemetrySystem: config.TelemetrySystem,
		}
	}

	// Build logger options
	opts := []zap.Option{
		zap.AddCaller(),
	}

	if config.EnableStacktrace {
		opts = append(opts, zap.AddStacktrace(zapcore.ErrorLevel))
	}

	// Add static fields
	if len(config.StaticFields) > 0 {
		fields := make([]zap.Field, 0, len(config.StaticFields))
		for k, v := range config.StaticFields {
			fields = append(fields, zap.Any(k, v))
		}
		opts = append(opts, zap.Fields(fields...))
	}

	// Always add service field
	opts = append(opts, zap.Fields(
		zap.String("service", config.Service),
	))

	// Add environment if specified
	if config.Environment != "" {
		opts = append(opts, zap.Fields(
			zap.String("environment", config.Environment),
		))
	}

	// Create zap logger
	zapLogger := zap.New(core, opts...)

	return &Logger{
		zap:             zapLogger,
		config:          config,
		atomicLevel:     atomicLevel,
		staticFields:    config.StaticFields,
		pipeline:        pipeline,
		telemetrySystem: config.TelemetrySystem,
		inTelemetry:     false,
	}, nil
}

// NewCLI creates a logger configured for CLI applications (stderr only)
func NewCLI(serviceName string) (*Logger, error) {
	config := &LoggerConfig{
		DefaultLevel: "INFO",
		Service:      serviceName,
		Environment:  "cli",
		Sinks: []SinkConfig{
			{
				Type:   "console",
				Format: "console",
				Console: &ConsoleSinkConfig{
					Stream:   "stderr",
					Colorize: true,
				},
			},
		},
		EnableCaller:     false,
		EnableStacktrace: true,
	}
	return New(config)
}

// buildCore creates a zapcore.Core for a sink configuration
func buildCore(sinkConfig SinkConfig, encoderConfig zapcore.EncoderConfig, defaultLevel zap.AtomicLevel) (zapcore.Core, error) {
	// Determine encoder
	var encoder zapcore.Encoder
	switch sinkConfig.Format {
	case "json":
		encoder = zapcore.NewJSONEncoder(encoderConfig)
	case "console", "text":
		encoder = zapcore.NewConsoleEncoder(encoderConfig)
	default:
		encoder = zapcore.NewJSONEncoder(encoderConfig)
	}

	// Determine writer
	var writer zapcore.WriteSyncer
	switch sinkConfig.Type {
	case "console":
		writer = buildConsoleWriter(sinkConfig)
	case "file":
		w, err := buildFileWriter(sinkConfig)
		if err != nil {
			return nil, err
		}
		writer = w
	default:
		return nil, fmt.Errorf("unsupported sink type: %s", sinkConfig.Type)
	}

	// Determine level for this sink
	level := defaultLevel
	if sinkConfig.Level != "" {
		sinkLevel := ParseSeverity(sinkConfig.Level).ToZapLevel()
		level = zap.NewAtomicLevelAt(sinkLevel)
	}

	return zapcore.NewCore(encoder, writer, level), nil
}

// buildConsoleWriter creates a writer for console sink
func buildConsoleWriter(sinkConfig SinkConfig) zapcore.WriteSyncer {
	// Always stderr (enforced by schema validation)
	return zapcore.AddSync(os.Stderr)
}

// buildFileWriter creates a writer for file sink with rotation
func buildFileWriter(sinkConfig SinkConfig) (zapcore.WriteSyncer, error) {
	if sinkConfig.File == nil {
		return nil, fmt.Errorf("file sink requires file configuration")
	}

	lumber := &lumberjack.Logger{
		Filename:   sinkConfig.File.Path,
		MaxSize:    sinkConfig.File.MaxSize,    // MB
		MaxAge:     sinkConfig.File.MaxAge,     // days
		MaxBackups: sinkConfig.File.MaxBackups, // number of backups
		Compress:   sinkConfig.File.Compress,
	}

	return zapcore.AddSync(lumber), nil
}

// severityEncoder encodes levels as Fulmen severity strings
func severityEncoder(l zapcore.Level, enc zapcore.PrimitiveArrayEncoder) {
	var severity string
	switch l {
	case zapcore.DebugLevel:
		severity = "DEBUG"
	case zapcore.InfoLevel:
		severity = "INFO"
	case zapcore.WarnLevel:
		severity = "WARN"
	case zapcore.ErrorLevel:
		severity = "ERROR"
	case zapcore.DPanicLevel, zapcore.PanicLevel, zapcore.FatalLevel:
		severity = "FATAL"
	default:
		severity = "INFO"
	}
	enc.AppendString(severity)
}

// Core logging methods

// Trace logs at TRACE level
func (l *Logger) Trace(msg string, fields ...zap.Field) {
	// Zap doesn't have TRACE, use DEBUG
	l.zap.Debug(msg, fields...)
}

// Debug logs at DEBUG level
func (l *Logger) Debug(msg string, fields ...zap.Field) {
	l.zap.Debug(msg, fields...)
}

// Info logs at INFO level
func (l *Logger) Info(msg string, fields ...zap.Field) {
	l.zap.Info(msg, fields...)
}

// Warn logs at WARN level
func (l *Logger) Warn(msg string, fields ...zap.Field) {
	l.zap.Warn(msg, fields...)
}

// Error logs at ERROR level
func (l *Logger) Error(msg string, fields ...zap.Field) {
	l.zap.Error(msg, fields...)
}

// Fatal logs at FATAL level and terminates
func (l *Logger) Fatal(msg string, fields ...zap.Field) {
	l.zap.Fatal(msg, fields...)
}

// WithFields returns a logger with additional fields
func (l *Logger) WithFields(fields map[string]any) *Logger {
	zapFields := make([]zap.Field, 0, len(fields))
	for k, v := range fields {
		zapFields = append(zapFields, zap.Any(k, v))
	}

	return &Logger{
		zap:             l.zap.With(zapFields...),
		config:          l.config,
		atomicLevel:     l.atomicLevel,
		staticFields:    l.staticFields,
		pipeline:        l.pipeline,
		telemetrySystem: l.telemetrySystem,
		inTelemetry:     l.inTelemetry,
	}
}

// WithError returns a logger with error information
func (l *Logger) WithError(err error) *Logger {
	return &Logger{
		zap: l.zap.With(
			zap.Error(err),
		),
		config:          l.config,
		atomicLevel:     l.atomicLevel,
		staticFields:    l.staticFields,
		pipeline:        l.pipeline,
		telemetrySystem: l.telemetrySystem,
		inTelemetry:     l.inTelemetry,
	}
}

// WithComponent returns a logger with component field
func (l *Logger) WithComponent(component string) *Logger {
	return &Logger{
		zap: l.zap.With(
			zap.String("component", component),
		),
		config:          l.config,
		atomicLevel:     l.atomicLevel,
		staticFields:    l.staticFields,
		pipeline:        l.pipeline,
		telemetrySystem: l.telemetrySystem,
		inTelemetry:     l.inTelemetry,
	}
}

// WithContext extracts trace information from context
func (l *Logger) WithContext(ctx context.Context) *Logger {
	// Extract trace/span IDs if available (placeholder for future tracing integration)
	// For now, just return the logger
	return l
}

// Sync flushes any buffered log entries
func (l *Logger) Sync() error {
	return l.zap.Sync()
}

// SetLevel dynamically changes the log level
func (l *Logger) SetLevel(severity Severity) {
	l.atomicLevel.SetLevel(severity.ToZapLevel())
}

// GetLevel returns the current log level
func (l *Logger) GetLevel() Severity {
	zapLevel := l.atomicLevel.Level()

	switch zapLevel {
	case zapcore.DebugLevel:
		return DEBUG
	case zapcore.InfoLevel:
		return INFO
	case zapcore.WarnLevel:
		return WARN
	case zapcore.ErrorLevel:
		return ERROR
	case zapcore.FatalLevel:
		return FATAL
	default:
		return INFO
	}
}

// Named returns a logger with the specified name
func (l *Logger) Named(name string) *Logger {
	return &Logger{
		zap:             l.zap.Named(name),
		config:          l.config,
		atomicLevel:     l.atomicLevel,
		staticFields:    l.staticFields,
		pipeline:        l.pipeline,
		telemetrySystem: l.telemetrySystem,
		inTelemetry:     l.inTelemetry,
	}
}

// initializeProfileDefaults applies profile-specific defaults and validations
func initializeProfileDefaults(config *LoggerConfig) error {
	switch config.Profile {
	case ProfileSimple:
		return initializeSimpleProfile(config)
	case ProfileStructured:
		return initializeStructuredProfile(config)
	case ProfileEnterprise:
		return initializeEnterpriseProfile(config)
	case ProfileCustom:
		return initializeCustomProfile(config)
	default:
		// Default to SIMPLE if not specified
		config.Profile = ProfileSimple
		return initializeSimpleProfile(config)
	}
}

// initializeSimpleProfile ensures console sink is present
func initializeSimpleProfile(config *LoggerConfig) error {
	// Ensure at least one console sink exists
	hasConsole := false
	for _, sink := range config.Sinks {
		if sink.Type == "console" {
			hasConsole = true
			break
		}
	}

	if !hasConsole {
		// Add default console sink
		config.Sinks = append(config.Sinks, SinkConfig{
			Type:   "console",
			Format: "console",
			Console: &ConsoleSinkConfig{
				Stream:   "stderr",
				Colorize: false,
			},
		})
	}

	return nil
}

// initializeStructuredProfile validates sinks are present and adds correlation
func initializeStructuredProfile(config *LoggerConfig) error {
	if len(config.Sinks) == 0 {
		return fmt.Errorf("STRUCTURED profile requires at least one sink")
	}

	// Ensure correlation middleware is present
	hasCorrelation := false
	for _, mw := range config.Middleware {
		// Check both new Type field and legacy Name field
		mwType := mw.Type
		if mwType == "" {
			mwType = mw.Name
		}
		if mwType == "correlation" {
			hasCorrelation = true
			break
		}
	}

	if !hasCorrelation {
		config.Middleware = append(config.Middleware, MiddlewareConfig{
			Type:     "correlation",
			Enabled:  true,
			Priority: 20, // Crucible recommended (line 351)
		})
	}

	return nil
}

// initializeEnterpriseProfile validates middleware and throttling are configured
func initializeEnterpriseProfile(config *LoggerConfig) error {
	if len(config.Sinks) == 0 {
		return fmt.Errorf("ENTERPRISE profile requires at least one sink")
	}

	if len(config.Middleware) == 0 {
		return fmt.Errorf("ENTERPRISE profile requires middleware configuration")
	}

	if config.Throttling == nil || !config.Throttling.Enabled {
		return fmt.Errorf("ENTERPRISE profile requires throttling to be enabled")
	}

	return nil
}

// initializeCustomProfile is a no-op - accepts any configuration
func initializeCustomProfile(config *LoggerConfig) error {
	return nil
}

// buildMiddlewarePipeline constructs the middleware pipeline from config
func buildMiddlewarePipeline(config *LoggerConfig) (*MiddlewarePipeline, error) {
	var middleware []Middleware

	// Add configured middleware
	for _, mwConfig := range config.Middleware {
		if !mwConfig.Enabled {
			continue
		}

		// Determine middleware type (support both old Name field and new Type field)
		mwType := mwConfig.Type
		if mwType == "" {
			mwType = mwConfig.Name // Backward compatibility
		}

		// Get priority (support both old Order and new Priority)
		priority := mwConfig.Priority
		if priority == 0 && mwConfig.Order > 0 {
			priority = mwConfig.Order // Backward compatibility
		}

		var mw Middleware
		var err error

		// Handle new schema-based middleware types
		switch mwType {
		case "redaction":
			// Use new schema-based redaction middleware
			mw, err = NewRedactionMiddleware(mwConfig.Redaction, priority)
		default:
			// Fall back to old registry-based system for compatibility
			cfg := mwConfig.Config
			if cfg == nil {
				cfg = make(map[string]any)
			}
			// Add priority to config for old middleware
			if priority > 0 {
				cfg["priority"] = priority
			}
			mw, err = DefaultRegistry().Create(mwType, cfg)
		}

		if err != nil {
			return nil, fmt.Errorf("failed to create middleware %s: %w", mwType, err)
		}

		// Override priority if specified and not already handled
		if priority > 0 && mw.Order() != priority {
			mw = &middlewareOrderOverride{
				Middleware: mw,
				order:      priority,
			}
		}

		middleware = append(middleware, mw)
	}

	// Add throttling middleware if enabled
	if config.Throttling != nil && config.Throttling.Enabled {
		throttleConfig := map[string]any{
			"maxRate":    config.Throttling.MaxRate,
			"burstSize":  config.Throttling.BurstSize,
			"dropPolicy": config.Throttling.DropPolicy,
		}
		mw, err := DefaultRegistry().Create("throttle", throttleConfig)
		if err != nil {
			return nil, fmt.Errorf("failed to create throttling middleware: %w", err)
		}
		middleware = append(middleware, mw)
	}

	return NewMiddlewarePipeline(middleware), nil
}

// middlewareOrderOverride wraps a middleware to override its Order() method
type middlewareOrderOverride struct {
	Middleware
	order int
}

func (m *middlewareOrderOverride) Order() int {
	return m.order
}

// telemetryCore wraps a zapcore.Core to emit telemetry metrics
type telemetryCore struct {
	zapcore.Core
	config          *LoggerConfig
	telemetrySystem interface{}
}

// Write emits telemetry metrics for log events
func (c *telemetryCore) Write(entry zapcore.Entry, fields []zapcore.Field) error {
	startTime := time.Now()
	var telemetrySys *telemetry.System
	shouldEmitMetrics := false

	if c.config.EnableTelemetry && c.telemetrySystem != nil {
		if sys, ok := c.telemetrySystem.(*telemetry.System); ok {
			telemetrySys = sys
			shouldEmitMetrics = true
		}
	}

	defer func() {
		if shouldEmitMetrics && telemetrySys != nil {
			duration := time.Since(startTime)
			_ = telemetrySys.Histogram(metrics.LoggingEmitLatencyMs, duration, map[string]string{
				metrics.TagComponent: "logging",
				metrics.TagSeverity:  entry.Level.String(),
			})
		}
	}()

	if shouldEmitMetrics && telemetrySys != nil {
		_ = telemetrySys.Counter(metrics.LoggingEmitCount, 1, map[string]string{
			metrics.TagComponent: "logging",
			metrics.TagSeverity:  entry.Level.String(),
		})
	}

	return c.Core.Write(entry, fields)
}

// With adds fields to the core (pass through)
func (c *telemetryCore) With(fields []zapcore.Field) zapcore.Core {
	return &telemetryCore{
		Core:            c.Core.With(fields),
		config:          c.config,
		telemetrySystem: c.telemetrySystem,
	}
}

// Check determines if the entry should be logged
func (c *telemetryCore) Check(entry zapcore.Entry, checkedEntry *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if !c.Enabled(entry.Level) {
		return checkedEntry
	}
	return checkedEntry.AddCore(entry, c)
}

// middlewareCore wraps a zapcore.Core to execute middleware pipeline
type middlewareCore struct {
	zapcore.Core
	pipeline        *MiddlewarePipeline
	config          *LoggerConfig
	telemetrySystem interface{}
	bound           *fieldSnapshot
}

// Write executes middleware pipeline and writes enriched/filtered events
func (c *middlewareCore) Write(entry zapcore.Entry, fields []zapcore.Field) error {
	snapshot := newFieldSnapshot()
	snapshot.redactDiagnostics = c.pipeline.hasRedaction()
	if c.bound != nil {
		snapshot = c.bound.clone()
	}
	snapshot.addFields(fields)
	values := snapshot.values()
	event := newLogEventFromValues(entry, values, c.config)

	processedEvent := c.pipeline.processFields(event, values, snapshot)

	if processedEvent == nil {
		return nil
	}

	if processedEvent.Message != entry.Message {
		entry.Message = processedEvent.Message
	}

	enrichedFields := eventToZapFields(processedEvent, snapshot)

	return c.Core.Write(entry, enrichedFields)
}

// With snapshots bound fields without sending them to the inner core. They
// participate in the full pipeline on every write, alongside call-site fields.
func (c *middlewareCore) With(fields []zapcore.Field) zapcore.Core {
	bound := newFieldSnapshot()
	bound.redactDiagnostics = c.pipeline.hasRedaction()
	if c.bound != nil {
		bound = c.bound.clone()
	}
	bound.addFields(fields)
	return &middlewareCore{
		Core:            c.Core,
		pipeline:        c.pipeline,
		config:          c.config,
		telemetrySystem: c.telemetrySystem,
		bound:           bound,
	}
}

// Check determines if the entry should be logged and ensures middleware executes
func (c *middlewareCore) Check(entry zapcore.Entry, checkedEntry *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if !c.Enabled(entry.Level) {
		return checkedEntry
	}
	return checkedEntry.AddCore(entry, c)
}

// eventToZapFields converts processed LogEvent back to zap fields
func eventToZapFields(event *LogEvent, snapshot *fieldSnapshot) []zapcore.Field {
	// The processed event is authoritative: original fields may only supply
	// encoding information, never restore removed or transformed values.
	values := make(map[string]any, len(event.Context)+10)

	// The bridge reconciles envelope changes at each middleware boundary.
	// Never recover an error tree (or any other value) from the input snapshot.
	// Preserve caller-supplied envelope alias spellings (e.g., trace_id) alongside
	// their canonical envelope names (e.g., traceId), both from processed values.
	for _, key := range sortedFieldKeys(event.Context) {
		val := event.Context[key]
		values[key] = val
		if canonical := canonicalEnvelopeKey(key); canonical != key {
			if _, exists := event.Context[canonical]; !exists {
				values[canonical] = val
			}
		}
	}

	// Add redaction flags if present (for observability)
	if len(event.RedactionFlags) > 0 {
		values["redactionFlags"] = event.RedactionFlags
	}
	// These keys belong to the entry encoder, not the structured field set.
	// Emitting caller fields with the same names would recreate duplicate keys.
	for _, key := range []string{"timestamp", "severity", "logger", "message", "stacktrace"} {
		delete(values, key)
	}

	return snapshot.fieldsFor(values)
}
