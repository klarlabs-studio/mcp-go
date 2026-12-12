// Package compatcheck runs the go.klarlabs.de/mcp forwarding module's checks
// from the root module, so the shared CI (which tests only the root module)
// also guards the forwarders. See ADR 0001.
package compatcheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go %v in %s: %v\n%s", args, dir, err, out)
	}
}

func TestCompatModule(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and tests the nested compat module; skipped in -short")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go tool not on PATH")
	}
	root := repoRoot(t)
	compat := filepath.Join(root, "compat", "mcp")

	tests := []struct {
		name string
		dir  string
		args []string
	}{
		{"generated forwarders are up to date", root, []string{"run", "./internal/compatgen", "-check"}},
		{"forwarders vet clean", compat, []string{"vet", "./..."}},
		{"old-API program and coverage guard pass", compat, []string{"test", "-count=1", "./..."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { run(t, tt.dir, tt.args...) })
	}
}
