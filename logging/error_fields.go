package logging

import (
	"reflect"
	"strings"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// errorFieldFamily is allocated per input Error field, not per key. A later
// caller field with the same derived name is independent and has no family.
type errorFieldFamily struct{ key string }

// A top-level field supplies exact provenance, so its successful value must
// not be subject to the broader diagnostic-suffix rule for opaque marshalers.
type fieldDiagnosticEncoder struct {
	zapcore.ObjectEncoder
	key string
}

func (e fieldDiagnosticEncoder) AddString(key, value string) {
	if key == e.key {
		value = errFieldEncoding.Error()
	}
	e.ObjectEncoder.AddString(key, value)
}

// errorFamilyEncoder is used only where the original zap ErrorType is known.
// Opaque application marshaler writes use the separate, conservative inference
// rule below; it must never override this exact provenance.
type errorFamilyEncoder struct {
	*fieldSnapshot
	family *errorFieldFamily
}

func (e errorFamilyEncoder) AddString(key, value string) {
	if key == e.family.key+"Error" && e.redactDiagnostics {
		value = errFieldEncoding.Error()
	}
	e.fieldSnapshot.AddString(key, value)
	if key == e.family.key || key == e.family.key+"Verbose" {
		field := e.current().fields[key]
		field.family = e.family
		e.current().fields[key] = field
	}
}

func (e errorFamilyEncoder) AddArray(key string, value zapcore.ArrayMarshaler) error {
	if key != e.family.key+"Causes" {
		return e.fieldSnapshot.AddArray(key, value)
	}
	array := &arraySnapshot{redactDiagnostics: e.redactDiagnostics, errorElements: true}
	err := value.MarshalLogArray(array)
	e.add(zap.Array(key, array), nil)
	field := e.current().fields[key]
	field.family = e.family
	e.current().fields[key] = field
	return safeFieldError(err, e.redactDiagnostics)
}

func redactsField(middleware Middleware, key string) bool {
	switch redactor := activeBuiltinRedactor(middleware).(type) {
	case *RedactionMiddleware:
		return redactor.enabled && redactor.fields[strings.ToLower(key)]
	case *RedactSecretsMiddleware:
		return isSensitiveField(key)
	default:
		return false
	}
}

// inferredCompanionProtected applies only to two opaque marshaler writes in
// the same object/namespace. Known independent caller fields (including later
// overrides) are not candidates, nor are reflected-map properties. Only an
// active built-in redactor selecting or changing a present source triggers it;
// arbitrary middleware transformations/removals are not evidence of redaction.
func (s *fieldSnapshot) inferredCompanionProtected(key string, field capturedField, before, after map[string]any, middleware Middleware) bool {
	if field.family != nil || !field.marshalerOutput || activeBuiltinRedactor(middleware) == nil {
		return false
	}
	for _, suffix := range []string{"Verbose", "Causes"} {
		if !strings.HasSuffix(key, suffix) {
			continue
		}
		sourceKey := strings.TrimSuffix(key, suffix)
		source, exists := s.fields[sourceKey]
		if !exists || source.family != nil || !source.marshalerOutput {
			return false
		}
		previous, wasPresent := before[sourceKey]
		if !wasPresent {
			return false
		}
		current, present := after[sourceKey]
		return redactsField(middleware, sourceKey) || !present || !reflect.DeepEqual(previous, current)
	}
	return false
}

// reconcileErrorFamilies removes generated companions when their source is
// replaced, removed, or selected by a whole-field redaction policy. Applying
// this at each middleware boundary prevents a later stage restoring the source
// text from resurrecting an earlier companion. Unrelated caller keys have no
// family metadata, even if their names happen to end in Verbose or Causes.
// Opaque marshaler writes use the separate redaction-only inference rule.
func (s *fieldSnapshot) reconcileErrorFamilies(before, after map[string]any, middleware Middleware) {
	// Decide against the stage's output before deleting anything. Removal of
	// one inferred companion is not itself evidence that another source was
	// redacted, and map iteration order must not influence this boundary.
	var inferred []string
	for key, field := range s.fields {
		if s.inferredCompanionProtected(key, field, before, after, middleware) {
			inferred = append(inferred, key)
		}
	}
	for _, key := range inferred {
		delete(after, key)
	}
	for key, field := range s.fields {
		if family := field.family; family != nil && key != family.key {
			origin, exists := s.fields[family.key]
			previous, wasPresent := before[family.key]
			current, present := after[family.key]
			if !exists || origin.family != family || !present || wasPresent != present || !reflect.DeepEqual(previous, current) || redactsField(middleware, family.key) {
				delete(after, key)
			}
		}
		switch child := field.field.Interface.(type) {
		case *fieldSnapshot:
			old, _ := before[key].(map[string]any)
			if current, ok := after[key].(map[string]any); ok {
				child.reconcileErrorFamilies(old, current, middleware)
			}
		case *arraySnapshot:
			old, _ := before[key].([]any)
			if current, ok := after[key].([]any); ok {
				child.reconcileErrorFamilies(old, current, middleware)
			}
		}
	}
}

func (s *arraySnapshot) reconcileErrorFamilies(before, after []any, middleware Middleware) {
	for i, item := range s.items {
		if i >= len(after) {
			break
		}
		var previous any
		if i < len(before) {
			previous = before[i]
		}
		switch child := item.(type) {
		case *fieldSnapshot:
			old, _ := previous.(map[string]any)
			if current, ok := after[i].(map[string]any); ok {
				child.reconcileErrorFamilies(old, current, middleware)
			}
		case *arraySnapshot:
			old, _ := previous.([]any)
			if current, ok := after[i].([]any); ok {
				child.reconcileErrorFamilies(old, current, middleware)
			}
		}
	}
}
