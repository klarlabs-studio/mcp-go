// Package doccheck compiles every Go code example in the user-facing
// documentation (README, docs/, examples/README, the website) against the
// current module, so the docs cannot drift from the public API.
//
// Each fenced ```go block (and each Go template literal in website/*.astro)
// becomes its own package in a throwaway module that replaces
// go.klarlabs.de/mote with this checkout. All blocks compile in one
// `go build` run; //line directives make errors point at the doc line.
//
// Snippets may be fragments: statements are wrapped in a function body,
// imports are added by package qualifier, and a small preamble declares the
// identifiers fragments conventionally assume (srv, ctx, logger). Unused
// variables and imports, and undefined *unqualified* identifiers
// (application helpers such as performSearch), are tolerated; everything
// that touches the library API must type-check.
//
// A block that intentionally shows another library's API (migration
// "before" snippets) opts out with this line directly above its fence
// (or above the <pre> in an .astro page):
//
//	<!-- doccheck:skip -->
package doccheck

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// docGlobs lists the documentation that is checked. Keep it in sync with
// what context7.json indexes.
var docGlobs = []string{
	"README.md",
	"docs/*.md",
	"examples/README.md",
	"website/src/pages/*.astro",
	"website/src/pages/blog/*.astro",
}

// historicalDocs are design records kept for provenance. They describe the
// v0.1 MVP, are deliberately not updated, and are not indexed by Context7.
var historicalDocs = map[string]bool{
	"docs/prd.md": true,
	"docs/tdd.md": true,
}

const skipMarker = "<!-- doccheck:skip -->"

// knownImports maps a package qualifier used in snippets to its import path.
var knownImports = map[string]string{
	"mote":       "go.klarlabs.de/mote",
	"middleware": "go.klarlabs.de/mote/middleware",
	"server":     "go.klarlabs.de/mote/server",
	"protocol":   "go.klarlabs.de/mote/protocol",
	"transport":  "go.klarlabs.de/mote/transport",
	"client":     "go.klarlabs.de/mote/client",
	"schema":     "go.klarlabs.de/mote/schema",
	"testutil":   "go.klarlabs.de/mote/testutil",
	"context":    "context",
	"errors":     "errors",
	"fmt":        "fmt",
	"log":        "log",
	"slog":       "log/slog",
	"os":         "os",
	"signal":     "os/signal",
	"syscall":    "syscall",
	"strings":    "strings",
	"time":       "time",
	"json":       "encoding/json",
	"http":       "net/http",
	"sync":       "sync",
	"testing":    "testing",
	"io":         "io",
	"embed":      "embed",
	"tls":        "crypto/tls",
	"strconv":    "strconv",
}

// preamble declares identifiers that fragments conventionally assume. A
// snippet that declares one of them at top level keeps its own.
var preamble = []struct{ name, decl string }{
	{"srv", `var srv = mote.NewServer(mote.ServerInfo{Name: "doc", Version: "0.0.0"})`},
	{"ctx", `var ctx = context.Background()`},
	{"logger", `var logger mote.Logger`},
}

type snippet struct {
	file string // repo-relative doc path
	line int    // 1-based doc line of the first code line
	code string
}

func TestDocExamplesCompile(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles every doc snippet with the go tool; skipped in -short")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not on PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	snippets := collectSnippets(t, root)
	if len(snippets) == 0 {
		t.Fatal("no Go snippets found; doc globs are stale")
	}

	work := t.TempDir()
	writeModule(t, root, work)
	for i, s := range snippets {
		dir := filepath.Join(work, fmt.Sprintf("s%03d", i))
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "snippet.go"), []byte(render(s)), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.Command(goBin, "build", "-gcflags=-e", "-o", os.DevNull, "./...")
	cmd.Dir = work
	// GOPROXY=off: snippets may only use this module and its dependencies.
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod", "GOPROXY=off")
	out, _ := cmd.CombinedOutput()

	var problems []string
	for l := range strings.SplitSeq(string(out), "\n") {
		if isRealError(l) {
			problems = append(problems, l)
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		t.Fatalf("%d doc snippet error(s):\n%s", len(problems), strings.Join(problems, "\n"))
	}
	t.Logf("compiled %d Go snippets", len(snippets))
}

func writeModule(t *testing.T, root, work string) {
	t.Helper()
	mod := "module doccheck.invalid\n\ngo 1.25\n\nrequire go.klarlabs.de/mote v1.31.0\n\nreplace go.klarlabs.de/mote => " + root + "\n"
	if err := os.WriteFile(filepath.Join(work, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "go.sum"), sum, 0o600); err != nil {
		t.Fatal(err)
	}
}

func collectSnippets(t *testing.T, root string) []snippet {
	t.Helper()
	var all []snippet
	for _, g := range docGlobs {
		matches, err := filepath.Glob(filepath.Join(root, g))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range matches {
			rel, err := filepath.Rel(root, m)
			if err != nil {
				t.Fatal(err)
			}
			rel = filepath.ToSlash(rel)
			if historicalDocs[rel] {
				continue
			}
			data, err := os.ReadFile(m)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(rel, ".astro") {
				all = append(all, astroSnippets(rel, string(data))...)
			} else {
				all = append(all, markdownSnippets(rel, string(data))...)
			}
		}
	}
	return all
}

var fenceRe = regexp.MustCompile("^\\s*```(\\S*)")

func markdownSnippets(file, text string) []snippet {
	var (
		out                 []snippet
		inBlock, isGo, skip bool
		start, n            int
		buf                 []string
		prev                string
	)
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		n++
		line := sc.Text()
		switch m := fenceRe.FindStringSubmatch(line); {
		case m != nil && !inBlock:
			inBlock, isGo = true, m[1] == "go"
			skip = strings.TrimSpace(prev) == skipMarker
			start, buf = n+1, buf[:0]
		case m != nil && inBlock:
			if isGo && !skip {
				out = append(out, snippet{file: file, line: start, code: strings.Join(buf, "\n")})
			}
			inBlock = false
		case inBlock:
			buf = append(buf, line)
		}
		prev = line
	}
	return out
}

var astroRe = regexp.MustCompile("(?s)<pre><code>\\{`(.*?)`\\}</code></pre>")

func astroSnippets(file, text string) []snippet {
	var out []snippet
	for _, loc := range astroRe.FindAllStringSubmatchIndex(text, -1) {
		code := text[loc[2]:loc[3]]
		before := text[:loc[0]]
		if !looksLikeGo(code) || strings.HasSuffix(strings.TrimSpace(before), skipMarker) {
			continue
		}
		line := strings.Count(text[:loc[2]], "\n") + 1
		code = strings.NewReplacer("\\`", "`", "\\${", "${").Replace(code)
		out = append(out, snippet{file: file, line: line, code: code})
	}
	return out
}

func looksLikeGo(code string) bool {
	trim := strings.TrimSpace(code)
	for _, p := range []string{"go ", "$", "{", "npm ", "./"} {
		if strings.HasPrefix(trim, p) {
			return false
		}
	}
	for _, kw := range []string{"package ", "func ", ":=", "srv.", "mcp."} {
		if strings.Contains(code, kw) {
			return true
		}
	}
	return false
}

var (
	pkgClauseRe  = regexp.MustCompile(`(?m)^package \w+`)
	topDeclRe    = regexp.MustCompile(`^(func|type|var|const|import)[ (]`)
	qualRe       = regexp.MustCompile(`\b([a-z][a-z0-9]*)\.[A-Za-z_]`)
	importPathRe = regexp.MustCompile(`"([^"]+)"`)
)

func render(s snippet) string {
	if pkgClauseRe.MatchString(s.code) {
		// A complete file: compile verbatim.
		return fmt.Sprintf("//line %s:%d\n%s\n", s.file, s.line, s.code)
	}

	top, body := splitTopLevel(s.code)

	paths := map[string]bool{knownImports["mote"]: true, knownImports["context"]: true}
	for _, m := range qualRe.FindAllStringSubmatch(s.code, -1) {
		if p, ok := knownImports[m[1]]; ok {
			paths[p] = true
		}
	}
	var decls []chunk
	for _, d := range top {
		if strings.HasPrefix(d.text, "import") {
			for _, m := range importPathRe.FindAllStringSubmatch(d.text, -1) {
				paths[m[1]] = true
			}
			continue
		}
		decls = append(decls, d)
	}
	sorted := make([]string, 0, len(paths))
	for p := range paths {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)

	var b strings.Builder
	b.WriteString("package snippet\n\nimport (\n")
	for _, p := range sorted {
		fmt.Fprintf(&b, "\t%q\n", p)
	}
	b.WriteString(")\n")
	for _, p := range preamble {
		if regexp.MustCompile(`(?m)^(var|const|func|type) ` + p.name + `\b`).MatchString(s.code) {
			continue
		}
		fmt.Fprintf(&b, "\n%s\n\nvar _ = %s\n", p.decl, p.name)
	}
	for _, d := range decls {
		fmt.Fprintf(&b, "\n//line %s:%d\n%s\n", s.file, s.line+d.offset, d.text)
	}
	if strings.TrimSpace(body) != "" {
		fmt.Fprintf(&b, "\nfunc _() {\n//line %s:%d\n%s\n}\n", s.file, s.line, body)
	}
	return b.String()
}

type chunk struct {
	offset int // line offset within the snippet
	text   string
}

// splitTopLevel separates column-0 declarations (func/type/var/const/import,
// each ending at its column-0 closing brace or paren) from the statements in
// between. Statements keep their line positions (declaration lines are
// blanked) so //line directives stay accurate.
func splitTopLevel(code string) ([]chunk, string) {
	lines := strings.Split(code, "\n")
	var (
		top          []chunk
		body         = make([]string, len(lines))
		hasStatement bool
	)
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if topDeclRe.MatchString(l) {
			start := i
			tail := strings.TrimRight(l, " \t")
			if strings.HasSuffix(tail, "{") || strings.HasSuffix(tail, "(") {
				for i+1 < len(lines) {
					i++
					if strings.HasPrefix(lines[i], "}") || strings.HasPrefix(lines[i], ")") {
						break
					}
				}
			}
			top = append(top, chunk{offset: start, text: strings.Join(lines[start:i+1], "\n")})
			continue
		}
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "//") {
			hasStatement = true
		}
		body[i] = l
	}
	if !hasStatement {
		return top, ""
	}
	return top, strings.Join(body, "\n")
}

var (
	errLineRe   = regexp.MustCompile(`^[^\s#].*:\d+(:\d+)?: `)
	tolerableRe = regexp.MustCompile(`declared and not used|imported and not used|: undefined: [A-Za-z_][A-Za-z0-9_]*$`)
)

func isRealError(line string) bool {
	return errLineRe.MatchString(line) && !tolerableRe.MatchString(line)
}
