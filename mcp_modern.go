package mote

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"go.klarlabs.de/mote/protocol"
	"go.klarlabs.de/mote/server"
	"go.klarlabs.de/mote/transport"
)

// This file implements the stateless "modern" request path (MCP 2026-07-28,
// SEP-2575). A modern request carries its protocol version, client identity,
// and capabilities in `_meta` on every request instead of establishing them
// once via an initialize handshake. mcp-go is dual-era: a request without the
// modern `_meta` keys is served under the legacy (session-negotiated) semantics
// unchanged.

// modernMeta holds the reserved per-request _meta fields of a modern request.
type modernMeta struct {
	protocolVersion string
	clientInfo      json.RawMessage
	clientCaps      json.RawMessage
	logLevel        string
	// MRTR retry fields: inputResponses fulfills the inputRequests of an earlier
	// input_required result; requestState is the opaque string echoed back,
	// held as raw JSON (a JSON string).
	inputResponses []server.InputResponse
	requestState   json.RawMessage
	// W3C Trace Context carried in _meta so the server joins the caller's
	// distributed trace. traceparent/tracestate feed propagation.TraceContext;
	// baggage feeds propagation.Baggage.
	traceparent string
	tracestate  string
	baggage     string
}

// parseModernMeta inspects a request's params `_meta`. It returns (meta, true)
// when the modern protocolVersion key is present, (nil, false) for a legacy
// request, and an error only on malformed params.
func parseModernMeta(params json.RawMessage) (*modernMeta, bool, error) {
	if len(params) == 0 {
		return nil, false, nil
	}
	var envelope struct {
		Meta map[string]json.RawMessage `json:"_meta"`
		// MRTR retry fields travel in params (InputResponseRequestParams).
		InputResponses json.RawMessage `json:"inputResponses"`
		RequestState   json.RawMessage `json:"requestState"`
	}
	if err := json.Unmarshal(params, &envelope); err != nil {
		return nil, false, protocol.NewInvalidParams(err.Error())
	}
	raw, ok := envelope.Meta[protocol.MetaKeyProtocolVersion]
	if !ok {
		return nil, false, nil // legacy request
	}
	m := &modernMeta{
		clientInfo: envelope.Meta[protocol.MetaKeyClientInfo],
		clientCaps: envelope.Meta[protocol.MetaKeyClientCapabilities],
	}
	_ = json.Unmarshal(raw, &m.protocolVersion)
	if ll, ok := envelope.Meta[protocol.MetaKeyLogLevel]; ok {
		_ = json.Unmarshal(ll, &m.logLevel)
	}
	if err := m.parseRetry(envelope.InputResponses, envelope.RequestState, envelope.Meta); err != nil {
		return nil, false, err
	}
	if tp, ok := envelope.Meta[protocol.MetaKeyTraceparent]; ok {
		_ = json.Unmarshal(tp, &m.traceparent)
	}
	if ts, ok := envelope.Meta[protocol.MetaKeyTracestate]; ok {
		_ = json.Unmarshal(ts, &m.tracestate)
	}
	if bg, ok := envelope.Meta[protocol.MetaKeyBaggage]; ok {
		_ = json.Unmarshal(bg, &m.baggage)
	}
	return m, true, nil
}

// parseRetry reads the MRTR retry fields. The spec (MCP 2026-07-28,
// InputResponseRequestParams) carries inputResponses and requestState directly
// in params; they are validated strictly there. Before following the published
// schema, mcp-go read them from the _meta keys MetaKeyInputResponses and
// MetaKeyRequestState; those are still accepted, leniently and only when the
// params field is absent, so older callers keep working.
func (m *modernMeta) parseRetry(responses, state json.RawMessage, meta map[string]json.RawMessage) error {
	if len(responses) > 0 && string(responses) != "null" {
		parsed, err := server.ParseInputResponses(responses)
		if err != nil {
			return protocol.NewInvalidParams(err.Error())
		}
		m.inputResponses = parsed
	} else if legacy, ok := meta[protocol.MetaKeyInputResponses]; ok {
		m.inputResponses, _ = server.ParseInputResponses(legacy)
	}
	if len(state) > 0 && string(state) != "null" {
		var s string
		if err := json.Unmarshal(state, &s); err != nil {
			return protocol.NewInvalidParams("requestState must be a string")
		}
		m.requestState = state
	} else if legacy, ok := meta[protocol.MetaKeyRequestState]; ok {
		if s := server.RequestStateString(legacy); s != "" {
			m.requestState, _ = json.Marshal(s)
		}
	}
	return nil
}

// applyModern validates a modern request's metadata and, on success, returns a
// context carrying a per-request session built from the client's declared
// capabilities. A validation failure returns a protocol error (the caller maps
// it to the response): missing required fields → -32602, unsupported version →
// -32022. server/discover is exempt from the version check since a client uses
// it precisely to learn which versions the server supports.
func (h *requestHandler) applyModern(ctx context.Context, method string, m *modernMeta) (context.Context, error) {
	// Required per-request fields (SEP-2575). Absent → malformed → -32602.
	if m.protocolVersion == "" || len(m.clientInfo) == 0 || len(m.clientCaps) == 0 {
		return ctx, protocol.NewInvalidParams("modern request missing required _meta (protocolVersion, clientInfo, clientCapabilities)")
	}
	if method != protocol.MethodServerDiscover && !protocol.IsModernVersion(m.protocolVersion) {
		return ctx, protocol.NewUnsupportedProtocolVersion([]string{protocol.ModernVersion}, m.protocolVersion)
	}

	// Build a request-scoped session from the declared capabilities so
	// per-request feature gating works without any connection state.
	sess := server.NewSession("modern", nil, transport.NotificationSenderFromContext(ctx))
	sess.SetClientCapabilitiesJSON(m.clientCaps)
	sess.SetProtocolVersion(m.protocolVersion)
	// Log notifications are opt-in per request (SEP-2575): absent logLevel
	// means the server MUST NOT emit notifications/message for this call.
	if m.logLevel != "" {
		sess.SetLogLevel(server.LogLevel(m.logLevel))
	} else {
		sess.SetLoggingEnabled(false)
	}
	// Attach an MRTR broker so server→client requests (sampling, elicitation,
	// roots) resolve statelessly: fulfilled from inputResponses on a retry, or
	// recorded as pending for an input_required result on the first round.
	sess.SetInputBroker(server.NewInputBroker(m.inputResponses, m.requestState))
	ctx = withRemoteTraceContext(ctx, m)
	ctx = protocol.ContextWithProtocolVersion(ctx, m.protocolVersion)
	return server.ContextWithSession(ctx, sess), nil
}

// withRemoteTraceContext joins the caller's distributed trace using the W3C
// Trace Context carried in `_meta`, so spans started within a handler parent onto
// the client's trace. It uses the globally-registered propagator (a no-op
// unless the application installed one). When a span is already active on ctx —
// the OTel tracing middleware runs outside this path and joins the trace itself
// — re-extracting would detach handler child spans from that span, so this
// leaves ctx untouched in that case.
func withRemoteTraceContext(ctx context.Context, m *modernMeta) context.Context {
	if m.traceparent == "" && m.tracestate == "" && m.baggage == "" {
		return ctx
	}
	if trace.SpanContextFromContext(ctx).IsValid() {
		return ctx
	}
	carrier := propagation.MapCarrier{}
	if m.traceparent != "" {
		carrier["traceparent"] = m.traceparent
	}
	if m.tracestate != "" {
		carrier["tracestate"] = m.tracestate
	}
	if m.baggage != "" {
		carrier["baggage"] = m.baggage
	}
	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}

// newSubscriptionID mints a stable, non-empty identifier for a
// subscriptions/listen call (MCP 2026-07-28). It is cryptographically random so
// a client cannot guess or collide with another listener's id. The value is
// what would populate _meta[protocol.MetaKeySubscriptionID] on the notifications
// delivered for this subscription.
func newSubscriptionID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// isCreateTaskResult reports a modern tools/call that already returned a
// CreateTaskResult (resultType "task"). That call is complete; task-level MRTR
// pauses belong on tasks/get, not on rewriting this response.
func isCreateTaskResult(resp *protocol.Response) bool {
	if resp == nil {
		return false
	}
	m, ok := resp.Result.(map[string]any)
	return ok && m[fieldResultType] == protocol.ResultTypeTask
}

// inputRequiredResponse converts a paused stateless handler into an MRTR
// input_required result (MCP 2026-07-28). It returns (response, true) when the
// request's broker recorded unfulfilled input requests — the handler called
// sampling/elicitation/roots without a supplied response — and (nil, false)
// otherwise, so the caller handles a genuine error normally.
func inputRequiredResponse(ctx context.Context, req *protocol.Request) (*protocol.Response, bool) {
	sess := server.SessionFromContext(ctx)
	if sess == nil {
		return nil, false
	}
	broker := sess.InputBroker()
	if broker == nil || !broker.HasPending() {
		return nil, false
	}
	return protocol.NewResponse(req.ID, broker.Result()), true
}

// withResultType stamps resultType:"complete" on a modern result that does not
// already carry one (server/discover and MRTR set their own). Legacy responses
// are left untouched — an absent resultType is treated as "complete" by clients.
func withResultType(resp *protocol.Response) {
	if resp == nil {
		return
	}
	if m, ok := resp.Result.(map[string]any); ok {
		if _, present := m["resultType"]; !present {
			m["resultType"] = protocol.ResultTypeComplete
		}
	}
}

// retiredInModern lists the methods a modern (2026-07-28) caller must not
// invoke: the stateless redesign removes the initialize/ping lifecycle
// (server/discover + per-request _meta replace the handshake), logging/setLevel
// (the log level travels in _meta), the resources subscribe/unsubscribe pair and
// the roots list-changed notification (subscriptions/listen + MRTR replace
// them), tasks/list (the tasks extension favors direct handles), tasks/result
// (replaced by polling tasks/get), and notifications/elicitation/complete
// (MRTR retries replace the URL-mode completion signal). A modern request for
// any of these gets MethodNotFound. Legacy (<=2025-11-25) callers never enter
// the modern path, so their initialize/ping back-compat probe is untouched.
var retiredInModern = map[string]bool{
	protocol.MethodInitialize:           true,
	protocol.MethodInitialized:          true,
	protocol.MethodPing:                 true,
	protocol.MethodLoggingSetLevel:      true,
	protocol.MethodResourcesSubscribe:   true,
	protocol.MethodResourcesUnsubscribe: true,
	protocol.MethodRootsListChanged:     true,
	protocol.MethodTasksList:            true,
	protocol.MethodTasksResult:          true,
	protocol.MethodElicitationComplete:  true,
}

// cacheableMethods are the read/list operations whose results carry a
// CacheableResult hint (ttlMs/cacheScope) in the modern protocol.
var cacheableMethods = map[string]bool{
	protocol.MethodToolsList:              true,
	protocol.MethodPromptsList:            true,
	protocol.MethodResourcesList:          true,
	protocol.MethodResourcesRead:          true,
	protocol.MethodResourcesTemplatesList: true,
	protocol.MethodServerDiscover:         true,
}

// defaultCacheTTLMs / defaultCacheScope are the CacheableResult values used
// when the server has not configured WithResultCache. A one-minute private
// TTL is a sensible default for mostly-static catalogs (tools/list etc.):
// clients MAY cache briefly without sharing across authorization contexts.
// Pass WithResultCache(0, "private") to advertise immediately-stale results.
const (
	defaultCacheTTLMs int64 = 60_000
	defaultCacheScope       = "private"
)

// applyCacheHint stamps ttlMs/cacheScope onto a cacheable modern result.
// CacheableResult makes both fields required; when WithResultCache is unset
// the defaults above are used. Existing values on the result are left alone
// (server/discover stamps its own).
func (h *requestHandler) applyCacheHint(method string, resp *protocol.Response) {
	if resp == nil || !cacheableMethods[method] {
		return
	}
	ttlMs, scope, ok := h.srv.ResultCache()
	if !ok {
		ttlMs, scope = defaultCacheTTLMs, defaultCacheScope
	}
	if m, mok := resp.Result.(map[string]any); mok {
		if _, present := m["ttlMs"]; !present {
			m["ttlMs"] = ttlMs
		}
		if scope != "" {
			if _, present := m["cacheScope"]; !present {
				m["cacheScope"] = scope
			}
		}
	}
}

// withServerInfoMeta stamps io.modelcontextprotocol/serverInfo onto a modern
// result's _meta (MCP 2026-07-28: servers SHOULD identify themselves on every
// response). Existing _meta keys, including a caller-supplied serverInfo, are
// preserved.
func (h *requestHandler) withServerInfoMeta(ctx context.Context, resp *protocol.Response) {
	if resp == nil {
		return
	}
	m, ok := resp.Result.(map[string]any)
	if !ok {
		return
	}
	meta, _ := m["_meta"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	if _, present := meta[protocol.MetaKeyServerInfo]; !present {
		meta[protocol.MetaKeyServerInfo] = serverInfoMap(h.srv.Manifest(), protocolVersionFrom(ctx))
	}
	m["_meta"] = meta
}

// modernizeError adapts a legacy protocol error to the modern code scheme: the
// resource-not-found code (mcp-go emits -32001; the spec's -32002 is likewise
// retired) is replaced by -32602 (Invalid params), per MCP 2026-07-28.
func modernizeError(err error) error {
	var mcpErr *protocol.Error
	if errors.As(err, &mcpErr) && mcpErr.Code == protocol.CodeNotFound {
		return &protocol.Error{Code: protocol.CodeInvalidParams, Message: mcpErr.Message, Data: mcpErr.Data}
	}
	return err
}
