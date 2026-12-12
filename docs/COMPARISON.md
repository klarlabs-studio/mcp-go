# Mote, mark3labs/mcp-go and the official Go SDK

Three Go libraries implement the Model Context Protocol (MCP). mark3labs/mcp-go
and the official SDK both expose a package named `mcp`, and Mote did too
before v1.31.0 (as `go.klarlabs.de/mcp`). Their APIs are unrelated, so code
written for one does not compile against another. This page describes how they differ,
so you can tell which library a snippet belongs to and pick the one that fits
your project.

| | **Mote** (this repository) | **mark3labs/mcp-go** | **Official Go SDK** |
|---|---|---|---|
| Module | `go.klarlabs.de/mote` | `github.com/mark3labs/mcp-go` | `github.com/modelcontextprotocol/go-sdk` |
| Packages | `mote`, plus `client`, `middleware`, `transport`, `testutil`, … | `mcp`, `server`, `client` | `mcp`, `jsonrpc`, `auth`, … |
| Maintainer | Klarlabs | mark3labs and community | Model Context Protocol project |
| Relationship | independent implementation; depends on neither of the others | independent | reference SDK for the spec |

Mote was previously published as "Klarlabs mcp-go" under
`go.klarlabs.de/mcp`. That path still works: v1.31.0 of it is a deprecated
forwarding module (see [ADR 0001](./adr/0001-module-path-mote.md)).

The details of the other two libraries below come from their own READMEs
(mark3labs/mcp-go v1.7, go-sdk v1.9). Check their documentation for current
APIs.

---

## Registering a tool

**Mote** uses a builder. The handler is a plain Go function, the input
schema is generated from the input struct, and the return value is
serialized for you:

```go
type HelloInput struct {
    Name string `json:"name" jsonschema:"required,description=Who to greet"`
}

srv := mote.NewServer(mote.ServerInfo{Name: "example", Version: "0.1.0"})

srv.Tool("hello").
    Description("Say hello").
    Handler(func(ctx context.Context, in HelloInput) (string, error) {
        return "Hello " + in.Name, nil
    })
```

**mark3labs/mcp-go** declares the tool and its parameters with option
functions (`mcp.NewTool("hello", mcp.WithString("name", mcp.Required()))`),
registers it with `s.AddTool(tool, handler)`, and passes the handler an
`mcp.CallToolRequest` (`request.RequireString("name")`). The handler returns
an `*mcp.CallToolResult`.

**The official Go SDK** registers a typed handler with the generic
`mcp.AddTool(server, &mcp.Tool{Name: "hello"}, handler)`. The handler has the
signature `func(ctx, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error)`,
and the input and output schemas are inferred from `In` and `Out`.

## Validation

Mote validates arguments against the generated schema before the handler
runs (`required`, `minimum`/`maximum`, `enum`, and the field types) and
answers invalid input with a JSON-RPC invalid-params error. Opt out per tool
with `SkipValidation()`.

## Middleware

Mote wraps every request, not just tool calls, in a middleware chain with the
signature `func(next HandlerFunc) HandlerFunc`:

```go
srv.Use(
    mote.Recover(),
    mote.RequestID(),
    mote.Timeout(30*time.Second),
)
```

The `middleware` package also ships logging, rate limiting, size limits,
OpenTelemetry, audit and tracing middleware.
mark3labs/mcp-go offers tool-handler middleware
(`server.WithToolHandlerMiddleware`).

## Transports

One Mote server can be served over any of these transports:

```go
mote.ServeStdio(ctx, srv)                                   // stdio
mote.ServeHTTP(ctx, srv, ":8080")                           // Streamable HTTP, stateless 2026-07-28
mote.ServeHTTP(ctx, srv, ":8080", mote.WithStreamableStateful()) // session-based 2025-03-26
mote.ServeWebSocket(ctx, srv, ":8081")                      // WebSocket
mote.ServeGRPC(ctx, srv, ":9090")                           // gRPC
```

## Spec revisions

Mote negotiates the protocol revision per request, from 2024-11-05 through
2026-07-28, including the stateless 2026-07-28 surface (`server/discover`,
`subscriptions/listen`, input-required retries). All of it ships on the v1
module path. See [revisions-roadmap.md](./revisions-roadmap.md) for the
status of each revision.

## Choosing

- **The official Go SDK** is the reference implementation, maintained
  alongside the specification.
- **mark3labs/mcp-go** is widely used and has a large community and many
  examples.
- **Mote** suits you if you want to register tools as plain typed Go functions,
  apply one middleware chain to every request, and serve the same server over
  stdio, HTTP, WebSocket or gRPC.

Moving code over? See the [migration guide](./MIGRATION.md).
