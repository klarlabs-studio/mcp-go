package main

import (
	"reflect"
	"testing"
)

func TestOldPath(t *testing.T) {
	tests := []struct{ in, want string }{
		{"go.klarlabs.de/mote", "go.klarlabs.de/mcp"},
		{"go.klarlabs.de/mote/server", "go.klarlabs.de/mcp/server"},
		{"go.klarlabs.de/mote/transport/grpc/mcpv1", "go.klarlabs.de/mcp/transport/grpc/mcpv1"},
	}
	for _, tt := range tests {
		if got := oldPath(tt.in); got != tt.want {
			t.Errorf("oldPath(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestIsPublic(t *testing.T) {
	tests := []struct {
		name string
		pkg  listedPkg
		want bool
	}{
		{"root", listedPkg{ImportPath: "go.klarlabs.de/mote", Name: "mote", GoFiles: []string{"mote.go"}}, true},
		{"subpackage", listedPkg{ImportPath: "go.klarlabs.de/mote/server", Name: "server", GoFiles: []string{"a.go"}}, true},
		{"internal", listedPkg{ImportPath: "go.klarlabs.de/mote/internal/doccheck", Name: "doccheck", GoFiles: []string{"a.go"}}, false},
		{"example", listedPkg{ImportPath: "go.klarlabs.de/mote/examples/stores", Name: "stores", GoFiles: []string{"a.go"}}, false},
		{"test-only", listedPkg{ImportPath: "go.klarlabs.de/mote/e2e", Name: "e2e"}, false},
		{"command", listedPkg{ImportPath: "go.klarlabs.de/mote/cmd/x", Name: "main", GoFiles: []string{"a.go"}}, false},
		{"other module", listedPkg{ImportPath: "go.klarlabs.de/motel", Name: "motel", GoFiles: []string{"a.go"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isPublic(tt.pkg); got != tt.want {
				t.Errorf("isPublic(%s) = %v, want %v", tt.pkg.ImportPath, got, tt.want)
			}
		})
	}
}

func TestSplitStd(t *testing.T) {
	got := splitStd([]string{"context", "go.klarlabs.de/mote", "net/http", "google.golang.org/grpc"})
	want := [2][]string{{"context", "net/http"}, {"go.klarlabs.de/mote", "google.golang.org/grpc"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("splitStd = %v, want %v", got, want)
	}
}
