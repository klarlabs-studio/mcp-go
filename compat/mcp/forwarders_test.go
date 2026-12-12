package mcp_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/importer"
	"go/token"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"
)

const (
	moteModule = "go.klarlabs.de/mote"
	mcpModule  = "go.klarlabs.de/mcp"
)

type listedPkg struct {
	ImportPath string
	Name       string
	Export     string
	GoFiles    []string
}

// TestEveryMoteIdentifierHasAForwarder fails when mote gains a public
// package or exported identifier that go.klarlabs.de/mcp does not forward.
// Fix it by running `go run ./internal/compatgen` at the repository root.
func TestEveryMoteIdentifierHasAForwarder(t *testing.T) {
	if testing.Short() {
		t.Skip("loads export data with the go tool; skipped in -short")
	}
	// Discover mote's packages from the mote module itself (examples there
	// have dependencies this module does not need), then load export data
	// for the public ones and for every forwarder package from here.
	motePkgs, _ := goList(t, "-C", "../..", "./...")
	patterns := []string{mcpModule + "/..."}
	for _, p := range motePkgs {
		if isPublicMotePackage(p) {
			patterns = append(patterns, p.ImportPath)
		}
	}
	listed, exports := goList(t, patterns...)
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		f, ok := exports[path]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(f)
	})

	var missing []string
	checked := 0
	for _, p := range listed {
		if !isPublicMotePackage(p) {
			continue
		}
		oldPath := mcpModule + strings.TrimPrefix(p.ImportPath, moteModule)
		if _, ok := exports[oldPath]; !ok {
			missing = append(missing, "package "+oldPath)
			continue
		}
		motepkg, err := imp.Import(p.ImportPath)
		if err != nil {
			t.Fatal(err)
		}
		oldPkg, err := imp.Import(oldPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range motepkg.Scope().Names() {
			if !token.IsExported(name) {
				continue
			}
			checked++
			if oldPkg.Scope().Lookup(name) == nil {
				missing = append(missing, oldPath+"."+name)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no mote identifiers found; package discovery is broken")
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("%d mote identifiers have no forwarder in %s (run `go run ./internal/compatgen` at the repo root):\n  %s",
			len(missing), mcpModule, strings.Join(missing, "\n  "))
	}
	t.Logf("checked %d exported mote identifiers", checked)
}

func isPublicMotePackage(p listedPkg) bool {
	if p.ImportPath != moteModule && !strings.HasPrefix(p.ImportPath, moteModule+"/") {
		return false
	}
	for seg := range strings.SplitSeq(p.ImportPath, "/") {
		if seg == "internal" || seg == "examples" {
			return false
		}
	}
	return len(p.GoFiles) > 0 && p.Name != "main"
}

func goList(t *testing.T, patterns ...string) ([]listedPkg, map[string]string) {
	t.Helper()
	args := make([]string, 0, len(patterns)+4)
	if len(patterns) > 1 && patterns[0] == "-C" {
		// -C must be the first flag; this listing needs no export data.
		args = append(args, "-C", patterns[1], "list", "-json=ImportPath,Name,GoFiles")
		patterns = patterns[2:]
	} else {
		args = append(args, "list", "-export", "-deps", "-json=ImportPath,Name,Export,GoFiles")
	}
	args = append(args, patterns...)
	cmd := exec.Command("go", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	var pkgs []listedPkg
	exports := map[string]string{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		pkgs = append(pkgs, p)
		if p.Export != "" {
			exports[p.ImportPath] = p.Export
		}
	}
	return pkgs, exports
}
