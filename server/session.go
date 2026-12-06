package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"go.klarlabs.de/mote/protocol"
)

// Session represents a bidirectional MCP session with a client.
// It allows the server to send requests to the client (for sampling, roots)
// and receive notifications.
type Session struct {
	id             string
	mu             sync.RWMutex
	sender         RequestSender
	notifier       NotificationSender
	requestID      atomic.Int64
	logLevel       LogLevel
	loggingEnabled bool // false: MUST NOT emit notifications/message (modern, no logLevel)
	roots          []Root
	rootsChange    func([]Root)

	// Cancellation tracking
	cancellation *CancellationManager

	// Resource subscriptions
	subscriptions *SubscriptionManager

	// Client capabilities (what the client supports)
	clientCaps ClientCapabilities

	// protocolVersion is the initialize-negotiated (or per-request modern)
	// protocol revision in force for this session.
	protocolVersion string

	// elicitationComplete signals URL-mode elicitation completion
	// (notifications/elicitation/complete), keyed by elicitationId.
	elicitationComplete map[string]chan struct{}

	// broker fulfills server→client requests (sampling, elicitation, roots) via
	// the stateless MRTR model (MCP 2026-07-28) when set — the request-scoped
	// replacement for a RequestSender. Nil under legacy session semantics.
	broker *InputBroker

	// extensions is the reverse-DNS extension map the client declared
	// (capabilities.extensions). Presence of a key means the client supports it.
	extensions map[string]struct{}
}

// ErrNoRequestSender is returned by server→client request methods (sampling,
// elicitation, roots/list) when the session has no RequestSender — i.e. the
// transport does not support bidirectional server-to-client requests. One-way
// features (logging, channels, resource-updated notifications) still work
// because they only need the notifier.
var ErrNoRequestSender = errors.New("transport does not support server-to-client requests")

// ClientCapabilities describes what features the client supports.
type ClientCapabilities struct {
	Sampling    bool             `json:"sampling,omitempty"`
	Roots       *RootsCapability `json:"roots,omitempty"`
	Elicitation bool             `json:"elicitation,omitempty"`
	// ElicitationURL reports whether the client supports url-mode elicitation
	// (MCP 2025-11-25). An empty elicitation capability object means form only.
	ElicitationURL bool `json:"-"`
	Channels       bool `json:"channels,omitempty"`
}

// RootsCapability describes the client's roots support.
type RootsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`
}

// RequestSender can send requests to the client and receive responses.
type RequestSender interface {
	SendRequest(ctx context.Context, req *protocol.Request) (*protocol.Response, error)
}

// Note: NotificationSender is defined in progress.go

// SessionOption configures a Session.
type SessionOption func(*Session)

// WithClientCapabilities sets the client capabilities.
func WithClientCapabilities(caps ClientCapabilities) SessionOption {
	return func(s *Session) {
		s.clientCaps = caps
	}
}

// WithRootsChangeCallback sets a callback for when roots change.
func WithRootsChangeCallback(callback func([]Root)) SessionOption {
	return func(s *Session) {
		s.rootsChange = callback
	}
}

// NewSession creates a new session with the given ID and options.
func NewSession(id string, sender RequestSender, notifier NotificationSender, opts ...SessionOption) *Session {
	s := &Session{
		id:                  id,
		sender:              sender,
		notifier:            notifier,
		logLevel:            LogLevelInfo,
		loggingEnabled:      true, // initialize-era default; modern path opts in via _meta logLevel
		cancellation:        NewCancellationManager(),
		subscriptions:       NewSubscriptionManager(),
		elicitationComplete: make(map[string]chan struct{}),
	}

	for _, opt := range opts {
		opt(s)
	}

	return s
}

// ID returns the session ID.
func (s *Session) ID() string {
	return s.id
}

// ClientCapabilities returns the client's capabilities.
func (s *Session) ClientCapabilities() ClientCapabilities {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.clientCaps
}

// SetProtocolVersion records the protocol revision in force for this session.
func (s *Session) SetProtocolVersion(v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.protocolVersion = v
}

// ProtocolVersion returns the protocol revision in force for this session,
// or empty if none has been recorded.
func (s *Session) ProtocolVersion() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.protocolVersion
}

// NotifyElicitationComplete signals that a url-mode elicitation with the given
// id has finished (notifications/elicitation/complete). Waiters unblocked by
// WaitElicitationComplete return nil. Unknown ids are ignored.
func (s *Session) NotifyElicitationComplete(id string) {
	if s == nil || id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ch, ok := s.elicitationComplete[id]
	if !ok {
		ch = make(chan struct{})
		s.elicitationComplete[id] = ch
		close(ch)
		return
	}
	select {
	case <-ch:
		// already complete
	default:
		close(ch)
	}
}

// WaitElicitationComplete blocks until notifications/elicitation/complete
// arrives for id, or ctx is done.
func (s *Session) WaitElicitationComplete(ctx context.Context, id string) error {
	if s == nil {
		return fmt.Errorf("elicitation complete: no session")
	}
	if id == "" {
		return fmt.Errorf("elicitation complete: empty id")
	}
	s.mu.Lock()
	ch, ok := s.elicitationComplete[id]
	if !ok {
		ch = make(chan struct{})
		s.elicitationComplete[id] = ch
	}
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-ch:
		return nil
	}
}

// SetClientCapabilities updates the client's capabilities.
func (s *Session) SetClientCapabilities(caps ClientCapabilities) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clientCaps = caps
}

// SetClientCapabilitiesJSON records client capabilities from the raw
// `capabilities` object sent in an `initialize` request. MCP encodes
// capabilities in presence form — a feature is supported when its key is
// present (e.g. `"sampling": {}`), which does not map onto the bool/struct
// fields directly, so the wire object is decoded here. Unknown keys are
// ignored; malformed JSON leaves capabilities unchanged.
func (s *Session) SetClientCapabilitiesJSON(raw json.RawMessage) {
	var wire struct {
		Sampling    *json.RawMessage `json:"sampling"`
		Elicitation *struct {
			URL *json.RawMessage `json:"url"`
		} `json:"elicitation"`
		Channels   *json.RawMessage           `json:"channels"`
		Extensions map[string]json.RawMessage `json:"extensions"`
		Roots      *struct {
			ListChanged bool `json:"listChanged"`
		} `json:"roots"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return
	}
	caps := ClientCapabilities{
		Sampling:    wire.Sampling != nil,
		Elicitation: wire.Elicitation != nil,
		Channels:    wire.Channels != nil,
	}
	if wire.Elicitation != nil && wire.Elicitation.URL != nil {
		caps.ElicitationURL = true
	}
	if wire.Roots != nil {
		caps.Roots = &RootsCapability{ListChanged: wire.Roots.ListChanged}
	}
	ext := make(map[string]struct{}, len(wire.Extensions))
	for id := range wire.Extensions {
		ext[id] = struct{}{}
	}
	s.mu.Lock()
	s.clientCaps = caps
	s.extensions = ext
	s.mu.Unlock()
}

// HasExtension reports whether the client declared the given reverse-DNS
// extension in capabilities.extensions.
func (s *Session) HasExtension(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.extensions[id]
	return ok
}

// SetInputBroker attaches an MRTR input broker (MCP 2026-07-28) so this
// session's server→client request methods (sampling, elicitation, roots)
// resolve statelessly from client-supplied input responses instead of a
// RequestSender.
func (s *Session) SetInputBroker(b *InputBroker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.broker = b
}

// ForkWithBroker returns a session that shares identity, capabilities, and
// notifiers with s but uses an independent InputBroker. Background task
// execution uses this so it cannot race the originating request's MRTR path.
func (s *Session) ForkWithBroker(b *InputBroker) *Session {
	if s == nil {
		out := NewSession("", nil, nil)
		out.broker = b
		return out
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := NewSession(s.id, s.sender, s.notifier)
	c.clientCaps = s.clientCaps
	c.protocolVersion = s.protocolVersion
	c.logLevel = s.logLevel
	c.loggingEnabled = s.loggingEnabled
	c.extensions = s.extensions
	c.broker = b
	return c
}

// InputBroker returns the session's MRTR input broker, or nil under legacy
// (session-negotiated) semantics.
func (s *Session) InputBroker() *InputBroker {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.broker
}

// SupportsFeature returns true if the client supports the given feature.
func (s *Session) SupportsFeature(feature string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	switch feature {
	case "sampling":
		return s.clientCaps.Sampling
	case "roots":
		return s.clientCaps.Roots != nil
	case "roots.listChanged":
		return s.clientCaps.Roots != nil && s.clientCaps.Roots.ListChanged
	case "elicitation":
		return s.clientCaps.Elicitation
	case "elicitation.url":
		return s.clientCaps.ElicitationURL
	case "channels":
		return s.clientCaps.Channels
	default:
		return false
	}
}

// CreateMessage sends a sampling request to the client.
// Returns an error if the client doesn't support sampling.
//
// Deprecated: server-initiated sampling is retired in the MCP 2026-07-28
// stateless model (12-month window; still functional). Call an LLM provider API
// directly from the handler instead of round-tripping a completion through the
// client. See docs/deprecations.md.
func (s *Session) CreateMessage(ctx context.Context, req *CreateMessageRequest) (*CreateMessageResult, error) {
	return s.createMessage(ctx, req)
}

// CreateMessageWithTools sends a sampling request that offers the given tools
// to the model (MCP 2025-11-25, SEP-1577). It sets req.Tools and req.ToolChoice
// (overwriting any already present) and dispatches through the same request
// path as CreateMessage, so the sampling capability gate and nil-sender guard
// (ErrNoRequestSender) apply identically. A nil choice leaves tool selection to
// the client/model.
//
// Deprecated: server-initiated sampling is retired in the MCP 2026-07-28
// stateless model (12-month window; still functional). Call an LLM provider API
// directly from the handler instead. See docs/deprecations.md.
func (s *Session) CreateMessageWithTools(ctx context.Context, req *CreateMessageRequest, tools []SamplingTool, choice *SamplingToolChoice) (*CreateMessageResult, error) {
	req.Tools = tools
	req.ToolChoice = choice
	return s.createMessage(ctx, req)
}

// createMessage is the shared implementation for CreateMessage and
// CreateMessageWithTools: it enforces the sampling capability gate and
// nil-sender guard, marshals the request, dispatches it, and decodes the
// result.
func (s *Session) createMessage(ctx context.Context, req *CreateMessageRequest) (*CreateMessageResult, error) {
	if !s.SupportsFeature("sampling") {
		return nil, fmt.Errorf("client does not support sampling")
	}
	if b := s.InputBroker(); b != nil {
		return b.sampling(req)
	}
	if s.sender == nil {
		return nil, ErrNoRequestSender
	}

	params, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	idRaw, err := json.Marshal(s.requestID.Add(1))
	if err != nil {
		return nil, fmt.Errorf("marshal request ID: %w", err)
	}

	rpcReq := &protocol.Request{
		JSONRPC: protocol.JSONRPCVersion,
		ID:      idRaw,
		Method:  protocol.MethodSamplingCreateMessage,
		Params:  params,
	}

	resp, err := s.sender.SendRequest(ctx, rpcReq)
	if err != nil {
		return nil, fmt.Errorf("send request: %w", err)
	}

	if resp.Error != nil {
		return nil, resp.Error
	}

	// Parse result
	resultBytes, err := json.Marshal(resp.Result)
	if err != nil {
		return nil, fmt.Errorf("marshal result: %w", err)
	}

	var result CreateMessageResult
	if err := json.Unmarshal(resultBytes, &result); err != nil {
		return nil, fmt.Errorf("unmarshal result: %w", err)
	}

	return &result, nil
}

// ListRoots requests the list of roots from the client.
// Returns an error if the client doesn't support roots.
//
// Deprecated: server-initiated roots is retired in the MCP 2026-07-28 stateless
// model (12-month window; still functional). Receive workspace directories/files
// via explicit tool parameters, resource URIs, or configuration instead. See
// docs/deprecations.md.
func (s *Session) ListRoots(ctx context.Context) (*ListRootsResult, error) {
	if !s.SupportsFeature("roots") {
		return nil, fmt.Errorf("client does not support roots")
	}
	if b := s.InputBroker(); b != nil {
		res, err := b.listRoots()
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.roots = res.Roots
		s.mu.Unlock()
		return res, nil
	}
	if s.sender == nil {
		return nil, ErrNoRequestSender
	}

	idRaw, err := json.Marshal(s.requestID.Add(1))
	if err != nil {
		return nil, fmt.Errorf("marshal request ID: %w", err)
	}

	rpcReq := &protocol.Request{
		JSONRPC: protocol.JSONRPCVersion,
		ID:      idRaw,
		Method:  protocol.MethodRootsList,
		Params:  nil,
	}

	resp, err := s.sender.SendRequest(ctx, rpcReq)
	if err != nil {
		return nil, fmt.Errorf("send request: %w", err)
	}

	if resp.Error != nil {
		return nil, resp.Error
	}

	// Parse result
	resultBytes, err := json.Marshal(resp.Result)
	if err != nil {
		return nil, fmt.Errorf("marshal result: %w", err)
	}

	var result ListRootsResult
	if err := json.Unmarshal(resultBytes, &result); err != nil {
		return nil, fmt.Errorf("unmarshal result: %w", err)
	}

	// Cache the roots
	s.mu.Lock()
	s.roots = result.Roots
	s.mu.Unlock()

	return &result, nil
}

// Roots returns the cached roots. Call ListRoots first to populate.
func (s *Session) Roots() []Root {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.roots
}

// HandleRootsChanged is called when the client sends a roots/list_changed notification.
func (s *Session) HandleRootsChanged(roots []Root) {
	s.mu.Lock()
	s.roots = roots
	callback := s.rootsChange
	s.mu.Unlock()

	if callback != nil {
		callback(roots)
	}
}

// emitLog is the shared, non-deprecated implementation behind Log and the
// per-level convenience wrappers. It exists so those deprecated public methods
// delegate here rather than to one another, keeping internal callers clear of
// the deprecation (SA1019).
func (s *Session) emitLog(level LogLevel, logger string, data any) {
	s.mu.RLock()
	enabled := s.loggingEnabled
	minLevel := s.logLevel
	s.mu.RUnlock()

	if !enabled || !ShouldLog(level, minLevel) {
		return
	}

	msg := LoggingMessage{
		Level:  level,
		Logger: logger,
		Data:   data,
	}

	_ = s.notifier.SendNotification(protocol.MethodLoggingMessage, msg)
}

// Log sends a log message at the specified level.
//
// Deprecated: server→client logging is retired in the MCP 2026-07-28 stateless
// model (12-month window; still functional). Write logs to stderr or emit them
// via OpenTelemetry (the otel middleware) instead of routing them through the
// client. See docs/deprecations.md.
func (s *Session) Log(level LogLevel, logger string, data any) {
	s.emitLog(level, logger, data)
}

// Debug logs a debug message.
//
// Deprecated: see [Session.Log].
func (s *Session) Debug(logger string, data any) {
	s.emitLog(LogLevelDebug, logger, data)
}

// Info logs an info message.
//
// Deprecated: see [Session.Log].
func (s *Session) Info(logger string, data any) {
	s.emitLog(LogLevelInfo, logger, data)
}

// Notice logs a notice message.
//
// Deprecated: see [Session.Log].
func (s *Session) Notice(logger string, data any) {
	s.emitLog(LogLevelNotice, logger, data)
}

// Warning logs a warning message.
//
// Deprecated: see [Session.Log].
func (s *Session) Warning(logger string, data any) {
	s.emitLog(LogLevelWarning, logger, data)
}

// Error logs an error message.
//
// Deprecated: see [Session.Log].
func (s *Session) Error(logger string, data any) {
	s.emitLog(LogLevelError, logger, data)
}

// Critical logs a critical message.
//
// Deprecated: see [Session.Log].
func (s *Session) Critical(logger string, data any) {
	s.emitLog(LogLevelCritical, logger, data)
}

// Alert logs an alert message.
//
// Deprecated: see [Session.Log].
func (s *Session) Alert(logger string, data any) {
	s.emitLog(LogLevelAlert, logger, data)
}

// Emergency logs an emergency message.
//
// Deprecated: see [Session.Log].
func (s *Session) Emergency(logger string, data any) {
	s.emitLog(LogLevelEmergency, logger, data)
}

// SetLogLevel sets the minimum log level and opts this session into emitting
// notifications/message. Calling it is the initialize-era equivalent of
// logging/setLevel; on the modern path applyModern calls it only when the
// request carried io.modelcontextprotocol/logLevel.
func (s *Session) SetLogLevel(level LogLevel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logLevel = level
	s.loggingEnabled = true
}

// SetLoggingEnabled controls whether notifications/message may be sent.
// MCP 2026-07-28: servers MUST NOT emit log notifications for a request that
// omitted io.modelcontextprotocol/logLevel.
func (s *Session) SetLoggingEnabled(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loggingEnabled = enabled
}

// LogLevel returns the current minimum log level.
func (s *Session) LogLevel() LogLevel {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.logLevel
}

// Cancel sends a cancellation notification for a request.
func (s *Session) Cancel(requestID json.RawMessage, reason string) error {
	notification := CancelledNotification{
		RequestID: requestID,
		Reason:    reason,
	}
	return s.notifier.SendNotification(protocol.MethodCancelled, notification)
}

// CancellationManager returns the session's cancellation manager.
func (s *Session) CancellationManager() *CancellationManager {
	return s.cancellation
}

// Subscribe adds a subscription for a resource URI.
func (s *Session) Subscribe(uri string) {
	s.subscriptions.Subscribe(s.id, uri)
}

// Unsubscribe removes a subscription for a resource URI.
func (s *Session) Unsubscribe(uri string) {
	s.subscriptions.Unsubscribe(s.id, uri)
}

// SubscriptionManager returns the session's subscription manager.
func (s *Session) SubscriptionManager() *SubscriptionManager {
	return s.subscriptions
}

// NotifyResourceUpdated sends a resource updated notification.
func (s *Session) NotifyResourceUpdated(uri string) error {
	notification := ResourceUpdatedNotification{URI: uri}
	return s.notifier.SendNotification(protocol.MethodResourceUpdated, notification)
}

// NotifyResourceListChanged sends a resource list changed notification.
func (s *Session) NotifyResourceListChanged() error {
	return s.notifier.SendNotification(protocol.MethodResourceListChanged, nil)
}

// NotifyToolListChanged sends a tool list changed notification.
func (s *Session) NotifyToolListChanged() error {
	return s.notifier.SendNotification(protocol.MethodToolListChanged, nil)
}

// NotifyPromptListChanged sends a prompt list changed notification.
func (s *Session) NotifyPromptListChanged() error {
	return s.notifier.SendNotification(protocol.MethodPromptListChanged, nil)
}

// sessionKey is the context key for the session.
type sessionKey struct{}

// ContextWithSession returns a context with the session attached.
func ContextWithSession(ctx context.Context, session *Session) context.Context {
	return context.WithValue(ctx, sessionKey{}, session)
}

// SessionFromContext returns the session from context, or nil if none.
func SessionFromContext(ctx context.Context) *Session {
	session, _ := ctx.Value(sessionKey{}).(*Session)
	return session
}
