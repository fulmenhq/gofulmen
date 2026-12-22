package signals

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// MaxCorrelationIDLength bounds correlation IDs accepted by AdminSignalEndpoint.
const MaxCorrelationIDLength = 128

// MaxAdminRequestBodyBytes bounds HTTP JSON request bodies decoded by AdminSignalEndpoint.
const MaxAdminRequestBodyBytes int64 = 8192

// adminEndpointSignals maps accepted short signal tokens to canonical catalog signal IDs.
var adminEndpointSignals = map[string]string{
	"HUP":  "hup",
	"TERM": "term",
	"INT":  "int",
	"QUIT": "quit",
	"USR1": "usr1",
	"USR2": "usr2",
}

// AdminSignalDispatchFn is invoked when a POST /admin/signal request is accepted.
// It receives the request context and the canonical catalog signal id
// ("hup", "term", "int", "quit", "usr1", "usr2").
type AdminSignalDispatchFn func(ctx context.Context, signalID string) error

// EndpointLogFn receives structured audit events emitted by AdminSignalEndpoint.
type EndpointLogFn func(event SignalEndpointLogEvent)

// SignalEndpointRequest is the JSON request payload for POST /admin/signal.
type SignalEndpointRequest struct {
	// Signal is one of HUP, TERM, INT, QUIT, USR1, USR2 (with optional SIG prefix,
	// ASCII case-insensitive).
	Signal string `json:"signal"`

	// Reason is an optional operator-provided reason.
	Reason string `json:"reason,omitempty"`

	// CorrelationID is an optional request correlation identifier.
	CorrelationID string `json:"correlation_id,omitempty"`
}

// SignalEndpointMetadata carries optional HTTP-layer context for audit logging.
type SignalEndpointMetadata struct {
	SourceIP              string
	AuthenticatedIdentity string
}

// SignalEndpointAccepted is the JSON response body for accepted requests (HTTP 202).
type SignalEndpointAccepted struct {
	Status        string `json:"status"`
	Signal        string `json:"signal"`
	CorrelationID string `json:"correlation_id,omitempty"`
	Message       string `json:"message"`
}

// SignalEndpointErrorResponse is the JSON response body for rejected or failed requests.
type SignalEndpointErrorResponse struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Message string `json:"message"`
}

// SignalEndpointLogEvent is the structured audit event emitted after processing a request.
type SignalEndpointLogEvent struct {
	Signal                string
	Reason                string
	CorrelationID         string
	SourceIP              string
	AuthenticatedIdentity string
	Status                string
	Error                 string
}

// AdminSignalEndpointConfig configures optional behavior on AdminSignalEndpoint.
type AdminSignalEndpointConfig struct {
	// AllowedSignals optionally restricts accepted signals to a subset of the
	// catchable admin signal set (HUP, TERM, INT, QUIT, USR1, USR2).
	// Empty/nil allows the full catchable admin signal set.
	AllowedSignals []string

	// Logger is an optional structured audit callback invoked for every request.
	Logger EndpointLogFn
}

// AdminSignalEndpoint is the Fulmen POST /admin/signal request and HTTP adapter.
//
// It validates incoming signal requests against the catchable admin signal set,
// normalizes correlation IDs, emits structured SignalEndpointLogEvent audit
// events, and invokes a caller-supplied dispatcher callback with the canonical
// catalog signal id ("hup", "term", etc.).
//
// SECURITY NOTICE: Unlike v0.3.x HTTPHandler (which included TokenAuth,
// MTLSVerify, and a default 6 req/min rate limiter), AdminSignalEndpoint is
// unauthenticated and unlimited on its own. Callers MUST wrap it with
// authentication, TLS/mTLS, and rate-limiting middleware before exposing it.
type AdminSignalEndpoint struct {
	dispatcher AdminSignalDispatchFn
	allowed    map[string]struct{}

	mu     sync.RWMutex
	logger EndpointLogFn
}

// NewAdminSignalEndpoint creates a new POST /admin/signal endpoint backed by dispatcher.
// Passing a nil dispatcher causes dispatch requests to fail closed with HTTP 500.
func NewAdminSignalEndpoint(dispatcher AdminSignalDispatchFn, cfg ...AdminSignalEndpointConfig) *AdminSignalEndpoint {
	ep := &AdminSignalEndpoint{
		dispatcher: dispatcher,
	}
	if len(cfg) > 0 {
		ep.logger = cfg[0].Logger
		if len(cfg[0].AllowedSignals) > 0 {
			allowed := make(map[string]struct{}, len(cfg[0].AllowedSignals))
			for _, raw := range cfg[0].AllowedSignals {
				if short, _, ok := normalizeAdminSignalToken(raw); ok {
					allowed[short] = struct{}{}
				}
			}
			ep.allowed = allowed
		}
	}
	return ep
}

// SetEndpointLogger installs or replaces the structured audit logger callback.
func (e *AdminSignalEndpoint) SetEndpointLogger(fn EndpointLogFn) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.logger = fn
}

// ClearEndpointLogger removes any installed audit logger callback.
func (e *AdminSignalEndpoint) ClearEndpointLogger() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.logger = nil
}

// HandleRequest validates req, emits an audit log event, and invokes the
// dispatcher on valid requests. Returns (httpStatus, responseBody).
func (e *AdminSignalEndpoint) HandleRequest(
	ctx context.Context,
	req SignalEndpointRequest,
	meta SignalEndpointMetadata,
) (int, any) {
	safeReason := sanitizeLogField(req.Reason)
	safeRawSignal := sanitizeLogField(req.Signal)

	corrID, ok := normalizeCorrelationID(req.CorrelationID)
	if !ok {
		e.emitLog(SignalEndpointLogEvent{
			Signal:                safeRawSignal,
			Reason:                safeReason,
			SourceIP:              meta.SourceIP,
			AuthenticatedIdentity: meta.AuthenticatedIdentity,
			Status:                "error",
			Error:                 "invalid_correlation_id",
		})
		return http.StatusBadRequest, SignalEndpointErrorResponse{
			Status:  "error",
			Error:   "invalid_correlation_id",
			Message: "correlation_id must be printable ASCII without control characters and at most 128 bytes",
		}
	}

	shortToken, canonicalID, valid := normalizeAdminSignalToken(req.Signal)
	if !valid {
		e.emitLog(SignalEndpointLogEvent{
			Signal:                safeRawSignal,
			Reason:                safeReason,
			CorrelationID:         corrID,
			SourceIP:              meta.SourceIP,
			AuthenticatedIdentity: meta.AuthenticatedIdentity,
			Status:                "error",
			Error:                 "invalid_signal",
		})
		return http.StatusBadRequest, SignalEndpointErrorResponse{
			Status:  "error",
			Error:   "invalid_signal",
			Message: "signal is not a valid catchable admin signal",
		}
	}

	if e.allowed != nil {
		if _, permitted := e.allowed[shortToken]; !permitted {
			e.emitLog(SignalEndpointLogEvent{
				Signal:                shortToken,
				Reason:                safeReason,
				CorrelationID:         corrID,
				SourceIP:              meta.SourceIP,
				AuthenticatedIdentity: meta.AuthenticatedIdentity,
				Status:                "error",
				Error:                 "invalid_signal",
			})
			return http.StatusBadRequest, SignalEndpointErrorResponse{
				Status:  "error",
				Error:   "invalid_signal",
				Message: fmt.Sprintf("signal %s is not allowed by endpoint policy", shortToken),
			}
		}
	}

	if e.dispatcher == nil {
		e.emitLog(SignalEndpointLogEvent{
			Signal:                shortToken,
			Reason:                safeReason,
			CorrelationID:         corrID,
			SourceIP:              meta.SourceIP,
			AuthenticatedIdentity: meta.AuthenticatedIdentity,
			Status:                "error",
			Error:                 "dispatch_failed",
		})
		return http.StatusInternalServerError, SignalEndpointErrorResponse{
			Status:  "error",
			Error:   "dispatch_failed",
			Message: "signal dispatcher is not configured",
		}
	}

	if err := e.dispatcher(ctx, canonicalID); err != nil {
		e.emitLog(SignalEndpointLogEvent{
			Signal:                shortToken,
			Reason:                safeReason,
			CorrelationID:         corrID,
			SourceIP:              meta.SourceIP,
			AuthenticatedIdentity: meta.AuthenticatedIdentity,
			Status:                "error",
			Error:                 fmt.Sprintf("dispatch_failed: %s", sanitizeLogField(err.Error())),
		})
		return http.StatusInternalServerError, SignalEndpointErrorResponse{
			Status:  "error",
			Error:   "dispatch_failed",
			Message: "signal dispatch failed",
		}
	}

	e.emitLog(SignalEndpointLogEvent{
		Signal:                shortToken,
		Reason:                safeReason,
		CorrelationID:         corrID,
		SourceIP:              meta.SourceIP,
		AuthenticatedIdentity: meta.AuthenticatedIdentity,
		Status:                "accepted",
	})
	return http.StatusAccepted, SignalEndpointAccepted{
		Status:        "accepted",
		Signal:        shortToken,
		CorrelationID: corrID,
		Message:       fmt.Sprintf("signal %s accepted for dispatch", shortToken),
	}
}

// ServeHTTP implements http.Handler for POST /admin/signal.
func (e *AdminSignalEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	meta := SignalEndpointMetadata{
		SourceIP: r.RemoteAddr,
	}

	if r.Method != http.MethodPost {
		e.emitLog(SignalEndpointLogEvent{
			SourceIP: meta.SourceIP,
			Status:   "error",
			Error:    "method_not_allowed",
		})
		writeJSON(w, http.StatusMethodNotAllowed, SignalEndpointErrorResponse{
			Status:  "error",
			Error:   "method_not_allowed",
			Message: "only POST requests are allowed",
		})
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxAdminRequestBodyBytes))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			e.emitLog(SignalEndpointLogEvent{
				SourceIP: meta.SourceIP,
				Status:   "error",
				Error:    "request_too_large",
			})
			writeJSON(w, http.StatusRequestEntityTooLarge, SignalEndpointErrorResponse{
				Status:  "error",
				Error:   "request_too_large",
				Message: "request body exceeds maximum allowed size",
			})
			return
		}
		e.emitLog(SignalEndpointLogEvent{
			SourceIP: meta.SourceIP,
			Status:   "error",
			Error:    "invalid_request",
		})
		writeJSON(w, http.StatusBadRequest, SignalEndpointErrorResponse{
			Status:  "error",
			Error:   "invalid_request",
			Message: "invalid JSON request body",
		})
		return
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	var req SignalEndpointRequest
	if err := dec.Decode(&req); err != nil {
		e.emitLog(SignalEndpointLogEvent{
			SourceIP: meta.SourceIP,
			Status:   "error",
			Error:    "invalid_request",
		})
		writeJSON(w, http.StatusBadRequest, SignalEndpointErrorResponse{
			Status:  "error",
			Error:   "invalid_request",
			Message: "invalid JSON request body",
		})
		return
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		e.emitLog(SignalEndpointLogEvent{
			SourceIP: meta.SourceIP,
			Status:   "error",
			Error:    "invalid_request",
		})
		writeJSON(w, http.StatusBadRequest, SignalEndpointErrorResponse{
			Status:  "error",
			Error:   "invalid_request",
			Message: "invalid JSON request body",
		})
		return
	}

	if req.CorrelationID == "" {
		if hdr := r.Header.Get("X-Correlation-ID"); hdr != "" {
			req.CorrelationID = hdr
		}
	}

	status, payload := e.HandleRequest(r.Context(), req, meta)
	writeJSON(w, status, payload)
}

func (e *AdminSignalEndpoint) emitLog(ev SignalEndpointLogEvent) {
	e.mu.RLock()
	fn := e.logger
	e.mu.RUnlock()
	if fn != nil {
		fn(ev)
	}
}

func normalizeAdminSignalToken(raw string) (shortToken, canonicalID string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", false
	}
	upper := strings.ToUpper(trimmed)
	upper = strings.TrimPrefix(upper, "SIG")
	id, exists := adminEndpointSignals[upper]
	if !exists {
		return "", "", false
	}
	return upper, id, true
}

func normalizeCorrelationID(raw string) (string, bool) {
	// Reject any control character in the original input before trimming
	// (prevents leading/trailing CR, LF, or tab from being silently accepted).
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b < 0x20 || b == 0x7f {
			return "", false
		}
	}
	trimmed := strings.Trim(raw, " ")
	if trimmed == "" {
		return "", true
	}
	if len(trimmed) > MaxCorrelationIDLength {
		return "", false
	}
	for i := 0; i < len(trimmed); i++ {
		b := trimmed[i]
		if b < 0x21 || b > 0x7e {
			return "", false
		}
	}
	return trimmed, true
}

// sanitizeLogField strips ASCII control characters so untrusted reason/signal
// inputs cannot inject newlines into line-oriented audit logs.
func sanitizeLogField(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c < 0x20 || c == 0x7f {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
