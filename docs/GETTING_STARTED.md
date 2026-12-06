# Getting Started with Mote

**Mote: Model Context Protocol for Go.** Import path: `go.klarlabs.de/mote`
(package `mote`).

Mote is a Go framework for building [Model Context Protocol (MCP)](https://modelcontextprotocol.io/)
servers. You register tools, resources and prompts as typed Go functions;
Mote generates the JSON Schema, validates input, runs your middleware and
serves the result over stdio, Streamable HTTP, WebSocket or gRPC.

> Mote is not `github.com/mark3labs/mcp-go` and not the official
> `github.com/modelcontextprotocol/go-sdk`. Both use a package named `mcp`, with
> APIs unrelated to Mote's. The code on this page only works with
> `go.klarlabs.de/mote`. Mote was published as `go.klarlabs.de/mcp` up to
> v1.30.1; see the [migration guide](./MIGRATION.md#from-goklarlabsdemcp-to-goklarlabsdemote).

---

## Prerequisites

- **Go 1.25** or later
- Basic Go knowledge (packages, structs, functions)
- No prior MCP knowledge required

---

## Installation

```bash
go get go.klarlabs.de/mote@latest
```

---

## Your first MCP server

Create a file called `main.go`:

```go
package main

import (
    "context"
    "log"

    "go.klarlabs.de/mote"
)

// GreetInput defines the typed input for our tool.
// The struct tags control JSON serialization and schema generation.
type GreetInput struct {
    Name string `json:"name" jsonschema:"required,description=Name to greet"`
}

func main() {
    // Create a new MCP server with metadata.
    // This info is exposed to clients during the MCP handshake.
    srv := mote.NewServer(mote.ServerInfo{
        Name:    "hello-server",
        Version: "0.1.0",
    })

    // Register a tool with a typed handler.
    // The input struct is automatically converted to a JSON Schema
    // and validated before your handler is called.
    srv.Tool("greet").
        Description("Generate a greeting message").
        Handler(func(ctx context.Context, input GreetInput) (string, error) {
            return "Hello, " + input.Name + "!", nil
        })

    // Start the server using stdio transport.
    // This is the standard transport for CLI tools and AI agents.
    if err := mote.ServeStdio(context.Background(), srv); err != nil {
        log.Fatal(err)
    }
}
```

---

## Running the server

Build and run:

```bash
go build -o hello-server
./hello-server
```

The server communicates over **stdio transport**—it reads JSON-RPC messages from stdin and writes responses to stdout. This is the standard transport for MCP servers used by CLI tools and AI agents like Claude Desktop.

To test it manually, you can pipe JSON-RPC requests to the server, but in practice, an MCP client (like an AI agent) handles this communication for you.

---

## What you get for free

By defining a typed handler, Mote automatically provides:

- **Typed input** — Your handler receives a strongly-typed Go struct, not `map[string]any`
- **Automatic JSON Schema** — The schema is generated from your struct and exposed via MCP introspection
- **Input validation** — Invalid input is rejected before your handler runs
- **MCP-compliant errors** — A returned Go error becomes a tool execution error (`isError: true`)
- **Context propagation** — Cancellation and deadlines work out of the box

---

## Adding middleware

Middleware wraps your handlers to add cross-cutting concerns. Use the built-in middleware stack for production defaults:

```go
package main

import (
    "context"
    "log"
    "log/slog"
    "time"

    "go.klarlabs.de/mote"
)

type GreetInput struct {
    Name string `json:"name" jsonschema:"required"`
}

func main() {
    srv := mote.NewServer(mote.ServerInfo{
        Name:    "hello-server",
        Version: "0.1.0",
    })

    srv.Tool("greet").
        Description("Generate a greeting message").
        Handler(func(ctx context.Context, input GreetInput) (string, error) {
            return "Hello, " + input.Name + "!", nil
        })

    // mote.Logger is a four-method interface; *slog.Logger needs a small adapter.
    logger := slogLogger{slog.Default()}

    // DefaultMiddlewareWithTimeout provides:
    // - Panic recovery (prevents crashes)
    // - Request ID injection (for tracing)
    // - Timeout enforcement (prevents hung requests)
    // - Structured logging (observability)
    stack := mote.DefaultMiddlewareWithTimeout(logger, 30*time.Second)

    if err := mote.ServeStdio(context.Background(), srv, mote.WithMiddleware(stack...)); err != nil {
        log.Fatal(err)
    }
}

// slogLogger adapts *slog.Logger to mote.Logger.
// Log to stderr: on the stdio transport, stdout carries the protocol.
type slogLogger struct{ l *slog.Logger }

func attrs(fields []mote.LogField) []any {
    out := make([]any, 0, len(fields)*2)
    for _, f := range fields {
        out = append(out, f.Key, f.Value)
    }
    return out
}

func (s slogLogger) Debug(msg string, f ...mote.LogField) { s.l.Debug(msg, attrs(f)...) }
func (s slogLogger) Info(msg string, f ...mote.LogField)  { s.l.Info(msg, attrs(f)...) }
func (s slogLogger) Warn(msg string, f ...mote.LogField)  { s.l.Warn(msg, attrs(f)...) }
func (s slogLogger) Error(msg string, f ...mote.LogField) { s.l.Error(msg, attrs(f)...) }
```

---

## Running over HTTP

The same server can run over Streamable HTTP. Just change the transport:

```go
// Instead of:
// mote.ServeStdio(ctx, srv)

// Use:
mote.ServeHTTP(ctx, srv, ":8080",
    mote.WithReadTimeout(30*time.Second),
    mote.WithWriteTimeout(30*time.Second),
)
```

This exposes:

- `POST /mcp` — the Streamable HTTP endpoint. By default it is stateless
  (MCP 2026-07-28); a reply is plain JSON or an SSE stream, depending on the
  request's `Accept` header.
- `GET /health` and `GET /healthz` — health checks

Pass `mote.WithStreamableStateful()` for session-based Streamable HTTP
(2025-03-26, `Mcp-Session-Id`), or `mote.WithLegacyHTTP()` for the retired
HTTP+SSE split.

The key point: **same server, different transport**. Your tools, resources, and prompts work identically regardless of how clients connect.

---

## Next steps

Now that you have a basic server running, explore more capabilities:

- **[Tools](../examples/basic/)** — Define more tools with complex input types
- **[Resources](../examples/resources/)** — Expose data via URI templates
- **[Prompts](../examples/prompts/)** — Create parameterized prompt templates
- **[Middleware](../examples/middleware/)** — Add rate limiting, timeouts, and custom middleware
- **[Comparison Guide](./COMPARISON.md)** — How Mote differs from mark3labs/mcp-go and the official Go SDK
