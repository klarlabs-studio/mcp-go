package mcp_test

import (
	"reflect"
	"testing"

	"go.klarlabs.de/mcp"
	"go.klarlabs.de/mcp/client"
	"go.klarlabs.de/mcp/server"

	"go.klarlabs.de/mote"
	moteclient "go.klarlabs.de/mote/client"
	moteserver "go.klarlabs.de/mote/server"
)

// Each helper takes the old type; calling it with a value built through the
// new path only compiles because the forwarders are aliases.
func takesOldServer(s *mcp.Server) *mcp.Server           { return s }
func takesOldMiddleware(m mcp.Middleware) mcp.Middleware { return m }

// TestOldAndNewTypesAreIdentical proves values cross the old/new boundary
// without conversion, so a codebase can migrate one package at a time.
func TestOldAndNewTypesAreIdentical(t *testing.T) {
	newSrv := mote.NewServer(mote.ServerInfo{Name: "x", Version: "1"})
	if takesOldServer(newSrv) != newSrv {
		t.Fatal("server did not round-trip")
	}
	if takesOldMiddleware(mote.Recover()) == nil {
		t.Fatal("middleware did not round-trip")
	}

	tests := []struct {
		name     string
		old, new any
	}{
		{"root Server", (*mcp.Server)(nil), (*mote.Server)(nil)},
		{"root ServerInfo", mcp.ServerInfo{}, mote.ServerInfo{}},
		{"root Middleware", mcp.Middleware(nil), mote.Middleware(nil)},
		{"server.Server", (*server.Server)(nil), (*moteserver.Server)(nil)},
		{"client.Client", (*client.Client)(nil), (*moteclient.Client)(nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if o, n := reflect.TypeOf(tt.old), reflect.TypeOf(tt.new); o != n {
				t.Fatalf("old type %v differs from new type %v", o, n)
			}
		})
	}
}
