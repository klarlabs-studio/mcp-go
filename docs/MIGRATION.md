# Migrating to Mote

This guide covers moving to **Mote** (`go.klarlabs.de/mote`, package `mote`) from:

- [**go.klarlabs.de/mcp**](#from-goklarlabsdemcp-to-goklarlabsdemote): Mote's
  previous module path. Only the import path changes.
- [**mark3labs/mcp-go**](#from-mark3labsmcp-go) (`github.com/mark3labs/mcp-go`)
- [**The official MCP Go SDK**](#from-the-official-go-sdk) (`github.com/modelcontextprotocol/go-sdk`)

Then see [Things that work differently in Mote](#things-that-work-differently-in-mote).

---

## From go.klarlabs.de/mcp to go.klarlabs.de/mote

Up to v1.30.1, Mote was published as "Mote" under the module path
`go.klarlabs.de/mcp`, with package name `mcp`. From v1.31.0 it lives at
`go.klarlabs.de/mote`, with package name `mote`. The API is identical; see
[ADR 0001](./adr/0001-module-path-mote.md) for the reasoning.

### You do not have to migrate right away

`go.klarlabs.de/mcp` v1.31.0 is a **deprecated forwarding module**. Every
package (`mcp`, `mcp/server`, `mcp/client`, `mcp/middleware`, …) re-exports
Mote through type aliases and thin wrappers, so existing code compiles
unchanged:

```bash
go get go.klarlabs.de/mcp@v1.31.0   # same API, now backed by go.klarlabs.de/mote
```

`go.klarlabs.de/mcp`'s types are aliases of Mote's, so `mcp.Server` and
`mote.Server` are the same type. You can migrate one package at a time and pass
values between migrated and unmigrated code. The forwarding module gets no
new features. New API appears in `go.klarlabs.de/mote` only.

### Lifecycle of go.klarlabs.de/mcp

- **Frozen at v1.31.0.** `compat/mcp/v1.31.0` is the last release of
  `go.klarlabs.de/mcp`. There will be no further `compat/mcp/...` tags.
- **Never removed.** The module, its tags and the vanity mapping stay in
  place, and no version is retracted, so builds that still import
  `go.klarlabs.de/mcp` keep resolving.
- **Fixes still reach you through Mote.** The forwarders call into
  `go.klarlabs.de/mote`, so a build that selects a newer Mote gets its fixes:
  `go get go.klarlabs.de/mote@latest` (or `go get -u ./...`) in a module that
  still imports `go.klarlabs.de/mcp`.
- **Klarlabs repositories migrate now.** First-party code moves to
  `go.klarlabs.de/mote` directly; the forwarding module is kept for outside
  users.

The Rust crates follow the same lifecycle: `klarlabs-mcp` and
`klarlabs-mcp-protocol` 0.3.0 forward to `mote-rs` and `mote-rs-protocol`. See
[Mote for Rust's migration guide](https://github.com/klarlabs-studio/mote-rs/blob/main/docs/MIGRATION.md).

### Switching

1. Rewrite the import paths:

   ```bash
   # every .go file in your module; subpackages included
   grep -rl 'go.klarlabs.de/mcp' --include='*.go' . | xargs sed -i.bak \
     -e 's#"go.klarlabs.de/mcp"#"go.klarlabs.de/mote"#' \
     -e 's#"go.klarlabs.de/mcp/#"go.klarlabs.de/mote/#'
   find . -name '*.go.bak' -delete
   ```

2. Rename the package qualifier `mcp.` to `mote.` for the root package. `gofmt`
   can do this safely, because it rewrites only selector expressions:

   ```bash
   gofmt -w -r 'mcp.x -> mote.x' .
   ```

   If you imported the root package under an alias (`mcp "go.klarlabs.de/mcp"`),
   you can keep the alias and skip this step. Subpackages (`server`,
   `client`, `middleware`, `transport`, `protocol`, `schema`, `testutil`) keep
   their names.

3. Update the module requirements:

   ```bash
   go get go.klarlabs.de/mote@latest
   go mod tidy   # drops go.klarlabs.de/mcp once nothing imports it
   ```

| Before | After |
|---|---|
| `import "go.klarlabs.de/mcp"` | `import "go.klarlabs.de/mote"` |
| `import "go.klarlabs.de/mcp/middleware"` (and other subpackages) | `import "go.klarlabs.de/mote/middleware"` |
| `mcp.NewServer(mcp.ServerInfo{...})` | `mote.NewServer(mote.ServerInfo{...})` |
| `mcp.ServeStdio(ctx, srv)` | `mote.ServeStdio(ctx, srv)` |

The protocol on the wire, the OpenTelemetry instrumentation scope
(`go.klarlabs.de/mcp`) and the gRPC service (`mcp.v1`) are unchanged, so
clients, dashboards and alerts keep working.

---

## From other libraries

mark3labs/mcp-go and the official SDK both expose a Go package named `mcp`,
and their APIs are not compatible with Mote's. Migrating from either means
changing the import path *and* rewriting registration code; there is no
drop-in replacement. The "Before" snippets below reflect the other projects'
published READMEs (mark3labs/mcp-go v1.7, go-sdk v1.9) and are shown for
orientation only. Check those projects' own documentation for their current
APIs.

---

## From mark3labs/mcp-go

### Concept mapping

| mark3labs/mcp-go | Mote |
|---|---|
| `import "github.com/mark3labs/mcp-go/mcp"` and `.../server` | `import "go.klarlabs.de/mote"` |
| `server.NewMCPServer("name", "1.0.0", opts...)` | `mote.NewServer(mote.ServerInfo{Name: "name", Version: "1.0.0"})` |
| `mcp.NewTool("name", mcp.WithDescription(...), mcp.WithString(...))` + `s.AddTool(tool, handler)` | `srv.Tool("name").Description(...).Handler(fn)`; the input schema comes from the handler's input struct |
| `func(ctx, mcp.CallToolRequest) (*mcp.CallToolResult, error)` | `func(ctx context.Context, in In) (Out, error)` or `func(in In) (Out, error)` |
| `request.RequireString("name")` | a field on the input struct, with `jsonschema:"required"` |
| `mcp.NewToolResultText(s)` | return `s` (any JSON-serializable value works) |
| `s.AddResource(mcp.NewResource(...), handler)` / `AddResourceTemplate` | `srv.Resource("scheme://{param}").Name(...).Handler(fn)`; templates and concrete URIs use the same call |
| `s.AddPrompt(mcp.NewPrompt(...), handler)` | `srv.Prompt("name").Argument("arg", "description", required).Handler(fn)` |
| `server.WithToolHandlerMiddleware(mw)` | `mote.ServeStdio(ctx, srv, mote.WithMiddleware(mw...))`, or `srv.Use(mw...)` |
| `server.ServeStdio(s)` | `mote.ServeStdio(ctx, srv)` |
| `server.NewStreamableHTTPServer(s).Start(":8080")` | `mote.ServeHTTP(ctx, srv, ":8080")` |

### Before and after

**Before (mark3labs/mcp-go):**
<!-- doccheck:skip -->
```go
package main

import (
    "context"
    "fmt"

    "github.com/mark3labs/mcp-go/mcp"
    "github.com/mark3labs/mcp-go/server"
)

func main() {
    s := server.NewMCPServer("Demo", "1.0.0", server.WithToolCapabilities(false))

    tool := mcp.NewTool("hello_world",
        mcp.WithDescription("Say hello to someone"),
        mcp.WithString("name", mcp.Required(), mcp.Description("Name of the person to greet")),
    )
    s.AddTool(tool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
        name, err := request.RequireString("name")
        if err != nil {
            return mcp.NewToolResultError(err.Error()), nil
        }
        return mcp.NewToolResultText(fmt.Sprintf("Hello, %s!", name)), nil
    })

    if err := server.ServeStdio(s); err != nil {
        fmt.Printf("Server error: %v\n", err)
    }
}
```

**After (Mote):**
```go
package main

import (
    "context"
    "fmt"
    "log"

    "go.klarlabs.de/mote"
)

type HelloInput struct {
    Name string `json:"name" jsonschema:"required,description=Name of the person to greet"`
}

func main() {
    srv := mote.NewServer(mote.ServerInfo{Name: "Demo", Version: "1.0.0"})

    srv.Tool("hello_world").
        Description("Say hello to someone").
        Handler(func(in HelloInput) (string, error) {
            return fmt.Sprintf("Hello, %s!", in.Name), nil
        })

    if err := mote.ServeStdio(context.Background(), srv); err != nil {
        log.Fatal(err)
    }
}
```

A missing or mistyped `name` is rejected with an invalid-params error before
the handler runs, so the handler needs no argument checks.

### Resources and prompts

```go
// A URI template: {path} is extracted into params.
srv.Resource("docs://{path}").
    Name("Docs").
    MimeType("text/markdown").
    Handler(func(ctx context.Context, uri string, params map[string]string) (*mote.ResourceContent, error) {
        return &mote.ResourceContent{URI: uri, MimeType: "text/markdown", Text: loadDoc(params["path"])}, nil
    })

srv.Prompt("summarize").
    Description("Summarize a document").
    Argument("topic", "What to summarize", true).
    Handler(func(ctx context.Context, args map[string]string) (*mote.PromptResult, error) {
        return &mote.PromptResult{
            Messages: []mote.PromptMessage{{
                Role:    "user",
                Content: mote.TextContent{Type: "text", Text: "Summarize " + args["topic"]},
            }},
        }, nil
    })
```

---

## From the official Go SDK

### Concept mapping

| Official Go SDK | Mote |
|---|---|
| `import "github.com/modelcontextprotocol/go-sdk/mcp"` | `import "go.klarlabs.de/mote"` |
| `mcp.NewServer(&mcp.Implementation{Name: ..., Version: ...}, nil)` | `mote.NewServer(mote.ServerInfo{Name: ..., Version: ...})` |
| `mcp.AddTool(server, &mcp.Tool{Name: ..., Description: ...}, handler)` | `srv.Tool(name).Description(...).Handler(fn)` |
| `func(ctx, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error)` | `func(ctx context.Context, in In) (Out, error)` |
| `jsonschema:"<description>"` tag on input fields | `jsonschema:"required,description=..."` (comma-separated keys; see below) |
| `server.Run(ctx, &mcp.StdioTransport{})` | `mote.ServeStdio(ctx, srv)` |
| `mcp.NewClient(...)` + `client.Connect(ctx, transport, nil)` | `client.New(transport)` from `go.klarlabs.de/mote/client` |

Both libraries infer the input schema from a Go struct. The struct tags are
different, though: the official SDK reads the whole `jsonschema` tag as the
description, while Mote parses comma-separated keys (`required`,
`description=...`, `minimum=...`, `enum=a|b`). Rewrite these tags when you
move a struct over.

### Before and after

**Before (official Go SDK):**
<!-- doccheck:skip -->
```go
package main

import (
    "context"
    "log"

    "github.com/modelcontextprotocol/go-sdk/mcp"
)

type Input struct {
    Name string `json:"name" jsonschema:"the name of the person to greet"`
}

type Output struct {
    Greeting string `json:"greeting" jsonschema:"the greeting to tell to the user"`
}

func SayHi(ctx context.Context, req *mcp.CallToolRequest, input Input) (*mcp.CallToolResult, Output, error) {
    return nil, Output{Greeting: "Hi " + input.Name}, nil
}

func main() {
    server := mcp.NewServer(&mcp.Implementation{Name: "greeter", Version: "v1.0.0"}, nil)
    mcp.AddTool(server, &mcp.Tool{Name: "greet", Description: "say hi"}, SayHi)
    if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
        log.Fatal(err)
    }
}
```

**After (Mote):**
```go
package main

import (
    "context"
    "log"

    "go.klarlabs.de/mote"
)

type Input struct {
    Name string `json:"name" jsonschema:"required,description=the name of the person to greet"`
}

type Output struct {
    Greeting string `json:"greeting"`
}

func SayHi(ctx context.Context, input Input) (Output, error) {
    return Output{Greeting: "Hi " + input.Name}, nil
}

func main() {
    srv := mote.NewServer(mote.ServerInfo{Name: "greeter", Version: "v1.0.0"})

    srv.Tool("greet").
        Description("say hi").
        OutputSchema(Output{}). // optional: advertise outputSchema and return structuredContent
        Handler(SayHi)

    if err := mote.ServeStdio(context.Background(), srv); err != nil {
        log.Fatal(err)
    }
}
```

---

## Things that work differently in Mote

**Handler shape.** `Handler` takes `any` and checks the function shape when
it is registered: `func(In) (Out, error)` or
`func(context.Context, In) (Out, error)`. `In` must be a struct (or
`map[string]any`). Any other shape panics at registration, not at call time.

**Results.** Return plain values. A `string` becomes a text content block;
other values are JSON-encoded into a text block. To control the content
blocks yourself, return `mote.StructuredResult` (or a `*mote.StructuredResult`):

```go
srv.Tool("table").
    OutputSchema(TableOutput{}).
    Handler(func(ctx context.Context, in TableInput) (mote.StructuredResult, error) {
        return mote.StructuredResult{
            Content:           []mote.Content{mote.NewTextContent("1 row")},
            StructuredContent: map[string]any{"rows": [][]string{{"a", "b"}}},
        }, nil
    })
```

**Errors.** Return a Go error. Mote reports it to the client as a
tool execution error (`isError: true`). You do not build error results by
hand:

```go
srv.Tool("fetch").Handler(func(ctx context.Context, in FetchInput) (string, error) {
    if in.URL == "" {
        return "", fmt.Errorf("url must not be empty")
    }
    return fetch(ctx, in.URL)
})
```

**Shutdown.** `mote.ServeStdio` returns `nil` when stdin reaches EOF and returns
the context's error when the context is cancelled:

```go
ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
defer stop()

if err := mote.ServeStdio(ctx, srv); err != nil && !errors.Is(err, context.Canceled) {
    log.Fatal(err)
}
```

**Capabilities** are derived from what you register, so a server with tools
advertises `tools`. Set `mote.ServerInfo.Capabilities` only to force a
capability on, for example `Logging` or `ResourceSubscribe`.

**Middleware** wraps every request, not only tool calls:

```go
srv.Use(
    mote.Recover(),
    mote.RequestID(),
    mote.Timeout(30*time.Second),
    mote.Logging(logger), // logger implements mote.Logger
)
```

**Authentication** is out of scope. Mote never handles tokens or
OAuth flows; terminate auth in a proxy, in HTTP middleware in front of
`ServeHTTP`, or in your own `mote.Middleware`.

---

## Getting help

- [API reference](https://pkg.go.dev/go.klarlabs.de/mote)
- [Getting started](./GETTING_STARTED.md)
- [Examples](../examples/)
- [Issues](https://github.com/klarlabs-studio/mcp-go/issues)
