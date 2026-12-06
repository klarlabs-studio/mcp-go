# Migrating to Klarlabs mcp-go

This guide maps code written for **mark3labs/mcp-go** (`github.com/mark3labs/mcp-go`)
or the **official MCP Go SDK** (`github.com/modelcontextprotocol/go-sdk`) onto
**Klarlabs mcp-go** (`go.klarlabs.de/mcp`).

All three libraries expose a Go package named `mcp`, and their APIs are not
compatible. Migrating means changing the import path *and* rewriting
registration code; nothing is a drop-in replacement. The "Before" snippets
below reflect the other projects' published READMEs (mark3labs/mcp-go v1.7,
go-sdk v1.9) and are shown for orientation only. Check those projects' own
documentation for their current APIs.

- [From mark3labs/mcp-go](#from-mark3labsmcp-go)
- [From the official Go SDK](#from-the-official-go-sdk)
- [Things that work differently in Klarlabs mcp-go](#things-that-work-differently-in-klarlabs-mcp-go)

---

## From mark3labs/mcp-go

### Concept mapping

| mark3labs/mcp-go | Klarlabs mcp-go |
|---|---|
| `import "github.com/mark3labs/mcp-go/mcp"` and `.../server` | `import "go.klarlabs.de/mcp"` |
| `server.NewMCPServer("name", "1.0.0", opts...)` | `mcp.NewServer(mcp.ServerInfo{Name: "name", Version: "1.0.0"})` |
| `mcp.NewTool("name", mcp.WithDescription(...), mcp.WithString(...))` + `s.AddTool(tool, handler)` | `srv.Tool("name").Description(...).Handler(fn)`; the input schema comes from the handler's input struct |
| `func(ctx, mcp.CallToolRequest) (*mcp.CallToolResult, error)` | `func(ctx context.Context, in In) (Out, error)` or `func(in In) (Out, error)` |
| `request.RequireString("name")` | a field on the input struct, with `jsonschema:"required"` |
| `mcp.NewToolResultText(s)` | return `s` (any JSON-serializable value works) |
| `s.AddResource(mcp.NewResource(...), handler)` / `AddResourceTemplate` | `srv.Resource("scheme://{param}").Name(...).Handler(fn)`; templates and concrete URIs use the same call |
| `s.AddPrompt(mcp.NewPrompt(...), handler)` | `srv.Prompt("name").Argument("arg", "description", required).Handler(fn)` |
| `server.WithToolHandlerMiddleware(mw)` | `mcp.ServeStdio(ctx, srv, mcp.WithMiddleware(mw...))`, or `srv.Use(mw...)` |
| `server.ServeStdio(s)` | `mcp.ServeStdio(ctx, srv)` |
| `server.NewStreamableHTTPServer(s).Start(":8080")` | `mcp.ServeHTTP(ctx, srv, ":8080")` |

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

**After (Klarlabs mcp-go):**
```go
package main

import (
    "context"
    "fmt"
    "log"

    "go.klarlabs.de/mcp"
)

type HelloInput struct {
    Name string `json:"name" jsonschema:"required,description=Name of the person to greet"`
}

func main() {
    srv := mcp.NewServer(mcp.ServerInfo{Name: "Demo", Version: "1.0.0"})

    srv.Tool("hello_world").
        Description("Say hello to someone").
        Handler(func(in HelloInput) (string, error) {
            return fmt.Sprintf("Hello, %s!", in.Name), nil
        })

    if err := mcp.ServeStdio(context.Background(), srv); err != nil {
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
    Handler(func(ctx context.Context, uri string, params map[string]string) (*mcp.ResourceContent, error) {
        return &mcp.ResourceContent{URI: uri, MimeType: "text/markdown", Text: loadDoc(params["path"])}, nil
    })

srv.Prompt("summarize").
    Description("Summarize a document").
    Argument("topic", "What to summarize", true).
    Handler(func(ctx context.Context, args map[string]string) (*mcp.PromptResult, error) {
        return &mcp.PromptResult{
            Messages: []mcp.PromptMessage{{
                Role:    "user",
                Content: mcp.TextContent{Type: "text", Text: "Summarize " + args["topic"]},
            }},
        }, nil
    })
```

---

## From the official Go SDK

### Concept mapping

| Official Go SDK | Klarlabs mcp-go |
|---|---|
| `import "github.com/modelcontextprotocol/go-sdk/mcp"` | `import "go.klarlabs.de/mcp"` |
| `mcp.NewServer(&mcp.Implementation{Name: ..., Version: ...}, nil)` | `mcp.NewServer(mcp.ServerInfo{Name: ..., Version: ...})` |
| `mcp.AddTool(server, &mcp.Tool{Name: ..., Description: ...}, handler)` | `srv.Tool(name).Description(...).Handler(fn)` |
| `func(ctx, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error)` | `func(ctx context.Context, in In) (Out, error)` |
| `jsonschema:"<description>"` tag on input fields | `jsonschema:"required,description=..."` (comma-separated keys; see below) |
| `server.Run(ctx, &mcp.StdioTransport{})` | `mcp.ServeStdio(ctx, srv)` |
| `mcp.NewClient(...)` + `client.Connect(ctx, transport, nil)` | `client.New(transport)` from `go.klarlabs.de/mcp/client` |

Both libraries infer the input schema from a Go struct. The struct tags are
different, though: the official SDK reads the whole `jsonschema` tag as the
description, while Klarlabs mcp-go parses comma-separated keys (`required`,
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

**After (Klarlabs mcp-go):**
```go
package main

import (
    "context"
    "log"

    "go.klarlabs.de/mcp"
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
    srv := mcp.NewServer(mcp.ServerInfo{Name: "greeter", Version: "v1.0.0"})

    srv.Tool("greet").
        Description("say hi").
        OutputSchema(Output{}). // optional: advertise outputSchema and return structuredContent
        Handler(SayHi)

    if err := mcp.ServeStdio(context.Background(), srv); err != nil {
        log.Fatal(err)
    }
}
```

---

## Things that work differently in Klarlabs mcp-go

**Handler shape.** `Handler` takes `any` and checks the function shape when
it is registered: `func(In) (Out, error)` or
`func(context.Context, In) (Out, error)`. `In` must be a struct (or
`map[string]any`). Any other shape panics at registration, not at call time.

**Results.** Return plain values. A `string` becomes a text content block;
other values are JSON-encoded into a text block. To control the content
blocks yourself, return `mcp.StructuredResult` (or a `*mcp.StructuredResult`):

```go
srv.Tool("table").
    OutputSchema(TableOutput{}).
    Handler(func(ctx context.Context, in TableInput) (mcp.StructuredResult, error) {
        return mcp.StructuredResult{
            Content:           []mcp.Content{mcp.NewTextContent("1 row")},
            StructuredContent: map[string]any{"rows": [][]string{{"a", "b"}}},
        }, nil
    })
```

**Errors.** Return a Go error. Klarlabs mcp-go reports it to the client as a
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

**Shutdown.** `mcp.ServeStdio` returns `nil` when stdin reaches EOF and returns
the context's error when the context is cancelled:

```go
ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
defer stop()

if err := mcp.ServeStdio(ctx, srv); err != nil && !errors.Is(err, context.Canceled) {
    log.Fatal(err)
}
```

**Capabilities** are derived from what you register, so a server with tools
advertises `tools`. Set `mcp.ServerInfo.Capabilities` only to force a
capability on, for example `Logging` or `ResourceSubscribe`.

**Middleware** wraps every request, not only tool calls:

```go
srv.Use(
    mcp.Recover(),
    mcp.RequestID(),
    mcp.Timeout(30*time.Second),
    mcp.Logging(logger), // logger implements mcp.Logger
)
```

**Authentication** is out of scope. Klarlabs mcp-go never handles tokens or
OAuth flows; terminate auth in a proxy, in HTTP middleware in front of
`ServeHTTP`, or in your own `mcp.Middleware`.

---

## Getting help

- [API reference](https://pkg.go.dev/go.klarlabs.de/mcp)
- [Getting started](./GETTING_STARTED.md)
- [Examples](../examples/)
- [Issues](https://github.com/klarlabs-studio/mcp-go/issues)
