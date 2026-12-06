// Command compatgen generates the go.klarlabs.de/mcp forwarding module in
// compat/mcp from the public API of go.klarlabs.de/mote (see ADR 0001).
//
// For every public mote package it writes one file, zz_forward.go, into the
// matching compat package:
//
//   - types become aliases (type X = mote.X; generic aliases keep their type
//     parameters), so old and new values are the same type;
//   - constants become const X = mote.X;
//   - functions become wrappers with the same signature, including generic
//     functions;
//   - variables, and functions whose signature names a type that cannot be
//     spelled outside mote, become var X = mote.X.
//
// Run it from the repository root:
//
//	go run ./internal/compatgen          # regenerate compat/mcp
//	go run ./internal/compatgen -check   # fail if compat/mcp is stale
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	newModule = "go.klarlabs.de/mote"
	oldModule = "go.klarlabs.de/mcp"
	outDir    = "compat/mcp"
	outFile   = "zz_forward.go"
)

func main() {
	check := flag.Bool("check", false, "report stale or missing forwarders instead of writing them")
	flag.Parse()
	if err := run(*check); err != nil {
		fmt.Fprintln(os.Stderr, "compatgen:", err)
		os.Exit(1)
	}
}

type listedPkg struct {
	ImportPath string
	Name       string
	Export     string
	GoFiles    []string
	Standard   bool
}

func run(check bool) error {
	pkgs, exports, err := listPackages()
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(p string) (io.ReadCloser, error) {
		f, ok := exports[p]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", p)
		}
		return os.Open(filepath.Clean(f))
	})

	var stale []string
	for _, lp := range pkgs {
		tp, err := imp.Import(lp.ImportPath)
		if err != nil {
			return fmt.Errorf("import %s: %w", lp.ImportPath, err)
		}
		src, err := generate(tp)
		if err != nil {
			return fmt.Errorf("%s: %w", lp.ImportPath, err)
		}
		dst := filepath.Join(outDir, filepath.FromSlash(relPath(lp.ImportPath)), outFile)
		if check {
			cur, err := os.ReadFile(filepath.Clean(dst))
			if err != nil || !bytes.Equal(cur, src) {
				stale = append(stale, dst)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(dst, src, 0o600); err != nil {
			return err
		}
	}
	if len(stale) > 0 {
		return fmt.Errorf("forwarders out of date (run go run ./internal/compatgen): %s", strings.Join(stale, ", "))
	}
	return nil
}

// listPackages returns the public mote packages (non-internal, non-example,
// with non-test Go files) and export-data files for them and all their deps.
func listPackages() ([]listedPkg, map[string]string, error) {
	cmd := exec.Command("go", "list", "-export", "-deps", "-json=ImportPath,Name,Export,GoFiles,Standard", newModule+"/...")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, nil, fmt.Errorf("go list: %w", err)
	}
	exports := map[string]string{}
	var public []listedPkg
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, nil, err
		}
		if p.Export != "" {
			exports[p.ImportPath] = p.Export
		}
		if isPublic(p) {
			public = append(public, p)
		}
	}
	sort.Slice(public, func(i, j int) bool { return public[i].ImportPath < public[j].ImportPath })
	return public, exports, nil
}

func isPublic(p listedPkg) bool {
	if p.ImportPath != newModule && !strings.HasPrefix(p.ImportPath, newModule+"/") {
		return false
	}
	rel := relPath(p.ImportPath)
	for seg := range strings.SplitSeq(rel, "/") {
		if seg == "internal" || seg == "examples" {
			return false
		}
	}
	return len(p.GoFiles) > 0 && p.Name != "main"
}

// relPath is the package path relative to the mote module root ("" for root).
func relPath(importPath string) string {
	return strings.TrimPrefix(strings.TrimPrefix(importPath, newModule), "/")
}

// oldPath is the go.klarlabs.de/mcp path of the forwarder for a mote package.
func oldPath(importPath string) string {
	if rel := relPath(importPath); rel != "" {
		return oldModule + "/" + rel
	}
	return oldModule
}

// compatName is the package name of the forwarder: the root becomes mcp.
func compatName(tp *types.Package) string {
	if tp.Path() == newModule {
		return "mcp"
	}
	return tp.Name()
}

type gen struct {
	target  *types.Package
	imports map[string]string // path -> local name
	used    map[string]bool   // local names in use
}

func (g *gen) qualifier(p *types.Package) string {
	if p == g.target {
		return "" // spelled through this package's own aliases
	}
	return g.importName(p)
}

func (g *gen) importName(p *types.Package) string {
	if n, ok := g.imports[p.Path()]; ok {
		return n
	}
	name := p.Name()
	for i := 2; g.used[name]; i++ {
		name = fmt.Sprintf("%s%d", p.Name(), i)
	}
	g.imports[p.Path()] = name
	g.used[name] = true
	return name
}

func generate(tp *types.Package) ([]byte, error) {
	g := &gen{target: tp, imports: map[string]string{}, used: map[string]bool{}}
	tgt := g.targetName()

	var body bytes.Buffer
	scope := tp.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		decl, err := g.forward(obj, tgt)
		if err != nil {
			return nil, err
		}
		body.WriteString(decl)
		body.WriteString("\n")
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "// Code generated by %s/internal/compatgen. DO NOT EDIT.\n\n", newModule)
	fmt.Fprintf(&buf, "// Package %s is the former import path of\n// %s.\n//\n", compatName(tp), tp.Path())
	fmt.Fprintf(&buf, "// Every exported identifier forwards to %s. Types are\n", tp.Path())
	buf.WriteString("// aliases, so values pass freely between code on the old and the new\n")
	fmt.Fprintf(&buf, "// import path. New code should import %s; this package\n", tp.Path())
	buf.WriteString("// gets no features of its own. The module go.klarlabs.de/mcp is deprecated\n")
	buf.WriteString("// (see its go.mod); identifiers are not individually marked deprecated so\n")
	buf.WriteString("// that existing lint gates keep passing.\n")
	fmt.Fprintf(&buf, "package %s // import %q\n\n", compatName(tp), oldPath(tp.Path()))

	paths := make([]string, 0, len(g.imports))
	for p := range g.imports {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	buf.WriteString("import (\n")
	for i, group := range splitStd(paths) {
		if i > 0 && len(group) > 0 {
			buf.WriteString("\n")
		}
		for _, p := range group {
			if n := g.imports[p]; n != path.Base(p) {
				fmt.Fprintf(&buf, "\t%s %q\n", n, p)
			} else {
				fmt.Fprintf(&buf, "\t%q\n", p)
			}
		}
	}
	buf.WriteString(")\n\n")
	buf.Write(body.Bytes())

	src, err := format.Source(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("format: %w\n%s", err, buf.Bytes())
	}
	return src, nil
}

// splitStd groups import paths goimports-style: standard library first.
func splitStd(paths []string) [2][]string {
	var g [2][]string
	for _, p := range paths {
		if first, _, _ := strings.Cut(p, "/"); strings.Contains(first, ".") {
			g[1] = append(g[1], p)
		} else {
			g[0] = append(g[0], p)
		}
	}
	return g
}

// targetName reserves the import name used for the forwarded package itself.
// The root package is imported as mote; subpackages keep their own name.
func (g *gen) targetName() string {
	name := g.target.Name()
	g.imports[g.target.Path()] = name
	g.used[name] = true
	return name
}

func (g *gen) forward(obj types.Object, tgt string) (string, error) {
	name := obj.Name()
	switch o := obj.(type) {
	case *types.TypeName:
		tparams := typeParamsOf(o.Type())
		if tparams == nil || tparams.Len() == 0 {
			return fmt.Sprintf("type %s = %s.%s\n", name, tgt, name), nil
		}
		decl, args := g.typeParamList(tparams)
		return fmt.Sprintf("type %s%s = %s.%s%s\n", name, decl, tgt, name, args), nil
	case *types.Const:
		return fmt.Sprintf("const %s = %s.%s\n", name, tgt, name), nil
	case *types.Var:
		return fmt.Sprintf("var %s = %s.%s\n", name, tgt, name), nil
	case *types.Func:
		sig := o.Type().(*types.Signature)
		if !g.spellable(sig) {
			if sig.TypeParams().Len() > 0 {
				return "", fmt.Errorf("generic func %s has an unspellable signature", name)
			}
			return fmt.Sprintf("var %s = %s.%s\n", name, tgt, name), nil
		}
		return g.wrapper(name, sig, tgt), nil
	}
	return "", fmt.Errorf("unsupported object %s (%T)", name, obj)
}

func typeParamsOf(t types.Type) *types.TypeParamList {
	switch t := t.(type) {
	case *types.Alias:
		return t.TypeParams()
	case *types.Named:
		if t.Origin() == t {
			return t.TypeParams()
		}
	}
	return nil
}

func (g *gen) typeParamList(tps *types.TypeParamList) (decl, args string) {
	var d, a []string
	for i := 0; i < tps.Len(); i++ {
		tp := tps.At(i)
		d = append(d, tp.Obj().Name()+" "+types.TypeString(tp.Constraint(), g.qualifier))
		a = append(a, tp.Obj().Name())
	}
	return "[" + strings.Join(d, ", ") + "]", "[" + strings.Join(a, ", ") + "]"
}

func (g *gen) wrapper(name string, sig *types.Signature, tgt string) string {
	var tdecl, targs string
	if sig.TypeParams().Len() > 0 {
		tdecl, targs = g.typeParamList(sig.TypeParams())
	}
	params := sig.Params()
	var ps, as []string
	for i := 0; i < params.Len(); i++ {
		pn := fmt.Sprintf("p%d", i)
		t := params.At(i).Type()
		if sig.Variadic() && i == params.Len()-1 {
			ps = append(ps, pn+" ..."+types.TypeString(t.(*types.Slice).Elem(), g.qualifier))
			as = append(as, pn+"...")
			continue
		}
		ps = append(ps, pn+" "+types.TypeString(t, g.qualifier))
		as = append(as, pn)
	}
	var rs []string
	for i := 0; i < sig.Results().Len(); i++ {
		rs = append(rs, types.TypeString(sig.Results().At(i).Type(), g.qualifier))
	}
	results := ""
	switch len(rs) {
	case 0:
	case 1:
		results = " " + rs[0]
	default:
		results = " (" + strings.Join(rs, ", ") + ")"
	}
	call := fmt.Sprintf("%s.%s%s(%s)", tgt, name, targs, strings.Join(as, ", "))
	if len(rs) > 0 {
		call = "return " + call
	}
	return fmt.Sprintf("func %s%s(%s)%s {\n\t%s\n}\n", name, tdecl, strings.Join(ps, ", "), results, call)
}

// spellable reports whether every named type in sig can be written outside
// the mote module: exported, and not from an internal package.
func (g *gen) spellable(sig *types.Signature) bool {
	w := spellWalker{seen: map[types.Type]bool{}, ok: true}
	w.walk(sig)
	return w.ok
}

type spellWalker struct {
	seen map[types.Type]bool
	ok   bool
}

func (w *spellWalker) walk(t types.Type) {
	if !w.ok || w.seen[t] {
		return
	}
	w.seen[t] = true
	switch t := t.(type) {
	case *types.Named:
		w.object(t.Obj())
		for a := range t.TypeArgs().Types() {
			w.walk(a)
		}
	case *types.Alias:
		w.object(t.Obj())
		w.walk(types.Unalias(t))
	case *types.Pointer:
		w.walk(t.Elem())
	case *types.Slice:
		w.walk(t.Elem())
	case *types.Array:
		w.walk(t.Elem())
	case *types.Chan:
		w.walk(t.Elem())
	case *types.Map:
		w.walk(t.Key())
		w.walk(t.Elem())
	case *types.Signature:
		w.tuple(t.Params())
		w.tuple(t.Results())
	case *types.Struct:
		for f := range t.Fields() {
			w.walk(f.Type())
		}
	case *types.Interface:
		for m := range t.Methods() {
			w.walk(m.Type())
		}
	}
}

func (w *spellWalker) tuple(vars *types.Tuple) {
	for v := range vars.Variables() {
		w.walk(v.Type())
	}
}

func (w *spellWalker) object(obj *types.TypeName) {
	if obj.Pkg() != nil && (!obj.Exported() || strings.Contains(obj.Pkg().Path(), "/internal")) {
		w.ok = false
	}
}
