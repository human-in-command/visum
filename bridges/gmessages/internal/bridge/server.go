package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/util"
)

const (
	defaultListLimit       = 50
	maxListLimit           = 200
	defaultEchoWait        = 5 * time.Second
	defaultRPCTimeout      = 30 * time.Second
	maxAttachmentScan      = 50
	maxAttachmentScanPages = 10
)

type ServerConfig struct {
	AuthToken      string
	ReadOnly       bool
	EchoWait       time.Duration
	RequestTimeout time.Duration
	Logger         *SafeLogger
	Idempotency    *IdempotencyStore
	NewTmpID       func() string
	Now            func() time.Time
}

type Server struct {
	backend        Backend
	authToken      string
	readOnly       bool
	echoWait       time.Duration
	requestTimeout time.Duration
	logger         *SafeLogger
	idempotency    *IdempotencyStore
	newTmpID       func() string
	now            func() time.Time
	// Set when a read times out waiting for the phone, cleared by the next successful read; reads keep being tried.
	phoneSilent atomic.Bool
}

// NewServer creates a Server after enforcing that a valid Bearer auth token is configured.
func NewServer(backend Backend, cfg ServerConfig) (*Server, error) {
	if backend == nil {
		return nil, errors.New("backend is required")
	}
	if len(cfg.AuthToken) < MinTokenBytes || strings.ContainsAny(cfg.AuthToken, "\r\n\t ") {
		return nil, fmt.Errorf("bridge auth token must be at least %d non-whitespace bytes", MinTokenBytes)
	}
	echoWait := cfg.EchoWait
	if echoWait <= 0 {
		echoWait = defaultEchoWait
	}
	reqTimeout := cfg.RequestTimeout
	if reqTimeout <= 0 {
		reqTimeout = defaultRPCTimeout
	}
	logger := cfg.Logger
	if logger == nil {
		logger = NewSafeLogger(nil)
	}
	idem := cfg.Idempotency
	if idem == nil {
		var err error
		idem, err = NewIdempotencyStore("", cfg.Now)
		if err != nil {
			return nil, err
		}
	}
	newTmpID := cfg.NewTmpID
	if newTmpID == nil {
		newTmpID = util.GenerateTmpID
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &Server{
		backend:        backend,
		authToken:      cfg.AuthToken,
		readOnly:       cfg.ReadOnly,
		echoWait:       echoWait,
		requestTimeout: reqTimeout,
		logger:         logger,
		idempotency:    idem,
		newTmpID:       newTmpID,
		now:            nowFn,
	}, nil
}

type responseTracker struct {
	w         http.ResponseWriter
	status    int
	errorCode string
	wrote     bool
}

func (rt *responseTracker) writeJSON(status int, payload any) {
	rt.status = status
	rt.wrote = true
	rt.w.Header().Set("Content-Type", "application/json; charset=utf-8")
	rt.w.Header().Set("Cache-Control", "no-store")
	rt.w.Header().Set("X-Content-Type-Options", "nosniff")
	rt.w.WriteHeader(status)
	enc := json.NewEncoder(rt.w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

func (rt *responseTracker) writeOK(status int, results any) {
	rt.writeJSON(status, Envelope{OK: true, Results: results})
}

func (rt *responseTracker) writeError(status int, code, msg string, certain bool, retryAfter int) {
	rt.errorCode = code
	if retryAfter > 0 {
		rt.w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	}
	rt.writeJSON(status, ErrorEnvelope{
		OK: false,
		Error: ErrorBody{
			Code:       code,
			Message:    msg,
			Certain:    certain,
			RetryAfter: retryAfter,
		},
	})
}

func splitEscapedPath(escaped string) ([]string, bool) {
	trimmed := strings.Trim(escaped, "/")
	if trimmed == "" {
		return nil, true
	}
	raw := strings.Split(trimmed, "/")
	out := make([]string, len(raw))
	for i, seg := range raw {
		decoded, err := url.PathUnescape(seg)
		if err != nil || decoded == "" || decoded == "." || decoded == ".." || strings.ContainsAny(decoded, "/\\\x00\r\n") {
			return nil, false
		}
		out[i] = decoded
	}
	return out, true
}

type requestRefusal struct {
	routePattern string
	status       int
	code         string
	message      string
}

func (s *Server) refuseRequest(r *http.Request) *requestRefusal {
	if !IsLoopbackHostHeader(r.Host) {
		return &requestRefusal{"/forbidden", http.StatusForbidden, "forbidden_host", "Non-loopback Host header is refused."}
	}
	if strings.TrimSpace(r.Header.Get("Origin")) != "" {
		return &requestRefusal{"/forbidden", http.StatusForbidden, "forbidden_origin", "Browser Origin requests are refused."}
	}
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" && !strings.EqualFold(sfs, "none") {
		return &requestRefusal{"/forbidden", http.StatusForbidden, "forbidden_origin", "Browser fetch requests are refused."}
	}
	if !VerifyBearerHeader(r.Header.Get("Authorization"), s.authToken) {
		return &requestRefusal{"/auth", http.StatusUnauthorized, "unauthorized", "Valid Bearer authentication token is required."}
	}
	return nil
}

type route struct {
	pattern string
	method  string
	serve   func()
}

func (s *Server) matchRoute(rt *responseTracker, r *http.Request, parts []string) (route, bool) {
	switch {
	case len(parts) == 1 && parts[0] == "health":
		return route{"/health", http.MethodGet, func() { s.handleHealth(rt) }}, true
	case len(parts) == 1 && parts[0] == "status":
		return route{"/status", http.MethodGet, func() { s.handleStatus(rt) }}, true
	case len(parts) == 1 && parts[0] == "chats":
		return route{"/chats", http.MethodGet, func() { s.handleListChats(rt, r) }}, true
	case len(parts) == 1 && parts[0] == "send":
		return route{"/send", http.MethodPost, func() { s.handleSend(rt, r) }}, true
	case len(parts) == 2 && parts[0] == "chats":
		return route{"/chats/{conversation_id}", http.MethodGet, func() { s.handleGetChat(rt, r, parts[1]) }}, true
	case len(parts) == 3 && parts[0] == "chats" && parts[2] == "participants":
		return route{"/chats/{conversation_id}/participants", http.MethodGet, func() { s.handleGetParticipants(rt, r, parts[1]) }}, true
	case len(parts) == 3 && parts[0] == "chats" && parts[2] == "messages":
		return route{"/chats/{conversation_id}/messages", http.MethodGet, func() { s.handleListMessages(rt, r, parts[1]) }}, true
	case len(parts) == 3 && parts[0] == "chats" && parts[2] == "read":
		return route{"/chats/{conversation_id}/read", http.MethodPost, func() { s.handleMarkRead(rt, r, parts[1]) }}, true
	case len(parts) == 6 && parts[0] == "chats" && parts[2] == "messages" && parts[4] == "attachments":
		return route{"/chats/{conversation_id}/messages/{message_id}/attachments/{part_id}", http.MethodGet,
			func() { s.handleDownloadAttachment(rt, r, parts[1], parts[3], parts[5]) }}, true
	default:
		return route{}, false
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := s.now()
	rt := &responseTracker{w: w, status: http.StatusOK}
	routePattern := "/not_found"
	defer func() {
		if rec := recover(); rec != nil {
			s.logger.Event("http_handler_panic", "internal_error")
			if !rt.wrote {
				certain := routePattern != "/send"
				rt.writeError(http.StatusInternalServerError, "internal_error", "Internal bridge error.", certain, 0)
			}
		}
		durMS := s.now().Sub(start).Milliseconds()
		if durMS < 0 {
			durMS = 0
		}
		s.logger.HTTPRequest(r.Method, routePattern, rt.status, durMS, rt.errorCode)
	}()

	if refusal := s.refuseRequest(r); refusal != nil {
		routePattern = refusal.routePattern
		if refusal.status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		rt.writeError(refusal.status, refusal.code, refusal.message, true, 0)
		return
	}

	parts, ok := splitEscapedPath(r.URL.EscapedPath())
	if !ok {
		rt.writeError(http.StatusBadRequest, "invalid_request", "Malformed request path.", true, 0)
		return
	}

	matched, found := s.matchRoute(rt, r, parts)
	if !found {
		rt.writeError(http.StatusNotFound, "not_found", "Endpoint not found.", true, 0)
		return
	}
	routePattern = matched.pattern
	if r.Method != matched.method {
		s.writeMethodNotAllowed(rt, matched.method)
		return
	}
	matched.serve()
}

func (s *Server) writeMethodNotAllowed(rt *responseTracker, allow string) {
	rt.w.Header().Set("Allow", allow)
	rt.writeError(http.StatusMethodNotAllowed, "method_not_allowed", "HTTP method not allowed for this route.", true, 0)
}

func (s *Server) handleHealth(rt *responseTracker) {
	st := s.backend.Status()
	var healthStatus string
	switch st.State {
	case "connected":
		healthStatus = "ready"
	case "connecting":
		healthStatus = "starting"
	case "unpaired":
		healthStatus = "unpaired"
	case "revoked":
		healthStatus = "revoked"
	default:
		healthStatus = "disconnected"
	}
	rt.writeOK(http.StatusOK, HealthResult{
		Service: ServiceName,
		Version: Version,
		Status:  healthStatus,
	})
}

func (s *Server) handleStatus(rt *responseTracker) {
	st := s.backend.Status()
	st.ReadOnlyMode = s.readOnly
	st.Version = Version
	if s.phoneSilent.Load() {
		st.PhoneResponding = false
		if st.Connected {
			st.PhoneState = "unreachable"
		}
	}
	if st.SIMs == nil {
		st.SIMs = []SIMInfo{}
	}
	rt.writeOK(http.StatusOK, st)
}

func (s *Server) checkSessionReadyForRead(rt *responseTracker) bool {
	st := s.backend.Status()
	switch st.State {
	case "unpaired":
		rt.writeError(http.StatusUnauthorized, "session_unpaired", "Google Messages session is not paired.", true, 0)
		return false
	case "revoked":
		rt.writeError(http.StatusUnauthorized, "session_revoked", "Google Messages session was unpaired or revoked; re-pair the bridge.", true, 0)
		return false
	case "disconnected", "connecting":
		rt.writeError(http.StatusServiceUnavailable, "bridge_disconnected", "Bridge is not currently connected to Google Messages.", true, 0)
		return false
	case "phone_unreachable":
		rt.writeError(http.StatusServiceUnavailable, "phone_unreachable", "Paired phone is not responding.", true, 0)
		return false
	default:
		return true
	}
}

func parseLimitParam(raw string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return defaultListLimit, nil
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v < 1 || v > maxListLimit {
		return 0, errors.New("limit must be between 1 and 200")
	}
	return v, nil
}

func parseFolderParam(raw string) (gmproto.ListConversationsRequest_Folder, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "inbox":
		return gmproto.ListConversationsRequest_INBOX, nil
	case "archive":
		return gmproto.ListConversationsRequest_ARCHIVE, nil
	case "spam_blocked":
		return gmproto.ListConversationsRequest_SPAM_BLOCKED, nil
	default:
		return gmproto.ListConversationsRequest_UNKNOWN, errors.New("folder must be inbox, archive, or spam_blocked")
	}
}

func (s *Server) rpcContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, s.requestTimeout)
}

func retryAfterFromErr(err error) int {
	var httpErr events.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Resp == nil {
		return 0
	}
	raw := strings.TrimSpace(httpErr.Resp.Header.Get("Retry-After"))
	if raw == "" {
		return 0
	}
	secs, convErr := strconv.Atoi(raw)
	if convErr != nil || secs < 0 {
		return 0
	}
	return secs
}

func (s *Server) writeReadError(rt *responseTracker, err error) {
	switch {
	case errors.Is(err, ErrNotPaired):
		rt.writeError(http.StatusUnauthorized, "session_unpaired", "Google Messages session is not paired.", true, 0)
	case errors.Is(err, ErrSessionRevoked), isLibGMCredentialError(err):
		rt.writeError(http.StatusUnauthorized, "session_revoked", "Google Messages session was unpaired or revoked; re-pair the bridge.", true, 0)
	case errors.Is(err, libgm.ErrClientIsNil), errors.Is(err, libgm.ErrConnectionClosed):
		rt.writeError(http.StatusServiceUnavailable, "bridge_disconnected", "Bridge is not currently connected to Google Messages.", true, 0)
	case errors.Is(err, libgm.ErrPhoneNotResponding), errors.Is(err, context.DeadlineExceeded):
		s.phoneSilent.Store(true)
		if mirror := s.backend.ChatMirror(); mirror != nil {
			mirror.Invalidate()
		}
		rt.writeError(http.StatusGatewayTimeout, "phone_timeout", "Timed out waiting for the paired phone.", true, 0)
	default:
		var httpErr events.HTTPError
		if errors.As(err, &httpErr) && httpErr.Resp != nil {
			if httpErr.Resp.StatusCode == http.StatusTooManyRequests {
				rt.writeError(http.StatusTooManyRequests, "rate_limited", "Upstream Google Messages rate limit reached.", true, retryAfterFromErr(err))
				return
			}
			if httpErr.Resp.StatusCode == http.StatusNotFound {
				rt.writeError(http.StatusNotFound, "not_found", "Requested resource was not found.", true, 0)
				return
			}
		}
		rt.writeError(http.StatusBadGateway, "upstream_error", "Upstream Google Messages request failed.", true, 0)
	}
}
