package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.klarlabs.de/mote/protocol"
	"go.klarlabs.de/mote/transport"
)

// HTTPTransport speaks JSON-RPC to an MCP server over HTTP. It mirrors
// the wire format served by transport.HTTP at the /mcp endpoint:
// every request is POSTed as application/json and the response body
// is the matching JSON-RPC response.
//
// The transport is safe for concurrent use: the underlying
// http.Client serializes connection reuse, and Send carries no shared
// per-request state.
type HTTPTransport struct {
	endpoint   string
	httpClient *http.Client
	headers    http.Header
	// clientID correlates this transport's POSTs with its server-push (SSE)
	// stream so the server can target resource-updated notifications.
	clientID string
	// maxResponseBytes caps how many bytes Send reads from a response body. A
	// malicious or malfunctioning server could otherwise stream an unbounded
	// body and OOM the client.
	maxResponseBytes int64

	// Streamable-HTTP session state (MCP 2025-03-26). A server may assign a
	// session id on the initialize response (Mcp-Session-Id) which subsequent
	// requests must echo. Guarded by mu since Send may be called concurrently.
	mu              sync.Mutex
	sessionID       string
	protocolVersion string
}

// DefaultMaxResponseBytes bounds a single JSON-RPC HTTP response body. It
// matches the 16MB stdio frame cap so both transports agree on the largest
// message they will accept. Override via WithMaxResponseBytes.
const DefaultMaxResponseBytes int64 = 16 * 1024 * 1024

// HTTPTransportOption configures an HTTPTransport.
type HTTPTransportOption func(*httpTransportOptions)

type httpTransportOptions struct {
	httpClient       *http.Client
	headers          http.Header
	caBundle         *x509.CertPool
	insecure         bool
	timeout          time.Duration
	endpoint         string
	maxResponseBytes int64
}

// WithHTTPClient overrides the http.Client used for requests. This is the only
// auth hook: mcp-go never handles tokens or credentials, so inject your auth
// transport (API key, bearer, mTLS) on the supplied client. When supplied,
// WithCABundle / WithInsecureSkipVerify / WithRequestTimeout become no-ops on
// the transport TLS configuration — the caller is expected to have set those on
// the supplied client.
func WithHTTPClient(c *http.Client) HTTPTransportOption {
	return func(o *httpTransportOptions) { o.httpClient = c }
}

// WithHTTPHeader attaches a static header to every outbound request.
// Repeated calls accumulate; pass the same key twice to send multiple
// values. Use for forwarding tenant headers, telemetry headers, etc.
func WithHTTPHeader(key, value string) HTTPTransportOption {
	return func(o *httpTransportOptions) {
		if o.headers == nil {
			o.headers = http.Header{}
		}
		o.headers.Add(key, value)
	}
}

// WithCABundle pins the set of CAs used to verify the upstream TLS
// certificate. Use this when the operator runs a private MCP server
// behind their own PKI. Ignored when WithHTTPClient supplies a fully
// configured client.
func WithCABundle(pool *x509.CertPool) HTTPTransportOption {
	return func(o *httpTransportOptions) { o.caBundle = pool }
}

// WithInsecureSkipVerify disables TLS certificate verification.
// Dangerous; only useful for local development. Ignored when
// WithHTTPClient supplies a fully configured client.
func WithInsecureSkipVerify() HTTPTransportOption {
	return func(o *httpTransportOptions) { o.insecure = true }
}

// WithRequestTimeout sets the per-request timeout on the underlying
// http.Client. The Send context still applies and overrides this when
// it expires sooner. Default: 30s.
func WithRequestTimeout(d time.Duration) HTTPTransportOption {
	return func(o *httpTransportOptions) { o.timeout = d }
}

// WithEndpointPath overrides the URL path used for requests. The
// default ("/mcp") matches transport.HTTP. Use this only when an
// operator runs the server behind a path-rewriting proxy.
func WithEndpointPath(path string) HTTPTransportOption {
	return func(o *httpTransportOptions) { o.endpoint = path }
}

// WithMaxResponseBytes caps how many bytes the transport reads from a server
// response body. Responses larger than the cap fail with an error rather than
// being read into memory, bounding a malicious server's ability to OOM the
// client. A non-positive value restores the default (DefaultMaxResponseBytes).
func WithMaxResponseBytes(n int64) HTTPTransportOption {
	return func(o *httpTransportOptions) { o.maxResponseBytes = n }
}

// NewHTTPTransport constructs a transport that POSTs JSON-RPC
// requests to the supplied base URL. The base URL must include a
// scheme (http or https) and host; the transport appends "/mcp" by
// default (override via WithEndpointPath).
//
// Returns an error when baseURL is malformed or supplies a scheme
// other than http/https.
func NewHTTPTransport(baseURL string, opts ...HTTPTransportOption) (*HTTPTransport, error) {
	if baseURL == "" {
		return nil, errors.New("mcp-go/client: HTTP transport requires a base URL")
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base URL: %w", err)
	}
	switch u.Scheme {
	case "http", "https":
	default:
		return nil, fmt.Errorf("HTTP transport scheme %q not supported (use http or https)", u.Scheme)
	}
	if u.Host == "" {
		return nil, errors.New("HTTP transport base URL missing host")
	}

	options := httpTransportOptions{
		timeout:          30 * time.Second,
		endpoint:         "/mcp",
		maxResponseBytes: DefaultMaxResponseBytes,
	}
	for _, o := range opts {
		o(&options)
	}
	if options.maxResponseBytes <= 0 {
		options.maxResponseBytes = DefaultMaxResponseBytes
	}

	endpoint := joinURL(u, options.endpoint)

	client := options.httpClient
	if client == nil {
		client = buildHTTPClient(options)
	}

	headers := options.headers
	if headers == nil {
		headers = http.Header{}
	}
	headers.Set("Content-Type", "application/json")
	// Streamable-HTTP requires advertising both content types: a server may reply
	// with a single JSON object or an SSE stream carrying the JSON-RPC response.
	headers.Set("Accept", "application/json, text/event-stream")

	return &HTTPTransport{
		endpoint:         endpoint,
		httpClient:       client,
		headers:          headers,
		clientID:         newClientID(),
		maxResponseBytes: options.maxResponseBytes,
		protocolVersion:  protocol.MCPVersion,
	}, nil
}

// SetProtocolVersion updates the MCP-Protocol-Version header sent on subsequent
// requests (typically after initialize negotiates a revision).
func (t *HTTPTransport) SetProtocolVersion(v string) {
	if t == nil || v == "" {
		return
	}
	t.mu.Lock()
	t.protocolVersion = v
	t.mu.Unlock()
}

// newClientID mints a random identifier correlating POSTs with the SSE stream.
func newClientID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// rand.Read never fails on supported platforms; fall back defensively.
		return "client"
	}
	return hex.EncodeToString(b[:])
}

func buildHTTPClient(o httpTransportOptions) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if o.caBundle != nil || o.insecure {
		tr.TLSClientConfig = &tls.Config{
			RootCAs:            o.caBundle,
			InsecureSkipVerify: o.insecure, //nolint:gosec // Opt-in via WithInsecureSkipVerify.
			MinVersion:         tls.VersionTLS12,
		}
	}
	return &http.Client{
		Timeout:       o.timeout,
		Transport:     tr,
		CheckRedirect: refuseCrossHostRedirect,
	}
}

// refuseCrossHostRedirect blocks redirects that change host. WithHTTPHeader is
// the auth hook (e.g. X-API-Key); Go only strips Authorization/Cookie on a
// cross-host redirect, not arbitrary custom headers, so following a
// server-supplied 3xx to another host would leak those credentials to an
// attacker. Same-host redirects (path/scheme upgrades) remain allowed, capped
// at Go's default of 10 hops. Only applies to the transport's built-in client;
// a client supplied via WithHTTPClient keeps its own CheckRedirect.
func refuseCrossHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	if req.URL.Host != via[0].URL.Host {
		return fmt.Errorf("mcp-go/client: refusing cross-host redirect from %q to %q", via[0].URL.Host, req.URL.Host)
	}
	if len(via) >= 10 {
		return errors.New("mcp-go/client: stopped after 10 redirects")
	}
	return nil
}

func joinURL(base *url.URL, path string) string {
	if path == "" {
		return base.String()
	}
	cloned := *base
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	cloned.Path = strings.TrimRight(cloned.Path, "/") + path
	return cloned.String()
}

// applyOutboundHeaders stamps static transport headers, per-request context
// headers (e.g. Mcp-Param-*), session id, and the SEP-2243 routing headers.
func (t *HTTPTransport) applyOutboundHeaders(ctx context.Context, httpReq *http.Request, req *protocol.Request) {
	for k, vs := range t.headers {
		for _, v := range vs {
			httpReq.Header.Add(k, v)
		}
	}
	if extra := transport.RequestHeadersFromContext(ctx); extra != nil {
		for k, vs := range extra {
			for _, v := range vs {
				httpReq.Header.Set(k, v)
			}
		}
	}
	t.mu.Lock()
	sid := t.sessionID
	ver := t.protocolVersion
	t.mu.Unlock()
	if sid != "" {
		httpReq.Header.Set("Mcp-Session-Id", sid)
	}
	if ver == "" {
		ver = protocol.MCPVersion
	}
	httpReq.Header.Set(protocol.HeaderProtocolVersion, ver)
	httpReq.Header.Set(protocol.HeaderMethod, req.Method)
	if name, ok := clientRouteName(req); ok && name != "" {
		httpReq.Header.Set(protocol.HeaderName, name)
	}
}

// Send marshals the JSON-RPC request, POSTs it to the configured
// endpoint, and returns the decoded response. Network errors and
// non-2xx HTTP statuses surface as errors; a JSON-RPC-level error
// (resp.Error != nil) is preserved on the returned response so the
// Client can surface protocol errors cleanly.
func (t *HTTPTransport) Send(ctx context.Context, req *protocol.Request) (*protocol.Response, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, t.postURL(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	t.applyOutboundHeaders(ctx, httpReq, req)

	resp, err := t.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("post request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	// Bound the read: an untrusted server must not be able to stream an
	// unbounded body and OOM the client. Read one byte past the cap so an
	// exactly-at-cap body still succeeds while an over-cap body is detected.
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, t.maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if int64(len(respBody)) > t.maxResponseBytes {
		return nil, fmt.Errorf("mcp-go/client: response exceeds %d byte limit", t.maxResponseBytes)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &HTTPStatusError{
			Status:  resp.StatusCode,
			Body:    truncate(respBody, 512),
			Headers: resp.Header.Clone(),
		}
	}

	// Capture a server-assigned streamable-HTTP session id (set on initialize).
	if got := resp.Header.Get("Mcp-Session-Id"); got != "" {
		t.mu.Lock()
		t.sessionID = got
		t.mu.Unlock()
	}

	// A streamable-HTTP server may answer with a single JSON object or an SSE
	// stream whose data frames carry the JSON-RPC response.
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		out, err := responseFromSSE(respBody, req.ID)
		if err != nil {
			return nil, err
		}
		return out, nil
	}

	var out protocol.Response
	if err := json.Unmarshal(respBody, &out); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return &out, nil
}

// responseFromSSE extracts the JSON-RPC response from an SSE body. It scans
// `data:` frames (concatenating multi-line data per event) and returns the
// frame whose id matches the request id. A mismatched id is never accepted as
// the response: correlating an awaited request with an unrelated server frame
// would let a server answer request A with the result meant for B. When the
// request carried no id (want == ""), correlation is impossible, so the first
// result/error frame is accepted.
func responseFromSSE(body []byte, reqID json.RawMessage) (*protocol.Response, error) {
	want := strings.TrimSpace(string(reqID))
	var data strings.Builder
	flush := func() (*protocol.Response, bool) {
		defer data.Reset()
		payload := strings.TrimSpace(data.String())
		if payload == "" {
			return nil, false
		}
		var r protocol.Response
		if json.Unmarshal([]byte(payload), &r) != nil {
			return nil, false
		}
		if r.Result == nil && r.Error == nil {
			return nil, false
		}
		if want == "" {
			// No id to correlate on: accept the first usable frame.
			return &r, true
		}
		if strings.TrimSpace(string(r.ID)) == want {
			return &r, true
		}
		return nil, false
	}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimSpace(line[len("data:"):]))
		case line == "": // event boundary
			if r, ok := flush(); ok {
				return r, nil
			}
		}
	}
	if r, ok := flush(); ok {
		return r, nil
	}
	if want != "" {
		return nil, fmt.Errorf("no JSON-RPC response matching id %s in SSE stream", want)
	}
	return nil, fmt.Errorf("no JSON-RPC response in SSE stream")
}

// Close releases idle connections held by the underlying http.Client.
// The transport itself is reusable after Close — Send opens a new
// connection on the next call.
func (t *HTTPTransport) Close() error {
	if c, ok := t.httpClient.Transport.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
	return nil
}

// HTTPStatusError signals a non-2xx HTTP response from the server.
// Callers can branch on Status to decide between retry-on-5xx and
// fail-fast-on-4xx semantics.
type HTTPStatusError struct {
	Status  int
	Body    string
	Headers http.Header
}

// Error implements error.
func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("mcp HTTP %d: %s", e.Status, e.Body)
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "...(truncated)"
}

func clientRouteName(req *protocol.Request) (string, bool) {
	var params struct {
		Name string `json:"name"`
		URI  string `json:"uri"`
	}
	switch req.Method {
	case protocol.MethodToolsCall, protocol.MethodPromptsGet:
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &params)
		}
		return params.Name, true
	case protocol.MethodResourcesRead:
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &params)
		}
		return params.URI, true
	default:
		return "", false
	}
}
