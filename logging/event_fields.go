package logging

import "reflect"

// Envelope projections are conveniences for middleware; the complete field
// tree remains authoritative, including aliases and unknown error properties.
var envelopeFieldGroups = [][]string{
	{"traceId", "trace_id"}, {"spanId", "span_id"},
	{"parentSpanId", "parent_span_id"}, {"correlationId", "correlation_id"},
	{"requestId", "request_id"}, {"contextId", "context_id"},
	{"userId", "user_id"}, {"operation"}, {"durationMs", "duration_ms"},
	{"eventId", "event_id"}, {"tags"}, {"error"},
}

func canonicalEnvelopeKey(key string) string {
	for _, group := range envelopeFieldGroups {
		for _, name := range group {
			if key == name {
				return group[0]
			}
		}
	}
	return key
}

// processFields is the zap bridge's single ordered pipeline pass. Every stage
// sees the full context and the corresponding typed envelope projection. After
// each stage, changes in either representation are made visible to the next.
// Explicit context changes (including removal) win a same-stage conflict.
func (p *MiddlewarePipeline) processFields(event *LogEvent, fields map[string]any, snapshot *fieldSnapshot) *LogEvent {
	event.Context = fields
	snapshot.reconcileErrorFamilies(fields, fields, nil)
	if _, present := fields["correlationId"]; !present {
		if _, aliasPresent := fields["correlation_id"]; !aliasPresent {
			fields["correlationId"] = event.CorrelationID
		}
	}
	projectEnvelope(event)
	for _, middleware := range p.middleware {
		beforeFields := cloneFieldValue(event.Context).(map[string]any)
		beforeEnvelope := envelopeValues(event)
		beforeContext := envelopeContext(event.Context)
		event = middleware.Process(event)
		if event == nil {
			return nil
		}
		if event.Context == nil {
			event.Context = make(map[string]any)
		}
		afterEnvelope := envelopeValues(event)
		for _, group := range envelopeFieldGroups {
			before := fieldGroupValues(beforeContext, group)
			after := fieldGroupValues(event.Context, group)
			if !reflect.DeepEqual(before, after) {
				// Propagate an explicitly changed alias to its peers; a remaining
				// stale alias must not undo a redaction or deletion.
				var value any
				present := false
				for _, key := range group {
					v, exists := after[key]
					old, existed := before[key]
					if exists && (!existed || !reflect.DeepEqual(old, v)) {
						value, present = v, true
					}
				}
				setFieldGroup(event.Context, group, value, present)
			} else if !reflect.DeepEqual(beforeEnvelope[group[0]], afterEnvelope[group[0]]) {
				value, present := afterEnvelope[group[0]]
				setFieldGroup(event.Context, group, value, present)
			}
		}
		snapshot.reconcileErrorFamilies(beforeFields, event.Context, middleware)
		projectEnvelope(event)
	}
	return event
}

func fieldGroupValues(fields map[string]any, group []string) map[string]any {
	values := make(map[string]any)
	for _, key := range group {
		if value, ok := fields[key]; ok {
			values[key] = value
		}
	}
	return values
}

func setFieldGroup(fields map[string]any, group []string, value any, present bool) {
	found := false
	for _, key := range group {
		if _, ok := fields[key]; ok {
			found = true
			if present {
				fields[key] = value
			} else {
				delete(fields, key)
			}
		}
	}
	if present && !found {
		fields[group[0]] = value
	}
}

func envelopeContext(fields map[string]any) map[string]any {
	values := make(map[string]any)
	for _, group := range envelopeFieldGroups {
		for key, value := range fieldGroupValues(fields, group) {
			values[key] = cloneFieldValue(value)
		}
	}
	return values
}

func envelopeValues(e *LogEvent) map[string]any {
	values := make(map[string]any)
	for key, value := range map[string]string{
		"traceId": e.TraceID, "spanId": e.SpanID, "parentSpanId": e.ParentSpanID,
		"correlationId": e.CorrelationID, "requestId": e.RequestID, "contextId": e.ContextID,
		"userId": e.UserID, "operation": e.Operation, "eventId": e.EventID,
	} {
		if value != "" {
			values[key] = value
		}
	}
	if e.DurationMs != nil {
		values["durationMs"] = *e.DurationMs
	}
	if len(e.Tags) > 0 {
		tags := make([]any, len(e.Tags))
		for i, tag := range e.Tags {
			tags[i] = tag
		}
		values["tags"] = tags
	}
	if e.Error != nil {
		errorValues := map[string]any{"message": e.Error.Message, "type": e.Error.Type}
		if e.Error.Stack != "" {
			errorValues["stack"] = e.Error.Stack
		}
		if e.Error.Code != "" {
			errorValues["code"] = e.Error.Code
		}
		if e.Error.Details != nil {
			errorValues["details"] = cloneFieldValue(e.Error.Details)
		}
		values["error"] = errorValues
	}
	return values
}

func projectEnvelope(event *LogEvent) {
	projected := &LogEvent{Context: make(map[string]any)}
	// Keep mutable projections detached: editing Error.Details must not also
	// look like an explicit Context change and mask another envelope edit.
	extractValuesToEvent(projected, envelopeContext(event.Context))
	event.TraceID, event.SpanID = projected.TraceID, projected.SpanID
	event.ParentSpanID, event.CorrelationID = projected.ParentSpanID, projected.CorrelationID
	event.RequestID, event.ContextID = projected.RequestID, projected.ContextID
	event.UserID, event.Operation, event.EventID = projected.UserID, projected.Operation, projected.EventID
	event.DurationMs, event.Tags, event.Error = projected.DurationMs, projected.Tags, projected.Error
}
