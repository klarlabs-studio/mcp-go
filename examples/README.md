# Mote Examples

Runnable examples for **Mote** (Model Context Protocol for Go, import path
`go.klarlabs.de/mote`). Every example is part of the main module and is built
by CI (`go build ./...`), so it always matches the current API.

## Examples

### [minimal](./minimal/)
The simplest possible MCP server with a single tool. Start here to understand the basics.

```bash
go run ./examples/minimal
```

### [basic](./basic/)
A comprehensive example showing tools, resources, and prompts together.

```bash
go run ./examples/basic
```

### [http](./http/)
Streamable HTTP transport (`mote.ServeHTTP`, a single `/mcp` endpoint) with
`/.well-known/mcp` server discovery.

```bash
go run ./examples/http
# Server starts at http://localhost:8080
```

### [middleware](./middleware/)
Using built-in middleware for logging, recovery, and timeouts.

```bash
go run ./examples/middleware
```

### [resources](./resources/)
Resource handlers with URI templates and parameters.

```bash
go run ./examples/resources
```

### [prompts](./prompts/)
Prompt templates with arguments for generating structured prompts.

```bash
go run ./examples/prompts
```

### [session](./session/)
v1.1 features: sampling (LLM requests), roots (workspace awareness), and logging.

```bash
go run ./examples/session
```

### [grpc](./grpc/)
The same server served over gRPC with `mote.ServeGRPC`.

```bash
go run ./examples/grpc
```

### [skills](./skills/)
The experimental Skills extension: Agent Skills served as `skill://` resources
with an automatic `skill://index.json` catalog.

```bash
go run ./examples/skills
```

### [stores](./stores/)
A Redis-backed `transport.SessionStore` for session-based Streamable HTTP
behind a load balancer. It is a library package (no `main`); copy it into your
service and pass it with `transport.WithSessionStore`.

### [typed-client](./typed-client/)
The typed client API: `client.Call`, reusable `NewTypedTool` handles, and the
`DynamicTool` raw-JSON escape hatch, against an in-process server.

```bash
go run ./examples/typed-client
```

## Running Examples

All examples use the stdio transport except `http`, `grpc` and `typed-client`. To test with Claude Desktop or other MCP clients:

1. Build the example:
   ```bash
   go build -o my-server ./examples/basic
   ```

2. Add to your MCP client configuration:
   ```json
   {
     "mcpServers": {
       "my-server": {
         "command": "/path/to/my-server"
       }
     }
   }
   ```

## Testing Locally

Use the included test client to interact with examples:

```bash
# In one terminal
go run ./examples/basic

# In another terminal (if using test harness)
echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","clientInfo":{"name":"test","version":"1.0"}}}' | go run ./examples/basic
```
