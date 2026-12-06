package mote_test

import (
	"context"
	"fmt"

	"go.klarlabs.de/mote"
)

// ExampleNewServer demonstrates creating an MCP server with tools, resources, and prompts.
func Example() {
	// Create server with capabilities and instructions
	srv := mote.NewServer(mote.ServerInfo{
		Name:    "example-server",
		Version: "1.0.0",
		Capabilities: mote.Capabilities{
			Tools:     true,
			Resources: true,
			Prompts:   true,
		},
	}, mote.WithInstructions("Use search to find documents."))

	// Register a typed tool
	type SearchInput struct {
		Query string `json:"query" jsonschema:"required"`
		Limit int    `json:"limit" jsonschema:"maximum=100"`
	}

	srv.Tool("search").
		Description("Search for documents").
		Handler(func(ctx context.Context, input SearchInput) ([]string, error) {
			return []string{"result1", "result2"}, nil
		})

	// Register a resource with URI template
	srv.Resource("users://{id}").
		Name("User").
		MimeType("application/json").
		Handler(func(ctx context.Context, uri string, params map[string]string) (*mote.ResourceContent, error) {
			id := params["id"] // extracted from template
			return &mote.ResourceContent{
				URI:      uri,
				MimeType: "application/json",
				Text:     fmt.Sprintf(`{"id": "%s"}`, id),
			}, nil
		})

	// Register a prompt
	srv.Prompt("greet").
		Description("Generate a greeting").
		Argument("name", "Name to greet", true).
		Handler(func(ctx context.Context, args map[string]string) (*mote.PromptResult, error) {
			return &mote.PromptResult{
				Messages: []mote.PromptMessage{
					{
						Role:    "user",
						Content: mote.TextContent{Type: "text", Text: "Hello, " + args["name"]},
					},
				},
			}, nil
		})

	fmt.Println("Server created with tools, resources, and prompts")
	// Output: Server created with tools, resources, and prompts
}

// ExampleProgressFromContext demonstrates progress reporting in tool handlers.
func ExampleProgressFromContext() {
	srv := mote.NewServer(mote.ServerInfo{Name: "server", Version: "1.0.0"})

	type ProcessInput struct {
		Items int `json:"items"`
	}

	srv.Tool("process").Handler(func(ctx context.Context, input ProcessInput) (string, error) {
		progress := mote.ProgressFromContext(ctx)
		total := float64(input.Items)

		for i := 0; i < input.Items; i++ {
			progress.Report(float64(i), &total) // error typically ignored
			// do work...
		}

		return "done", nil
	})

	fmt.Println("Tool with progress reporting registered")
	// Output: Tool with progress reporting registered
}

// ExampleDefaultMiddlewareWithTimeout shows using the production middleware stack.
func ExampleDefaultMiddlewareWithTimeout() {
	srv := mote.NewServer(mote.ServerInfo{Name: "server", Version: "1.0.0"})

	// Create a logger (implement mote.Logger interface)
	var logger mote.Logger // = yourLogger

	// Use default production middleware: recover, request ID, timeout, logging
	_ = logger
	_ = srv
	// mote.ServeStdio(ctx, srv, mote.WithMiddleware(
	//     mote.DefaultMiddlewareWithTimeout(logger, 30*time.Second)...,
	// ))

	fmt.Println("Server configured with default middleware")
	// Output: Server configured with default middleware
}
