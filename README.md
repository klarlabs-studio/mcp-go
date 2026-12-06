# Mote: Model Context Protocol for Go

**Import path: `go.klarlabs.de/mote`** (package `mote`)

Mote is an independent Go framework for MCP servers and clients. It is not
mark3labs/mcp-go or the official modelcontextprotocol/go-sdk (both use package
`mcp`, with different APIs). In Mote you register tools as typed Go functions
through a builder (`srv.Tool("x").Handler(fn)`), and one middleware chain
wraps every request.

[![Go Reference](https://pkg.go.dev/badge/go.klarlabs.de/mote.svg)](https://pkg.go.dev/go.klarlabs.de/mote)
[![Go Report Card](https://goreportcard.com/badge/go.klarlabs.de/mote)](https://goreportcard.com/report/go.klarlabs.de/mote)
[![CI](https://github.com/klarlabs-studio/mcp-go/actions/workflows/ci.yml/badge.svg)](https://github.com/klarlabs-studio/mcp-go/actions/workflows/ci.yml)
![Coverage](https://raw.githubusercontent.com/klarlabs-studio/mcp-go/badges/.badges/main/coverage.svg)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)

| | |
|---|---|
| Module / import path | `go.klarlabs.de/mote` |
| Repository | [github.com/klarlabs-studio/mcp-go](https://github.com/klarlabs-studio/mcp-go) |
| First release under this path | v1.31.0 (same API as `go.klarlabs.de/mcp` v1.30.1) |
| Go | 1.26 or later |
| MCP revisions | 2024-11-05 through 2026-07-28, negotiated per request |
| Transports | stdio, Streamable HTTP, WebSocket, gRPC |

```bash
go get go.klarlabs.de/mote@latest
```

> **Coming from `go.klarlabs.de/mcp`?** Mote was published as "Klarlabs mcp-go"
> under that path up to v1.30.1. The API is unchanged; only the import path
> (`go.klarlabs.de/mote`) and the package name (`mote`) are new. Existing code
> keeps compiling: `go.klarlabs.de/mcp` v1.31.0 is a deprecated module that
> forwards to Mote. See [Migrating from go.klarlabs.de/mcp](./docs/MIGRATION.md#from-goklarlabsdemcp-to-goklarlabsdemote)
> for the one-command switch.

---

## Why Mote?

Building an MCP server directly on top of SDKs means repeatedly solving the same problems:

- input decoding & validation
- schema generation
- error handling
- middleware (timeouts, logging, limits)
- transport wiring (stdio vs HTTP)

**Mote solves these once — idiomatically, safely, and with great DX.**

---

## Quickstart (5 minutes)

```go
package main

import (
    "context"
    "log"

    "go.klarlabs.de/mote"
)

func main() {
    srv := mote.NewServer(mote.ServerInfo{
        Name:    "example",
        Version: "0.1.0",
    })

    srv.Tool("hello").
        Description("Say hello").
        Handler(func(ctx context.Context, in struct{ Name string `json:"name"` }) (string, error) {
            return "Hello " + in.Name, nil
        })

    log.Fatal(mote.ServeStdio(context.Background(), srv))
}
```

**That's it:**

- Typed input
- Automatic JSON Schema
- MCP-compliant responses
- No manual routing or validation

---

## Core Features

### Typed MCP tools

Define tools using strongly-typed Go structs. Invalid input never reaches your business logic.

```go
type SearchInput struct {
    Query string `json:"query" jsonschema:"required"`
    Limit int    `json:"limit"`
}

srv.Tool("search").
    Description("Search for items").
    Handler(func(ctx context.Context, input SearchInput) ([]string, error) {
        // Your search logic here
        return []string{"result1", "result2"}, nil
    })
```

### Automatic JSON Schema

Schemas are derived from Go structs and:

- validated automatically
- exposed via MCP introspection
- kept in sync with code

No manual schema maintenance.

---

### Gin-style middleware

Apply cross-cutting concerns consistently:

```go
srv.Use(
    middleware.Recover(),
    middleware.Timeout(5*time.Second),
    middleware.RequestID(),
    middleware.Logging(logger),
)
```

**Use cases:**

- caller-supplied authz (Mote ships no auth — terminate it in your own middleware/transport)
- rate limiting
- tracing
- metrics
- panic recovery

---

### Multiple transports

Run the same server over:

- **stdio** (CLI / agent use)
- **Streamable HTTP** (service deployments; `ServeHTTP` default)
- **WebSocket** (bidirectional communication)
- **gRPC** (high-performance service-to-service)

```go
// Stdio for CLI tools
mote.ServeStdio(ctx, srv)

// Streamable HTTP (stateless 2026-07-28 by default)
mote.ServeHTTP(ctx, srv, ":8080")

// Session-negotiated Streamable HTTP (2025-03-26)
mote.ServeHTTP(ctx, srv, ":8080", mote.WithStreamableStateful())

// Retired HTTP+SSE split
mote.ServeHTTP(ctx, srv, ":8080", mote.WithLegacyHTTP())

// WebSocket for bidirectional communication
mote.ServeWebSocket(ctx, srv, ":8081")

// gRPC for high-performance service-to-service
mote.ServeGRPC(ctx, srv, ":9090")
```

### MCP Apps Support

Build tools with interactive UIs using the [MCP Apps extension](https://modelcontextprotocol.io/specification/2025-06-18/extensions/apps). Tools declare a `ui://` resource URI via `UIResource()`, and the linked HTML resource is rendered as a sandboxed iframe in supported hosts like Claude Desktop.

```go
srv.Tool("visualize").
    Description("Visualize data interactively").
    UIResource("ui://my-app/visualizer").
    Handler(func(input VisualizeInput) (any, error) {
        return getData(input.ID), nil
    })

// Serve the UI as a resource with the MCP Apps MIME type
srv.Resource("ui://my-app/visualizer").
    Name("Visualizer").
    MimeType("text/html;profile=mcp-app").
    Handler(func(ctx context.Context, uri string, params map[string]string) (*mote.ResourceContent, error) {
        return &mote.ResourceContent{
            URI:      uri,
            MimeType: "text/html;profile=mcp-app",
            Text:     visualizerHTML,
        }, nil
    })
```

`UIResource()` sets `_meta.ui.resourceUri` on both `tools/list` and `tools/call` responses, telling MCP hosts to render the linked resource as an interactive app alongside tool results.

#### Building the HTML resource

The HTML resource must be a **single self-contained file** (inline CSS, JS, no external requests). The recommended stack:

- **[`@modelcontextprotocol/ext-apps`](https://www.npmjs.com/package/@modelcontextprotocol/ext-apps)** — Client SDK for the MCP Apps postMessage protocol (handles `ui/initialize` handshake, receives tool results)
- **Vite + [`vite-plugin-singlefile`](https://www.npmjs.com/package/vite-plugin-singlefile)** — Bundles everything into one HTML file
- **Go `embed.FS`** — Embeds the built HTML files into the Go binary

#### Common pitfalls

**Vue/React string templates and the runtime compiler.** If you use Vue's `defineComponent` with a `template` string (instead of `.vue` SFCs), Vite's default Vue build is **runtime-only** and cannot compile templates at runtime. The iframe will render empty with no error. Fix this by aliasing Vue to the full build in `vite.config.ts`:

```ts
// vite.config.ts
export default defineConfig({
  resolve: {
    alias: {
      vue: "vue/dist/vue.esm-bundler.js",
    },
  },
});
```

**No TypeScript in runtime-compiled templates.** Vue's runtime template compiler only understands JavaScript. TypeScript syntax like `as any` or `: string` in template expressions will throw `SyntaxError: Unexpected identifier`. Move type assertions to `setup()` or use computed properties.

**Resource MIME type.** Use `text/html;profile=mcp-app` (not plain `text/html`) so hosts recognize the resource as an MCP App.

#### Working example

[**Roady**](https://github.com/felixgeelhaar/roady) ships 14 MCP Apps (D3.js charts, task boards, interactive dashboards) built with Mote. See [`app/`](https://github.com/felixgeelhaar/roady/tree/main/app) for the Vue + Vite + singlefile setup and [`internal/infrastructure/mcp/`](https://github.com/felixgeelhaar/roady/tree/main/internal/infrastructure/mcp) for the Go resource registration.

---

### Production-ready defaults

- strict JSON decoding
- safe error mapping
- graceful shutdown
- context propagation everywhere

You can opt out — but safety is the default.

---

## How is Mote different from other Go MCP libraries?

The other two Go MCP libraries both use the package name `mcp`, and so did Mote
before v1.31.0. Code written for one library does not compile against
another, so check the import path first:

| | Mote (this repo) | mark3labs/mcp-go | Official Go SDK |
|---|---|---|---|
| Import path | `go.klarlabs.de/mote` | `github.com/mark3labs/mcp-go/mcp`, `.../server` | `github.com/modelcontextprotocol/go-sdk/mcp` |
| Package name | `mote` | `mcp`, `server` | `mcp` |
| Create a server | `mote.NewServer(mote.ServerInfo{Name: ..., Version: ...})` | `server.NewMCPServer(name, version, ...)` | `mcp.NewServer(&mcp.Implementation{...}, opts)` |
| Register a tool | `srv.Tool("name").Description(...).Handler(fn)` | `s.AddTool(mcp.NewTool(...), handler)` | `mcp.AddTool(server, &mcp.Tool{...}, handler)` |
| Serve over stdio | `mote.ServeStdio(ctx, srv)` | `server.ServeStdio(s)` | `server.Run(ctx, &mcp.StdioTransport{})` |

What Mote is built around:

- **Builder registration with plain Go handlers.** `Handler` accepts
  `func(In) (Out, error)` or `func(context.Context, In) (Out, error)`. The input
  schema is generated from `In`, arguments are validated before the handler
  runs, and `Out` is serialized to MCP content for you.
- **Middleware** with the signature `func(next HandlerFunc) HandlerFunc`, plus
  built-ins (recover, request ID, timeout, logging, rate and size limits,
  OpenTelemetry, audit).
- **One server, several transports:** stdio, Streamable HTTP (stateless
  2026-07-28 by default, session-based 2025-03-26 opt-in), WebSocket and gRPC.
- **Spec revisions negotiated per request**, from 2024-11-05 through the
  stateless 2026-07-28 revision (`server/discover`, `subscriptions/listen`,
  input-required retries), on the v1 module path.
- **A client SDK** (`go.klarlabs.de/mote/client`) and **test helpers**
  (`go.klarlabs.de/mote/testutil`) in the same module.

Moving code over from mark3labs/mcp-go or the official SDK? See the
[migration guide](./docs/MIGRATION.md).

---

## When should you use Mote?

**Use Mote if you:**

- are building real MCP services, not just experiments
- want typed APIs and validation
- need rate and size limits, timeouts and observability
- deploy MCP servers in production

If you want raw protocol access only, an SDK may be a better fit.

---

## Used by

- **[Roady](https://github.com/felixgeelhaar/roady)** — Planning-first system of record with 14 interactive MCP Apps (D3.js visualizations, task boards, dashboards)
- **Obvia** — Incident automation & AIOps tooling
- Internal MCP services and experiments

Want to add your project? Open a PR!

---

## Installation

```bash
go get go.klarlabs.de/mote
```

Requires Go 1.26 or later.

---

## Documentation

- [API Reference](https://pkg.go.dev/go.klarlabs.de/mote)
- [Getting Started](./docs/GETTING_STARTED.md)
- [Migration guide](./docs/MIGRATION.md): from `go.klarlabs.de/mcp`, mark3labs/mcp-go or the official SDK
- [ADR 0001: module path go.klarlabs.de/mote](./docs/adr/0001-module-path-mote.md)
- [Comparison: Mote vs mark3labs/mcp-go vs the official Go SDK](./docs/COMPARISON.md)
- [Examples](./examples/)
- [MCP Specification](https://spec.modelcontextprotocol.io/)

---

## Examples

### Tools

Tools are functions that can be called by the AI model:

```go
type CalculateInput struct {
    Operation string  `json:"operation" jsonschema:"required"`
    A         float64 `json:"a" jsonschema:"required"`
    B         float64 `json:"b" jsonschema:"required"`
}

srv.Tool("calculate").
    Description("Perform arithmetic operations").
    Handler(func(input CalculateInput) (float64, error) {
        switch input.Operation {
        case "add":
            return input.A + input.B, nil
        case "multiply":
            return input.A * input.B, nil
        default:
            return 0, fmt.Errorf("unknown operation: %s", input.Operation)
        }
    })
```

#### Return Type Flexibility

Tool handlers can return any JSON-serializable type. The framework automatically handles serialization:

```go
// String returns are used as-is
srv.Tool("greet").
    Handler(func(input GreetInput) (string, error) {
        return "Hello, " + input.Name, nil
    })

// Structs are automatically JSON-serialized
type StatusResult struct {
    Status  string `json:"status"`
    Count   int    `json:"count"`
    Healthy bool   `json:"healthy"`
}

srv.Tool("status").
    Handler(func(input StatusInput) (StatusResult, error) {
        return StatusResult{
            Status:  "ok",
            Count:   42,
            Healthy: true,
        }, nil
    })
// Response text: {"status":"ok","count":42,"healthy":true}

// Maps and slices work too
srv.Tool("list").
    Handler(func(input ListInput) (map[string]any, error) {
        return map[string]any{
            "items": []string{"a", "b", "c"},
            "total": 3,
        }, nil
    })
```

This ensures compliance with the MCP specification which requires the `text` field to always be a string.

#### Structured Content

Tools can return typed structured data alongside text content blocks using `OutputSchema` and `StructuredResult`:

```go
type TableOutput struct {
    Headers []string   `json:"headers"`
    Rows    [][]string `json:"rows"`
}

srv.Tool("extract_table").
    Description("Extract table data from a page").
    OutputSchema(TableOutput{}).
    Handler(func(ctx context.Context, input ExtractInput) (mote.StructuredResult, error) {
        return mote.StructuredResult{
            Content:           []mote.Content{mote.NewTextContent("Found 3 rows")},
            StructuredContent: map[string]any{"headers": []string{"name", "age"}, "rows": [][]string{{"Alice", "30"}}},
        }, nil
    })
```

The response includes both `content` (text blocks for display) and `structuredContent` (typed data matching the output schema). Clients that understand `structuredContent` can render it natively (tables, trees, etc.).

#### Dynamic Tool Registration

Add and remove tools at runtime, then notify connected clients:

```go
// Add a tool dynamically
srv.Tool("fill_form").Handler(fillFormHandler)

// Notify clients that the tool list changed
session := mote.SessionFromContext(ctx)
session.NotifyToolListChanged()

// Remove a tool when it's no longer relevant
srv.RemoveTool("fill_form")
session.NotifyToolListChanged()

// Same pattern works for resources and prompts
srv.RemoveResource("config://temp")
session.NotifyResourceListChanged()

srv.RemovePrompt("onboarding")
session.NotifyPromptListChanged()
```

### Resources

Resources expose data via URI templates:

```go
srv.Resource("file://{path}").
    Name("File").
    Description("Read file content").
    MimeType("text/plain").
    Handler(func(ctx context.Context, uri string, params map[string]string) (*mote.ResourceContent, error) {
        content, err := os.ReadFile(params["path"])
        if err != nil {
            return nil, err
        }
        return &mote.ResourceContent{
            URI:      uri,
            MimeType: "text/plain",
            Text:     string(content),
        }, nil
    })
```

### Prompts

Prompts are parameterized message templates:

```go
srv.Prompt("code-review").
    Description("Generate a code review prompt").
    Argument("language", "Programming language", true).
    Handler(func(ctx context.Context, args map[string]string) (*mote.PromptResult, error) {
        return &mote.PromptResult{
            Messages: []mote.PromptMessage{
                {
                    Role:    "user",
                    Content: mote.TextContent{Type: "text", Text: fmt.Sprintf("Review this %s code:", args["language"])},
                },
            },
        }, nil
    })
```

### Tool Metadata

Attach arbitrary metadata to tools via `_meta`, or use the `UIResource` shorthand for MCP Apps:

```go
// Arbitrary metadata
srv.Tool("my-tool").
    Meta(map[string]any{"custom": "data"}).
    Handler(myHandler)

// MCP Apps shorthand — sets _meta.ui.resourceUri
srv.Tool("visualize").
    UIResource("ui://my-app/dashboard").
    Handler(vizHandler)
```

The `_meta` field is included in both `tools/list` and `tools/call` JSON-RPC responses.

### Middleware

Add cross-cutting concerns with middleware:

```go
// Use default production middleware stack.
// logger is any mote.Logger (see below).
stack := mote.DefaultMiddlewareWithTimeout(logger, 30*time.Second)

mote.ServeStdio(ctx, srv, mote.WithMiddleware(stack...))
```

`mote.Logger` is a small interface, not `*slog.Logger`. Adapt your logger with
four methods:

```go
type slogAdapter struct{ l *slog.Logger }

func (a slogAdapter) attrs(fields []mote.LogField) []any {
    out := make([]any, 0, len(fields)*2)
    for _, f := range fields {
        out = append(out, f.Key, f.Value)
    }
    return out
}

func (a slogAdapter) Debug(msg string, f ...mote.LogField) { a.l.Debug(msg, a.attrs(f)...) }
func (a slogAdapter) Info(msg string, f ...mote.LogField)  { a.l.Info(msg, a.attrs(f)...) }
func (a slogAdapter) Warn(msg string, f ...mote.LogField)  { a.l.Warn(msg, a.attrs(f)...) }
func (a slogAdapter) Error(msg string, f ...mote.LogField) { a.l.Error(msg, a.attrs(f)...) }

var logger mote.Logger = slogAdapter{slog.Default()}
```

Built-in middleware:

- `Recover()` - Catch panics and convert to errors
- `RequestID()` - Inject unique request IDs
- `Timeout(d)` - Enforce request deadlines
- `Logging(logger)` - Structured request logging
- `RateLimit()` - Request throttling
- `SizeLimit()` - Request size limits
- `OTel()` - OpenTelemetry tracing and metrics
- `Audit()` - Request/response audit logging
- `Tracing()` - Correlation and trace ID propagation

> **Authentication is out of scope.** Mote never handles tokens, OAuth
> flows, or credentials. On the client, inject auth via the supplied
> `http.Client` transport (`mote.WithHTTPClient`). On the server, terminate auth
> at the transport/proxy layer or in your own middleware.

### Enterprise Features

#### Horizontal Scaling with SessionStore

Session-based HTTP (`WithStreamableStateful`) keeps session state in a
`transport.SessionStore`. The default is an in-memory store; plug in a shared
store for load-balanced deployments (a Redis implementation lives in
[`examples/stores`](./examples/stores)):

```go
// Bounded in-memory store (the default), here with a custom cap
store := transport.NewInMemoryStore(transport.WithMaxSessions(50_000))

mote.ServeHTTP(ctx, srv, ":8080",
    mote.WithStreamableStateful(),
    transport.WithSessionStore(store),
)
```

The stateless 2026-07-28 default needs no session store at all.

#### Server Discovery

Clients can discover MCP servers via `/.well-known/mcp`. For SEP-2127 Server
Cards, also publish `/mcp/server-card` and an AI Catalog:

```go
manifest := srv.Manifest()
discovery := mote.NewServerDiscovery(&manifest,
    mote.WithDiscoveryEndpoints(mote.ServerEndpoint{
        StreamableHTTP: "https://example.com/mcp",
    }),
    mote.WithDiscoveryOAuthMetadata(mote.OAuthMetadata{
        AuthorizationServers: []string{"https://auth.example.com"},
        ResourceIndicator:    "https://example.com/mcp",
    }),
    mote.WithDiscoveryAuthExtensions(mote.AuthExtensions{
        DPoP:  true,
        IDJAG: "https://auth.example.com/oauth/id-jag",
    }),
)
card := mote.NewServerCardFromDiscovery(discovery,
    mote.WithServerCardName("com.example/my-server"),
)

mote.ServeHTTP(ctx, srv, ":8080",
    mote.WithDiscovery(discovery),
    mote.WithServerCard(card),
)
```

See `docs/agent-identity.md` for the advertise-only EMA / DPoP stance.

#### Tasks for Long-Running Operations

Any tool can run as an MCP task. Declare task support on the tool; a client
that sends a task-augmented `tools/call` gets a task handle back immediately
and polls `tasks/get` / `tasks/result` (or cancels with `tasks/cancel`):

```go
srv.Tool("export-report").
    Description("Build a large report").
    TaskSupport(mote.TaskSupportOptional). // or TaskSupportRequired
    Handler(func(ctx context.Context, in ReportInput) (Report, error) {
        return buildReport(ctx, in) // ctx is cancelled by tasks/cancel
    })
```

### Tool Annotations

Mark tools with behavioral hints for clients:

```go
srv.Tool("read-config").
    Description("Read configuration").
    ReadOnly().
    Handler(readHandler)

srv.Tool("delete-user").
    Description("Delete a user account").
    Destructive().
    Handler(deleteHandler)

srv.Tool("update-setting").
    Description("Update a setting").
    Idempotent().
    Handler(updateHandler)
```

### Completion Support

Provide autocomplete suggestions for prompt arguments and resource URIs:

```go
srv.PromptCompletion("code-review").
    Handler(func(ctx context.Context, ref mote.CompletionRef, arg mote.CompletionArgument) (*mote.CompletionResult, error) {
        if arg.Name != "language" {
            return &mote.CompletionResult{}, nil
        }
        return &mote.CompletionResult{
            Values: []string{"go", "python", "typescript"},
        }, nil
    })

// Resource templates work the same way:
srv.ResourceCompletion("file://{path}").Handler(completePath)
```

### Bidirectional Communication

Servers can make requests back to clients via sessions:

Sampling, roots, and elicitation reach the client only when it declared the
capability. How they travel depends on the revision: a stateless 2026-07-28
request resolves them through an `input_required` result the client retries
with its answers, on any transport. An initialize-era session sends a real
server→client request, which `ServeStdio` supports; the other transports
return `ErrNoRequestSender` for now.

```go
// Request LLM completion from client (sampling)
session := mote.SessionFromContext(ctx)
result, _ := session.CreateMessage(ctx, &mote.CreateMessageRequest{
    Messages:  []mote.SamplingMessage{{Role: mote.RoleUser, Content: mote.Content{Type: "text", Text: "Summarize this"}}},
    MaxTokens: 512,
})

// Query client workspace roots
roots, _ := session.ListRoots(ctx)

// Send log messages to client (notifications/message)
session.Info("my-server", "Processing complete")
session.Log(mote.LogLevelWarning, "my-server", map[string]any{"retry": 3})

// Notify clients of resource changes
session.NotifyResourceUpdated("config://app")

// Elicitation — ask the user for structured input mid-task
elicitor := mote.ElicitFromContext(ctx)
if elicitor != nil {
    result, _ := elicitor.Elicit(ctx, &mote.ElicitRequest{
        Message: "Multiple fields match 'Name'. Which one?",
        RequestedSchema: map[string]any{
            "type": "object",
            "properties": map[string]any{
                "field": map[string]any{"type": "string", "enum": []string{"First Name", "Last Name"}},
            },
        },
    })
    if result.Action == "accept" {
        selectedField := result.Content["field"]
        // Use selectedField...
    }
}

// Channels — push messages proactively into the AI session
channel := mote.ChannelFromContext(ctx)
if channel != nil {
    channel.SendText("navigation", "Page navigated to /dashboard")
    channel.Send(&mote.ChannelMessage{
        Channel:  "network",
        Content:  mote.NewTextContent("API response received"),
        Data:     map[string]any{"status": 200, "url": "/api/users"},
        Priority: "high",
    })
}
```

### HTTP Transport

Serve over Streamable HTTP (one `/mcp` endpoint; stateless 2026-07-28 by default):

```go
mote.ServeHTTP(ctx, srv, ":8080",
    mote.WithReadTimeout(30*time.Second),
    mote.WithWriteTimeout(30*time.Second),
)
```

### WebSocket Transport

Serve over WebSocket for full-duplex communication:

```go
mote.ServeWebSocket(ctx, srv, ":8081",
    mote.WithWebSocketReadTimeout(30*time.Second),
    mote.WithWebSocketWriteTimeout(30*time.Second),
)
```

### gRPC Transport

Serve over gRPC with Protocol Buffers for high-performance service-to-service communication:

```go
mote.ServeGRPC(ctx, srv, ":9090",
    mote.WithGRPCShutdownTimeout(10*time.Second),
)
```

### Client SDK

Consume MCP servers programmatically:

```go
transport, _ := client.NewStdioTransport("./my-server")
c := client.New(transport, client.WithTimeout(10*time.Second))

info, _ := c.Initialize(ctx)
tools, _ := c.ListTools(ctx)
result, _ := c.CallTool(ctx, "search", SearchInput{Query: "hello"})
```

Against a 2026-07-28 server, a call that needs sampling, elicitation, or roots
returns a `*client.InputRequiredError` (`errors.Is(err, client.ErrInputRequired)`).
Declare what the client can answer with `client.WithCapabilities`, answer each
input request by its id, and retry:

```go
c := client.New(transport, client.WithCapabilities(map[string]any{"elicitation": map[string]any{}}))
_, err := c.CallTool(ctx, "greet", args)
var ir *client.InputRequiredError
if errors.As(err, &ir) {
    answers := map[string]any{}
    for id := range ir.InputRequests { // each is {Method, Params}
        answers[id] = map[string]any{"action": "accept", "content": map[string]any{"name": "Ada"}}
    }
    result, err = c.CallTool(ir.Retry(ctx, answers), "greet", args)
}
```

### Testing

Test MCP servers without transport overhead:

```go
func TestMyServer(t *testing.T) {
    srv := mote.NewServer(mote.ServerInfo{Name: "test", Version: "1.0.0"})
    srv.Tool("greet").Handler(greetHandler)

    tc := testutil.NewTestClient(t, srv)
    defer tc.Close()

    result, err := tc.CallTool("greet", map[string]any{"name": "World"})
    if err != nil {
        t.Fatal(err)
    }
    // result == "Hello, World!"
}
```

---

## JSON Schema Tags

Use struct tags to define JSON Schema for tool inputs:

```go
type SearchInput struct {
    Query    string   `json:"query" jsonschema:"required,description=Search query"`
    Limit    int      `json:"limit" jsonschema:"description=Max results,default=10"`
    Tags     []string `json:"tags" jsonschema:"description=Filter by tags"`
    MinScore float64  `json:"minScore" jsonschema:"minimum=0,maximum=1"`
}
```

Supported tags:

- `required` - Field is required
- `description=...` - Field description
- `default=...` - Default value
- `minimum=N` / `maximum=N` - Numeric bounds
- `enum=a|b|c` - Allowed values
- `header=Name` - Mirror the argument into an `Mcp-Param-Name` HTTP routing header (2026-07-28)

Tag keys are comma-separated, so a description may not contain a comma
followed by one of these keys. Fields without `required` are optional.

---

## Philosophy

- **Typed > dynamic**
- **Safe defaults > flexibility**
- **Frameworks create ecosystems**

Mote aims to be the default Go framework for MCP — boring, predictable, and a joy to use.

---

## Contributing

Contributions are welcome! Please read our [Contributing Guide](CONTRIBUTING.md).

## License

MIT License - see [LICENSE](LICENSE) for details. Forks are welcome; the
[trademark policy](TRADEMARK.md) explains how a fork may and may not use the
name Mote.
