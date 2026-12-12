package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"go.klarlabs.de/mote/schema"
)

// ToolInputError is returned by Tool.Execute when the call's input fails to
// parse or does not satisfy the tool's input schema. Per MCP 2025-11-25
// (SEP-1303) the dispatcher reports it as a tool execution error (an isError
// CallToolResult) rather than a protocol error, so the model sees the problem
// and can retry with corrected input.
type ToolInputError struct {
	Message string
}

func (e *ToolInputError) Error() string { return e.Message }

// StructuredResult allows tool handlers to return structured content
// alongside text content blocks. When a handler returns this type,
// the response includes both content and structuredContent fields.
type StructuredResult struct {
	// Content contains text/image content blocks for display.
	Content []Content `json:"content,omitempty"`
	// StructuredContent contains typed data matching the tool's outputSchema.
	//
	// A nil map is omitted from the JSON entirely; an empty non-nil map is
	// encoded as {}. See MarshalJSON — the distinction is load-bearing and
	// `omitempty` cannot express it, because it drops both.
	StructuredContent map[string]any `json:"structuredContent,omitempty"`
	// IsError indicates whether the result represents an error.
	IsError bool `json:"isError,omitempty"`
}

// MarshalJSON omits structuredContent when there is no structured payload,
// and preserves an explicitly empty one.
//
// The spec makes structuredContent optional and requires it to match the
// tool's outputSchema when present. `null` matches no object schema, so a
// strict client rejects the whole result during validation — including the
// text content that would have explained what happened. The damage is worst
// on error results, which is precisely when that text matters: the caller
// cannot distinguish "the operation failed" from "the response could not be
// encoded", and for a mutating tool that is the difference between knowing
// the write applied and guessing.
//
// A struct tag alone cannot do this. Without `omitempty` a nil map encodes as
// null; with it, an empty-but-present map is dropped too, and a tool whose
// schema permits {} loses the ability to say so.
func (r StructuredResult) MarshalJSON() ([]byte, error) {
	type alias StructuredResult // avoid recursing into this method

	if r.StructuredContent == nil {
		return json.Marshal(struct {
			Content []Content `json:"content,omitempty"`
			IsError bool      `json:"isError,omitempty"`
		}{Content: r.Content, IsError: r.IsError})
	}

	// Non-nil, including empty: encode it, so {} survives.
	return json.Marshal(struct {
		alias
		StructuredContent map[string]any `json:"structuredContent"`
	}{alias: alias(r), StructuredContent: r.StructuredContent})
}

// Tool represents a callable function exposed via MCP.
type Tool struct {
	name           string
	description    string
	inputType      reflect.Type
	inputSchema    any
	outputSchema   any
	validatable    *schema.Schema
	skipValidation bool
	handler        any
	hasContext     bool
	annotations    *ToolAnnotations
	meta           map[string]any
	icons          []Icon
	taskSupport    TaskSupport
	group          string
	tags           []string
	deferSchema    bool
}

// TaskSupport reports whether this tool may be invoked as a task-augmented
// request (MCP 2025-11-25). Empty is treated as "forbidden".
func (t *Tool) TaskSupport() TaskSupport { return t.taskSupport }

// InputSchema returns the JSON Schema advertised for this tool's arguments.
func (t *Tool) InputSchema() any {
	if t == nil {
		return nil
	}
	return t.inputSchema
}

// ToolBuilder provides a fluent API for building tools.
type ToolBuilder struct {
	tool   *Tool
	server *Server
	err    error
}

// Description sets the tool description.
func (b *ToolBuilder) Description(desc string) *ToolBuilder {
	if b.err != nil {
		return b
	}
	b.tool.description = desc
	return b
}

// OutputSchema sets the output schema for structured content responses.
// Pass a zero-value instance of the output type (e.g., OutputSchema(MyOutput{})).
// When set, the tool advertises an outputSchema in its listing and handlers
// can return StructuredResult with typed structured content.
func (b *ToolBuilder) OutputSchema(example any) *ToolBuilder {
	if b.err != nil {
		return b
	}
	s, err := schema.Generate(example)
	if err != nil {
		b.err = fmt.Errorf("failed to generate output schema: %w", err)
		return b
	}
	b.tool.outputSchema = s
	return b
}

// ValidateInput is a no-op retained for backward compatibility. Input
// validation against the generated JSON Schema now runs by default before
// every handler invocation, so this method has no effect beyond documenting
// intent. To opt out of validation, use SkipValidation.
//
// Deprecated: validation is on by default; calling ValidateInput is
// unnecessary. Use SkipValidation to disable validation.
func (b *ToolBuilder) ValidateInput() *ToolBuilder {
	return b
}

// SkipValidation disables runtime JSON Schema validation of tool inputs for
// this tool. By default, inputs are validated against the generated schema
// (required/min/max/enum) before the handler is called, and invalid inputs
// are rejected with an InvalidParams error so they never reach business
// logic. SkipValidation is an escape hatch for tools that need to accept
// inputs the generated schema would reject; it is not recommended.
func (b *ToolBuilder) SkipValidation() *ToolBuilder {
	if b.err != nil {
		return b
	}
	b.tool.skipValidation = true
	return b
}

// Meta sets arbitrary metadata on the tool, serialized as _meta in the tool listing.
func (b *ToolBuilder) Meta(meta map[string]any) *ToolBuilder {
	if b.err != nil {
		return b
	}
	b.tool.meta = meta
	return b
}

// TaskSupport declares whether this tool may be invoked as a task-augmented
// request (MCP 2025-11-25): "optional" lets clients run it as a task or
// normally, "required" forces task invocation, "forbidden" (the default)
// disallows it. Setting optional/required auto-advertises the server's tasks
// capability. The tool value is echoed as `execution.taskSupport` in tools/list.
func (b *ToolBuilder) TaskSupport(mode TaskSupport) *ToolBuilder {
	if b.err != nil {
		return b
	}
	b.tool.taskSupport = mode
	return b
}

// Icons sets optional icons advertised for this tool in tools/list, per the
// MCP 2025-11-25 spec (SEP-973). Icons are for UI display and are purely
// informational metadata.
func (b *ToolBuilder) Icons(icons ...Icon) *ToolBuilder {
	if b.err != nil {
		return b
	}
	b.tool.icons = icons
	return b
}

// UIResource marks this tool as having an associated MCP App UI resource,
// per the MCP Apps extension (io.modelcontextprotocol/ui, advertised in
// capabilities.extensions). The given ui:// URI is included in both the nested
// _meta.ui.resourceUri field (canonical) and the flat _meta["ui/resourceUri"]
// key for host compatibility.
//
// Note: the flat _meta["ui/resourceUri"] form is deprecated by the MCP Apps
// spec and is slated for removal before GA; it is still emitted here so hosts
// that only read the flat key keep working. Prefer _meta.ui.resourceUri.
func (b *ToolBuilder) UIResource(uri string) *ToolBuilder {
	if b.err != nil {
		return b
	}
	b.tool.meta = map[string]any{
		"ui": map[string]any{
			"resourceUri": uri,
		},
		"ui/resourceUri": uri,
	}
	return b
}

// Group assigns this tool to a progressive-discovery group. Clients can pass
// {"group":"..."} on tools/list to narrow the catalog. Best-effort ahead of a
// dedicated progressive-discovery SEP — the wire field is "group".
func (b *ToolBuilder) Group(group string) *ToolBuilder {
	if b.err != nil {
		return b
	}
	b.tool.group = group
	return b
}

// Tags attaches free-form discovery tags. Clients can pass {"tags":[...]} on
// tools/list; a tool matches when it carries every requested tag.
func (b *ToolBuilder) Tags(tags ...string) *ToolBuilder {
	if b.err != nil {
		return b
	}
	b.tool.tags = append([]string(nil), tags...)
	return b
}

// DeferSchema omits inputSchema (and outputSchema) from tools/list unless the
// client passes {"detail":"full"}. Full schemas remain enforced on tools/call.
// Pair with Group/Tags so clients discover a narrow surface first.
//
// Best-effort progressive-discovery helper until the Core Primitives WG lands
// a wire contract (e.g. tools/get).
func (b *ToolBuilder) DeferSchema() *ToolBuilder {
	if b.err != nil {
		return b
	}
	b.tool.deferSchema = true
	return b
}

// Handler sets the tool handler function.
// Handler signature must be one of:
//   - func(input T) (R, error)
//   - func(ctx context.Context, input T) (R, error)
func (b *ToolBuilder) Handler(fn any) *ToolBuilder {
	if b.err != nil {
		return b
	}

	if err := b.validateHandler(fn); err != nil {
		b.err = err
		return b
	}

	b.tool.handler = fn
	b.server.registerTool(b.tool)
	return b
}

// validateHandler validates the handler function signature.
func (b *ToolBuilder) validateHandler(fn any) error {
	fnType := reflect.TypeOf(fn)

	if fnType.Kind() != reflect.Func {
		return fmt.Errorf("handler must be a function, got %s", fnType.Kind())
	}

	// Check number of inputs
	numIn := fnType.NumIn()
	if numIn < 1 || numIn > 2 {
		return fmt.Errorf("handler must have 1 or 2 parameters, got %d", numIn)
	}

	// Check for context as first param
	var inputParamIdx int
	if numIn == 2 {
		if !fnType.In(0).Implements(reflect.TypeOf((*context.Context)(nil)).Elem()) {
			return fmt.Errorf("first parameter must be context.Context when using 2 parameters")
		}
		b.tool.hasContext = true
		inputParamIdx = 1
	} else {
		inputParamIdx = 0
	}

	// Store input type
	inputType := fnType.In(inputParamIdx)
	if inputType.Kind() == reflect.Pointer {
		inputType = inputType.Elem()
	}
	b.tool.inputType = inputType

	// Generate input schema
	inputSchema, err := schema.GenerateFromType(inputType)
	if err != nil {
		return fmt.Errorf("failed to generate input schema: %w", err)
	}
	b.tool.inputSchema = inputSchema
	b.tool.validatable = inputSchema // Store for validation

	// Check outputs
	if fnType.NumOut() != 2 {
		return fmt.Errorf("handler must return (result, error), got %d return values", fnType.NumOut())
	}

	// Second return must be error
	errType := reflect.TypeOf((*error)(nil)).Elem()
	if !fnType.Out(1).Implements(errType) {
		return fmt.Errorf("second return value must be error")
	}

	return nil
}

// Meta returns the tool's metadata map, used for _meta in MCP responses.
func (t *Tool) Meta() map[string]any {
	return t.meta
}

// OutputSchema returns the tool's output schema, or nil if not set.
func (t *Tool) OutputSchema() any {
	return t.outputSchema
}

// Icons returns the tool's icons, used for the icons field in tools/list.
// Returns nil when no icons were set.
func (t *Tool) Icons() []Icon {
	return t.icons
}

// Execute runs the tool handler with the given JSON input.
func (t *Tool) Execute(ctx context.Context, input json.RawMessage) (any, error) {
	input = normalizeArguments(input)

	// Validate input against the generated schema before the handler runs,
	// so invalid-per-schema input never reaches business logic. Validation is
	// on by default; SkipValidation opts a tool out. A failure is a
	// ToolInputError, which the dispatcher surfaces as a tool execution error
	// (isError result) per MCP 2025-11-25 / SEP-1303 so the model can self-correct.
	if !t.skipValidation && t.validatable != nil {
		if err := t.validatable.Validate(input); err != nil {
			return nil, &ToolInputError{Message: fmt.Sprintf("input validation failed: %v", err)}
		}
	}

	// Create input value
	inputPtr := reflect.New(t.inputType)
	if err := json.Unmarshal(input, inputPtr.Interface()); err != nil {
		return nil, &ToolInputError{Message: fmt.Sprintf("failed to parse input: %v", err)}
	}

	// Build arguments
	fnVal := reflect.ValueOf(t.handler)
	var args []reflect.Value

	if t.hasContext {
		args = append(args, reflect.ValueOf(ctx))
	}

	// Use the value, not pointer, for the input
	args = append(args, inputPtr.Elem())

	// Call handler
	results := fnVal.Call(args)

	// Extract result and error
	resultVal := results[0].Interface()
	errVal := results[1].Interface()

	if errVal != nil {
		return nil, errVal.(error)
	}

	return resultVal, nil
}

// normalizeArguments maps an absent or JSON-null arguments value to an empty
// object. The MCP schema (2025-11-25 and 2026-07-28) makes
// CallToolRequestParams.arguments optional, so a call that omits it means "no
// arguments", not malformed input. Normalising before validation keeps the
// schema's required fields enforced (a null would otherwise validate as "any
// type" and decode to zero values) and lets an all-optional input decode to
// its zero value.
func normalizeArguments(input json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(input)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage("{}")
	}
	return input
}
