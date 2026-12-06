package mcp_test

// This file is written exactly as a go.klarlabs.de/mcp v1.30.1 user would
// write it: only the old import paths, the package name mcp, and the v1.30.1
// API. It must keep compiling and behaving the same through the forwarding
// module. Do not modernise it to go.klarlabs.de/mote.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.klarlabs.de/mcp"
	"go.klarlabs.de/mcp/client"
	"go.klarlabs.de/mcp/middleware"
	"go.klarlabs.de/mcp/protocol"
	"go.klarlabs.de/mcp/testutil"
)

type GreetInput struct {
	Name string `json:"name" jsonschema:"required,description=Who to greet"`
}

type SumInput struct {
	A int `json:"a" jsonschema:"required"`
	B int `json:"b" jsonschema:"required"`
}

type SumOutput struct {
	Sum int `json:"sum"`
}

func newOldAPIServer(calls *atomic.Int64) *mcp.Server {
	srv := mcp.NewServer(mcp.ServerInfo{Name: "legacy", Version: "1.30.1"})

	counting := func(next middleware.HandlerFunc) middleware.HandlerFunc {
		return func(ctx context.Context, req *protocol.Request) (*protocol.Response, error) {
			calls.Add(1)
			return next(ctx, req)
		}
	}
	srv.Use(mcp.Recover(), mcp.RequestID(), mcp.Timeout(5*time.Second), counting)

	srv.Tool("greet").
		Description("Say hello").
		Handler(func(ctx context.Context, in GreetInput) (string, error) {
			return "Hello, " + in.Name + "!", nil
		})

	srv.Tool("sum").
		Description("Add two numbers").
		OutputSchema(SumOutput{}).
		Handler(func(in SumInput) (SumOutput, error) {
			return SumOutput{Sum: in.A + in.B}, nil
		})

	srv.Tool("fail").Handler(func(in struct{}) (string, error) {
		return "", errors.New("boom")
	})

	srv.Resource("config://{name}").
		Name("Config").
		MimeType("text/plain").
		Handler(func(ctx context.Context, uri string, params map[string]string) (*mcp.ResourceContent, error) {
			return &mcp.ResourceContent{URI: uri, MimeType: "text/plain", Text: "value of " + params["name"]}, nil
		})

	srv.Prompt("review").
		Description("Review code").
		Argument("language", "Programming language", true).
		Handler(func(ctx context.Context, args map[string]string) (*mcp.PromptResult, error) {
			return &mcp.PromptResult{
				Messages: []mcp.PromptMessage{{
					Role:    "user",
					Content: mcp.TextContent{Type: "text", Text: fmt.Sprintf("Review this %s code", args["language"])},
				}},
			}, nil
		})

	return srv
}

func TestOldAPIProgramRunsThroughForwarders(t *testing.T) {
	var calls atomic.Int64
	srv := newOldAPIServer(&calls)

	tc := testutil.NewTestClient(t, srv)
	defer tc.Close()

	tests := []struct {
		name    string
		tool    string
		args    any
		want    string
		wantErr bool
	}{
		{name: "typed string result", tool: "greet", args: map[string]any{"name": "Ada"}, want: "Hello, Ada!"},
		{name: "validation rejects missing field", tool: "greet", args: map[string]any{}, wantErr: true},
		{name: "handler error", tool: "fail", args: map[string]any{}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tc.CallTool(tt.tool, tt.args)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("CallTool(%s) = %q, want error", tt.tool, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("CallTool(%s): %v", tt.tool, err)
			}
			if !strings.Contains(got, tt.want) {
				t.Fatalf("CallTool(%s) = %q, want it to contain %q", tt.tool, got, tt.want)
			}
		})
	}

	text, err := tc.ReadResource("config://region")
	if err != nil || text != "value of region" {
		t.Fatalf("ReadResource = %q, %v", text, err)
	}

	prompt, err := tc.GetPrompt("review", map[string]string{"language": "Go"})
	if err != nil || !strings.Contains(fmt.Sprint(prompt), "Review this Go code") {
		t.Fatalf("GetPrompt = %v, %v", prompt, err)
	}
}

// TestOldAPIOverHTTP serves the old-API server with mcp.ServeHTTP and calls it
// with the old client package, so middleware, transport and client
// forwarders all run.
func TestOldAPIOverHTTP(t *testing.T) {
	var calls atomic.Int64
	srv := newOldAPIServer(&calls)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	served := make(chan error, 1)
	go func() { served <- mcp.ServeHTTP(ctx, srv, addr) }()
	waitHealthy(t, addr)

	tr, err := client.NewHTTPTransport("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	c := client.New(tr, client.WithTimeout(5*time.Second))
	defer func() { _ = c.Close() }()
	if _, err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	out, err := client.Call[SumInput, SumOutput](ctx, c, "sum", SumInput{A: 2, B: 3})
	if err != nil {
		t.Fatalf("Call(sum): %v", err)
	}
	if out.Sum != 5 {
		t.Fatalf("sum = %d, want 5", out.Sum)
	}
	if calls.Load() == 0 {
		t.Fatal("middleware registered with srv.Use through the old API never ran")
	}

	cancel()
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("ServeHTTP did not stop after cancel")
	}
}

func waitHealthy(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + addr + "/health")
		if err == nil {
			_ = resp.Body.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("server did not become healthy")
}
