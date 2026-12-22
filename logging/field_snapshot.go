package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// fieldSnapshot captures encoder operations, not user marshalers. Middleware
// receives a separate value tree; unchanged fields retain their zap encoding.
// Replaying a snapshot never calls an application marshaler a second time.
type fieldSnapshot struct {
	fields            map[string]capturedField
	path              []string
	redactDiagnostics bool
	inMarshaler       bool // capture-time only; never shared with a write
}

type capturedField struct {
	field           zap.Field
	value           any
	family          *errorFieldFamily
	marshalerOutput bool
}

// zap synthesizes key+"Error" from returned errors. Those diagnostic keys do
// not inherit the original field's redaction policy. When built-in redaction
// is active, substitute a content-free error (including for JSON failures).
var errFieldEncoding = errors.New("log field encoding failed")

// marshalerObjectEncoder reserves zap's diagnostic string-key suffix only when
// built-in redaction is active. A nested Inline(field).AddTo(enc) writes
// its error directly via AddString, without returning it to our AddObject.
// The ObjectEncoder API provides no provenance: that write is indistinguishable
// from an explicit application AddString with the same key. Consequently BOTH
// are sanitized here. Ordinary call-site fields and reflected-map properties
// do not pass through this wrapper and retain their values/policy behavior.
// This is not general error-content detection: application values under other
// keys still require the configured key/value redaction policy.
type marshalerObjectEncoder struct {
	zapcore.ObjectEncoder
}

func (e marshalerObjectEncoder) AddString(key, value string) {
	if strings.HasSuffix(key, "Error") {
		value = errFieldEncoding.Error()
	}
	e.ObjectEncoder.AddString(key, value)
}

func safeFieldError(err error, redact bool) error {
	if err != nil && redact {
		return errFieldEncoding
	}
	return err
}

func (s *fieldSnapshot) marshalerEncoder() zapcore.ObjectEncoder {
	if s.redactDiagnostics {
		return marshalerObjectEncoder{s}
	}
	return s
}

// captureObject marks individual writes, rather than the entire destination
// object: an inline marshaler may share a scope with independent caller fields.
func (s *fieldSnapshot) captureObject(value zapcore.ObjectMarshaler) error {
	previous := s.inMarshaler
	s.inMarshaler = true
	defer func() { s.inMarshaler = previous }()
	return value.MarshalLogObject(s.marshalerEncoder())
}

func newFieldSnapshot() *fieldSnapshot {
	return &fieldSnapshot{fields: make(map[string]capturedField)}
}

func (s *fieldSnapshot) clone() *fieldSnapshot {
	copy := newFieldSnapshot()
	copy.redactDiagnostics = s.redactDiagnostics
	copy.path = append([]string(nil), s.path...)
	for key, value := range s.fields {
		if object, ok := value.field.Interface.(*fieldSnapshot); ok {
			value.field.Interface = object.clone()
		}
		copy.fields[key] = value
	}
	return copy
}

func (s *fieldSnapshot) current() *fieldSnapshot {
	current := s
	for _, key := range s.path {
		current = current.fields[key].field.Interface.(*fieldSnapshot)
	}
	return current
}

func (s *fieldSnapshot) add(field zap.Field, value any) {
	// Last input wins, as with the event map, without emitting duplicate keys.
	s.current().fields[field.Key] = capturedField{field: field, value: value, marshalerOutput: s.inMarshaler}
}

func (s *fieldSnapshot) addFields(fields []zap.Field) {
	for _, field := range fields {
		// Inline marshalers run directly in Field.AddTo rather than through
		// AddObject, so sanitize their returned diagnostic here as well.
		if field.Type == zapcore.InlineMarshalerType {
			if err := s.captureObject(field.Interface.(zapcore.ObjectMarshaler)); err != nil {
				s.AddString(field.Key+"Error", safeFieldError(err, s.redactDiagnostics).Error())
			}
			continue
		}
		if field.Type == zapcore.ErrorType {
			field.AddTo(errorFamilyEncoder{fieldSnapshot: s, family: &errorFieldFamily{key: field.Key}})
			continue
		}
		if field.Type == zapcore.StringerType && s.redactDiagnostics {
			// Unlike a caller String field, zap can synthesize a panic
			// diagnostic while evaluating a Stringer.
			field.AddTo(fieldDiagnosticEncoder{ObjectEncoder: s, key: field.Key + "Error"})
			continue
		}
		field.AddTo(s)
	}
}

func (f capturedField) decoded() any {
	switch value := f.field.Interface.(type) {
	case *fieldSnapshot:
		return value.values()
	case *arraySnapshot:
		return value.values()
	default:
		return cloneFieldValue(f.value)
	}
}

func (s *fieldSnapshot) values() map[string]any {
	values := make(map[string]any, len(s.fields))
	for key, field := range s.fields {
		values[key] = field.decoded()
	}
	return values
}

// Only detached data reaches middleware, including middleware that mutates
// nested maps or slices in place. Bound snapshots are shared read-only.
func cloneFieldValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		copy := make(map[string]any, len(value))
		for key, item := range value {
			copy[key] = cloneFieldValue(item)
		}
		return copy
	case []any:
		copy := make([]any, len(value))
		for i, item := range value {
			copy[i] = cloneFieldValue(item)
		}
		return copy
	case []string:
		if value == nil {
			return value
		}
		cloned := make([]string, len(value))
		copy(cloned, value)
		return cloned
	case []map[string]any:
		copy := make([]map[string]any, len(value))
		for i, item := range value {
			copy[i] = cloneFieldValue(item).(map[string]any)
		}
		return copy
	case []byte:
		return bytes.Clone(value)
	default:
		return value
	}
}

func sortedFieldKeys[V any](fields map[string]V) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (s *fieldSnapshot) fieldsFor(values map[string]any) []zap.Field {
	fields := make([]zap.Field, 0, len(values))
	for _, key := range sortedFieldKeys(values) {
		value := values[key]
		if original, ok := s.fields[key]; ok {
			if reflect.DeepEqual(original.decoded(), value) {
				fields = append(fields, original.field)
				continue
			}
			if object, ok := original.field.Interface.(*fieldSnapshot); ok {
				if values, ok := value.(map[string]any); ok {
					fields = append(fields, zap.Object(key, replayFields(object.fieldsFor(values))))
					continue
				}
			}
		}
		fields = append(fields, processedField(key, value))
	}
	return fields
}

type replayFields []zap.Field

func (fields replayFields) MarshalLogObject(encoder zapcore.ObjectEncoder) error {
	for _, field := range fields {
		field.AddTo(encoder)
	}
	return nil
}

func (s *fieldSnapshot) MarshalLogObject(encoder zapcore.ObjectEncoder) error {
	for _, key := range sortedFieldKeys(s.fields) {
		s.fields[key].field.AddTo(encoder)
	}
	return nil
}

// Changed composites are replayed recursively so untouched typed children
// (notably time and duration) still use the sink's configured encoders.
func processedField(key string, value any) zap.Field {
	switch value := value.(type) {
	case map[string]any:
		return zap.Object(key, replayFields(newFieldSnapshot().fieldsFor(value)))
	case []any:
		return zap.Array(key, processedArray(value))
	case json.Number:
		return zap.Reflect(key, value)
	default:
		return zap.Any(key, value)
	}
}

// Reflected values must also be materialized once. This exposes typed maps,
// structs and JSON marshalers to redaction without retaining caller-owned data.
func snapshotReflected(value any) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var result any
	err = decoder.Decode(&result)
	return result, err
}

func (s *fieldSnapshot) AddObject(key string, value zapcore.ObjectMarshaler) error {
	object := newFieldSnapshot()
	object.redactDiagnostics = s.redactDiagnostics
	err := object.captureObject(value)
	s.add(zap.Object(key, object), nil)
	return safeFieldError(err, s.redactDiagnostics)
}

func (s *fieldSnapshot) AddArray(key string, value zapcore.ArrayMarshaler) error {
	array := &arraySnapshot{redactDiagnostics: s.redactDiagnostics}
	err := value.MarshalLogArray(array)
	s.add(zap.Array(key, array), nil)
	return safeFieldError(err, s.redactDiagnostics)
}

func (s *fieldSnapshot) AddReflected(key string, value any) error {
	frozen, err := snapshotReflected(value)
	if err != nil {
		return safeFieldError(err, s.redactDiagnostics)
	}
	s.add(zap.Reflect(key, frozen), frozen)
	return nil
}

func (s *fieldSnapshot) OpenNamespace(key string) {
	s.add(zap.Object(key, newFieldSnapshot()), nil)
	s.path = append(s.path, key)
}

func (s *fieldSnapshot) AddBinary(k string, v []byte) { v = bytes.Clone(v); s.add(zap.Binary(k, v), v) }
func (s *fieldSnapshot) AddByteString(k string, v []byte) {
	s.add(zap.ByteString(k, bytes.Clone(v)), string(v))
}
func (s *fieldSnapshot) AddBool(k string, v bool)              { s.add(zap.Bool(k, v), v) }
func (s *fieldSnapshot) AddComplex128(k string, v complex128)  { s.add(zap.Complex128(k, v), v) }
func (s *fieldSnapshot) AddComplex64(k string, v complex64)    { s.add(zap.Complex64(k, v), v) }
func (s *fieldSnapshot) AddDuration(k string, v time.Duration) { s.add(zap.Duration(k, v), v) }
func (s *fieldSnapshot) AddFloat64(k string, v float64)        { s.add(zap.Float64(k, v), v) }
func (s *fieldSnapshot) AddFloat32(k string, v float32)        { s.add(zap.Float32(k, v), v) }
func (s *fieldSnapshot) AddInt(k string, v int)                { s.add(zap.Int(k, v), v) }
func (s *fieldSnapshot) AddInt64(k string, v int64)            { s.add(zap.Int64(k, v), v) }
func (s *fieldSnapshot) AddInt32(k string, v int32)            { s.add(zap.Int32(k, v), v) }
func (s *fieldSnapshot) AddInt16(k string, v int16)            { s.add(zap.Int16(k, v), v) }
func (s *fieldSnapshot) AddInt8(k string, v int8)              { s.add(zap.Int8(k, v), v) }
func (s *fieldSnapshot) AddString(k string, v string)          { s.add(zap.String(k, v), v) }
func (s *fieldSnapshot) AddTime(k string, v time.Time)         { s.add(zap.Time(k, v), v) }
func (s *fieldSnapshot) AddUint(k string, v uint)              { s.add(zap.Uint(k, v), v) }
func (s *fieldSnapshot) AddUint64(k string, v uint64)          { s.add(zap.Uint64(k, v), v) }
func (s *fieldSnapshot) AddUint32(k string, v uint32)          { s.add(zap.Uint32(k, v), v) }
func (s *fieldSnapshot) AddUint16(k string, v uint16)          { s.add(zap.Uint16(k, v), v) }
func (s *fieldSnapshot) AddUint8(k string, v uint8)            { s.add(zap.Uint8(k, v), v) }
func (s *fieldSnapshot) AddUintptr(k string, v uintptr)        { s.add(zap.Uintptr(k, v), v) }

type arraySnapshot struct {
	items             []any
	redactDiagnostics bool
	errorElements     bool
}

func (s *arraySnapshot) values() []any {
	values := make([]any, len(s.items))
	for i, item := range s.items {
		switch item := item.(type) {
		case *fieldSnapshot:
			values[i] = item.values()
		case *arraySnapshot:
			values[i] = item.values()
		default:
			values[i] = cloneFieldValue(item)
		}
	}
	return values
}

func (s *arraySnapshot) MarshalLogArray(encoder zapcore.ArrayEncoder) error {
	return processedArray(s.items).MarshalLogArray(encoder)
}

type processedArray []any

func (values processedArray) MarshalLogArray(e zapcore.ArrayEncoder) error {
	for _, value := range values {
		var err error
		switch v := value.(type) {
		case *fieldSnapshot:
			err = e.AppendObject(v)
		case *arraySnapshot:
			err = e.AppendArray(v)
		case map[string]any:
			err = e.AppendObject(replayFields(newFieldSnapshot().fieldsFor(v)))
		case []any:
			err = e.AppendArray(processedArray(v))
		case bool:
			e.AppendBool(v)
		case string:
			e.AppendString(v)
		case complex128:
			e.AppendComplex128(v)
		case complex64:
			e.AppendComplex64(v)
		case time.Duration:
			e.AppendDuration(v)
		case time.Time:
			e.AppendTime(v)
		case float64:
			e.AppendFloat64(v)
		case float32:
			e.AppendFloat32(v)
		case int:
			e.AppendInt(v)
		case int64:
			e.AppendInt64(v)
		case int32:
			e.AppendInt32(v)
		case int16:
			e.AppendInt16(v)
		case int8:
			e.AppendInt8(v)
		case uint:
			e.AppendUint(v)
		case uint64:
			e.AppendUint64(v)
		case uint32:
			e.AppendUint32(v)
		case uint16:
			e.AppendUint16(v)
		case uint8:
			e.AppendUint8(v)
		case uintptr:
			e.AppendUintptr(v)
		default:
			err = e.AppendReflected(v)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *arraySnapshot) AppendObject(value zapcore.ObjectMarshaler) error {
	object := newFieldSnapshot()
	object.redactDiagnostics = s.redactDiagnostics
	var err error
	if s.errorElements {
		// This array came from zap's known error-group expansion, whose
		// elements use the fixed source key "error".
		err = value.MarshalLogObject(errorFamilyEncoder{fieldSnapshot: object, family: &errorFieldFamily{key: "error"}})
	} else {
		err = object.captureObject(value)
	}
	s.items = append(s.items, object)
	return safeFieldError(err, s.redactDiagnostics)
}
func (s *arraySnapshot) AppendArray(value zapcore.ArrayMarshaler) error {
	array := &arraySnapshot{redactDiagnostics: s.redactDiagnostics}
	err := value.MarshalLogArray(array)
	s.items = append(s.items, array)
	return safeFieldError(err, s.redactDiagnostics)
}
func (s *arraySnapshot) AppendReflected(value any) error {
	frozen, err := snapshotReflected(value)
	if err != nil {
		return safeFieldError(err, s.redactDiagnostics)
	}
	s.items = append(s.items, frozen)
	return nil
}
func (s *arraySnapshot) AppendBool(v bool)              { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendByteString(v []byte)      { s.items = append(s.items, string(v)) }
func (s *arraySnapshot) AppendComplex128(v complex128)  { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendComplex64(v complex64)    { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendDuration(v time.Duration) { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendFloat64(v float64)        { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendFloat32(v float32)        { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendInt(v int)                { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendInt64(v int64)            { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendInt32(v int32)            { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendInt16(v int16)            { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendInt8(v int8)              { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendString(v string)          { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendTime(v time.Time)         { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendUint(v uint)              { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendUint64(v uint64)          { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendUint32(v uint32)          { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendUint16(v uint16)          { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendUint8(v uint8)            { s.items = append(s.items, v) }
func (s *arraySnapshot) AppendUintptr(v uintptr)        { s.items = append(s.items, v) }
