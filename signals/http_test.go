package signals

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminSignalEndpointAcceptsValidSignals(t *testing.T) {
	var dispatched []string
	var logged []SignalEndpointLogEvent

	ep := NewAdminSignalEndpoint(
		func(_ context.Context, signalID string) error {
			dispatched = append(dispatched, signalID)
			return nil
		},
		AdminSignalEndpointConfig{
			Logger: func(ev SignalEndpointLogEvent) {
				logged = append(logged, ev)
			},
		},
	)

	cases := []struct {
		input      string
		wantShort  string
		wantCanon  string
		wantCorrID string
		corrID     string
	}{
		{input: "HUP", wantShort: "HUP", wantCanon: "hup", corrID: "  req-123  ", wantCorrID: "req-123"},
		{input: "sigterm", wantShort: "TERM", wantCanon: "term"},
		{input: "  SIGINT ", wantShort: "INT", wantCanon: "int"},
		{input: "quit", wantShort: "QUIT", wantCanon: "quit"},
		{input: "SIGUSR1", wantShort: "USR1", wantCanon: "usr1"},
		{input: "usr2", wantShort: "USR2", wantCanon: "usr2"},
	}

	for _, tc := range cases {
		body, _ := json.Marshal(SignalEndpointRequest{
			Signal:        tc.input,
			Reason:        "operator test",
			CorrelationID: tc.corrID,
		})
		req := httptest.NewRequest(http.MethodPost, "/admin/signal", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		ep.ServeHTTP(rec, req)

		if rec.Code != http.StatusAccepted {
			t.Fatalf("input %q: status=%d, want %d; body=%s", tc.input, rec.Code, http.StatusAccepted, rec.Body.String())
		}
		var resp SignalEndpointAccepted
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if resp.Status != "accepted" || resp.Signal != tc.wantShort || resp.CorrelationID != tc.wantCorrID {
			t.Fatalf("unexpected response %+v", resp)
		}
	}

	if len(dispatched) != len(cases) {
		t.Fatalf("dispatched=%d, want %d", len(dispatched), len(cases))
	}
	for i, tc := range cases {
		if dispatched[i] != tc.wantCanon {
			t.Fatalf("dispatched[%d]=%q, want %q", i, dispatched[i], tc.wantCanon)
		}
	}
	if len(logged) != len(cases) {
		t.Fatalf("logged=%d, want %d", len(logged), len(cases))
	}
	if logged[0].Status != "accepted" || logged[0].CorrelationID != "req-123" {
		t.Fatalf("unexpected first audit log %+v", logged[0])
	}
}

func TestAdminSignalEndpointRejectsInvalidAndDisallowed(t *testing.T) {
	ep := NewAdminSignalEndpoint(
		func(_ context.Context, _ string) error {
			t.Fatal("dispatcher must not be called for invalid requests")
			return nil
		},
		AdminSignalEndpointConfig{
			AllowedSignals: []string{"SIGHUP", "TERM"},
		},
	)

	// Method not allowed
	rec := httptest.NewRecorder()
	ep.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/signal", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status=%d, want 405", rec.Code)
	}

	// Uncatchable signal (SIGKILL)
	status, payload := ep.HandleRequest(context.Background(), SignalEndpointRequest{Signal: "SIGKILL"}, SignalEndpointMetadata{})
	if status != http.StatusBadRequest {
		t.Fatalf("SIGKILL status=%d, want 400", status)
	}
	errResp := payload.(SignalEndpointErrorResponse)
	if errResp.Error != "invalid_signal" {
		t.Fatalf("SIGKILL error=%q, want invalid_signal", errResp.Error)
	}

	// Disallowed by AllowedSignals policy (INT not in {HUP, TERM})
	status, payload = ep.HandleRequest(context.Background(), SignalEndpointRequest{Signal: "INT"}, SignalEndpointMetadata{})
	if status != http.StatusBadRequest {
		t.Fatalf("disallowed INT status=%d, want 400", status)
	}
	if payload.(SignalEndpointErrorResponse).Error != "invalid_signal" {
		t.Fatalf("disallowed INT error=%q, want invalid_signal", payload.(SignalEndpointErrorResponse).Error)
	}

	// Invalid correlation ID (newline / overlength)
	status, payload = ep.HandleRequest(context.Background(), SignalEndpointRequest{
		Signal:        "HUP",
		CorrelationID: "bad\nid",
	}, SignalEndpointMetadata{})
	if status != http.StatusBadRequest || payload.(SignalEndpointErrorResponse).Error != "invalid_correlation_id" {
		t.Fatalf("bad correlation id: status=%d payload=%+v", status, payload)
	}

	status, payload = ep.HandleRequest(context.Background(), SignalEndpointRequest{
		Signal:        "HUP",
		CorrelationID: strings.Repeat("a", MaxCorrelationIDLength+1),
	}, SignalEndpointMetadata{})
	if status != http.StatusBadRequest || payload.(SignalEndpointErrorResponse).Error != "invalid_correlation_id" {
		t.Fatalf("overlong correlation id: status=%d payload=%+v", status, payload)
	}
}

func TestAdminSignalEndpointDispatchFailureAndNilDispatcher(t *testing.T) {
	var logged []SignalEndpointLogEvent
	ep := NewAdminSignalEndpoint(
		func(_ context.Context, _ string) error {
			return errors.New("internal-secret-db-err")
		},
		AdminSignalEndpointConfig{
			Logger: func(ev SignalEndpointLogEvent) { logged = append(logged, ev) },
		},
	)
	status, payload := ep.HandleRequest(context.Background(), SignalEndpointRequest{
		Signal: "TERM",
		Reason: "ops\r\nforged-line",
	}, SignalEndpointMetadata{})
	errResp := payload.(SignalEndpointErrorResponse)
	if status != http.StatusInternalServerError || errResp.Error != "dispatch_failed" {
		t.Fatalf("dispatch failure: status=%d payload=%+v", status, payload)
	}
	if strings.Contains(errResp.Message, "internal-secret-db-err") {
		t.Fatalf("HTTP error leaked internal dispatcher error: %q", errResp.Message)
	}
	if len(logged) != 1 || strings.ContainsAny(logged[0].Reason, "\r\n") {
		t.Fatalf("expected sanitized audit log, got %+v", logged)
	}

	nilEP := NewAdminSignalEndpoint(nil)
	status, payload = nilEP.HandleRequest(context.Background(), SignalEndpointRequest{Signal: "TERM"}, SignalEndpointMetadata{})
	if status != http.StatusInternalServerError || payload.(SignalEndpointErrorResponse).Error != "dispatch_failed" {
		t.Fatalf("nil dispatcher: status=%d payload=%+v", status, payload)
	}
}

func TestAdminSignalEndpointBoundaryHardeningAndAuditLogging(t *testing.T) {
	var logged []SignalEndpointLogEvent
	ep := NewAdminSignalEndpoint(
		func(_ context.Context, _ string) error {
			t.Fatal("dispatcher must not be called on rejected requests")
			return nil
		},
		AdminSignalEndpointConfig{
			Logger: func(ev SignalEndpointLogEvent) { logged = append(logged, ev) },
		},
	)

	// Leading/trailing control characters in correlation_id must be rejected.
	for _, bad := range []string{"\nreq-1", "req-1\r", "\treq-1", "\r\n"} {
		status, payload := ep.HandleRequest(context.Background(), SignalEndpointRequest{
			Signal:        "HUP",
			CorrelationID: bad,
		}, SignalEndpointMetadata{})
		if status != http.StatusBadRequest || payload.(SignalEndpointErrorResponse).Error != "invalid_correlation_id" {
			t.Fatalf("boundary control %q: status=%d payload=%+v", bad, status, payload)
		}
	}

	// Non-POST emits audit log.
	logged = nil
	rec := httptest.NewRecorder()
	ep.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/signal", nil))
	if rec.Code != http.StatusMethodNotAllowed || len(logged) != 1 || logged[0].Error != "method_not_allowed" {
		t.Fatalf("GET audit: code=%d logged=%+v", rec.Code, logged)
	}

	// Malformed JSON emits audit log and does not leak decoder details.
	logged = nil
	rec = httptest.NewRecorder()
	ep.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/signal", strings.NewReader("{bad json")))
	if rec.Code != http.StatusBadRequest || len(logged) != 1 || logged[0].Error != "invalid_request" {
		t.Fatalf("bad JSON audit: code=%d logged=%+v", rec.Code, logged)
	}

	// Oversize body (> MaxAdminRequestBodyBytes) returns 413 and emits audit log.
	logged = nil
	huge := `{"signal":"HUP","reason":"` + strings.Repeat("x", int(MaxAdminRequestBodyBytes)+128) + `"}`
	rec = httptest.NewRecorder()
	ep.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/signal", strings.NewReader(huge)))
	if rec.Code != http.StatusRequestEntityTooLarge || len(logged) != 1 || logged[0].Error != "request_too_large" {
		t.Fatalf("oversize audit: code=%d logged=%+v", rec.Code, logged)
	}

	// Oversize body whose first JSON object fits inside MaxAdminRequestBodyBytes must still return 413.
	logged = nil
	paddedOversize := `{"signal":"HUP"}` + strings.Repeat(" ", int(MaxAdminRequestBodyBytes)+64)
	rec = httptest.NewRecorder()
	ep.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/signal", strings.NewReader(paddedOversize)))
	if rec.Code != http.StatusRequestEntityTooLarge || len(logged) != 1 || logged[0].Error != "request_too_large" {
		t.Fatalf("padded oversize audit: code=%d logged=%+v", rec.Code, logged)
	}

	// Trailing JSON values or garbage after the first object must be rejected with 400 and audited.
	for _, trailing := range []string{`{"signal":"HUP"}{"extra":1}`, `{"signal":"HUP"} trailing`} {
		logged = nil
		rec = httptest.NewRecorder()
		ep.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/signal", strings.NewReader(trailing)))
		if rec.Code != http.StatusBadRequest || len(logged) != 1 || logged[0].Error != "invalid_request" {
			t.Fatalf("trailing %q: code=%d logged=%+v", trailing, rec.Code, logged)
		}
	}
}
