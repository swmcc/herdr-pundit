package engine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// allowedThirdParty is the engine's only dependency outside the standard library.
// Counting graphemes is part of the reply rules, and the standard library can't.
var allowedThirdParty = map[string]bool{
	"github.com/rivo/uniseg": true,
}

// forbiddenStd are standard library packages that reach the outside world.
var forbiddenStd = map[string]bool{
	"io/ioutil": true,
	"net":       true,
	"net/http":  true,
	"os":        true,
	"os/exec":   true,
	"os/signal": true,
	"syscall":   true,
	"unsafe":    true,
}

// clockReads are the time functions that read the clock. Time is passed in.
var clockReads = map[string]bool{
	"Now":   true,
	"Since": true,
	"Until": true,
	"Tick":  true,
	"After": true,
}

// TestEngineIsPure fails the build if the engine reaches outside itself. The
// boundary is a test, not a convention: see docs/adr/0003-pure-engine.md.
func TestEngineIsPure(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, parser.ImportsOnly|parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if reason := forbiddenImport(path); reason != "" {
				t.Errorf("%s imports %q: %s", fset.Position(imp.Pos()), path, reason)
			}
		}

		full, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		timeName := importName(full, "time")
		if timeName == "" {
			checked++
			continue
		}
		ast.Inspect(full, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == timeName && clockReads[sel.Sel.Name] {
				t.Errorf("%s calls time.%s: pass the time in instead", fset.Position(sel.Pos()), sel.Sel.Name)
			}
			return true
		})
		checked++
	}
	if checked == 0 {
		t.Fatal("found no engine source files to check")
	}
}

// TestForbiddenImport checks the rule itself, so a typo can't make the boundary
// test pass everything.
func TestForbiddenImport(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		banned bool
	}{
		{"pure standard library is fine", "strings", false},
		{"nested standard library is fine", "unicode/utf8", false},
		{"uniseg is the one allowed dependency", "github.com/rivo/uniseg", false},
		{"other internal packages are banned", "github.com/swmcc/herdr-pundit/internal/store", true},
		{"other third party packages are banned", "github.com/pelletier/go-toml/v2", true},
		{"the network is banned", "net/http", true},
		{"the disk is banned", "os", true},
		{"processes are banned", "os/exec", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := forbiddenImport(tt.path) != ""; got != tt.banned {
				t.Errorf("forbiddenImport(%q) banned = %v, want %v", tt.path, got, tt.banned)
			}
		})
	}
}

func forbiddenImport(path string) string {
	if allowedThirdParty[path] {
		return ""
	}
	if strings.HasPrefix(path, "github.com/swmcc/herdr-pundit/") {
		return "the engine never imports another internal package"
	}
	if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
		return "the engine has no third party dependencies except uniseg"
	}
	if forbiddenStd[path] {
		return "the engine never touches the network, the disk or a process"
	}
	return ""
}

// importName is what a file calls an imported package, or "" if it doesn't import it.
func importName(f *ast.File, path string) string {
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		if p != path {
			continue
		}
		if imp.Name != nil {
			return imp.Name.Name
		}
		return path[strings.LastIndex(path, "/")+1:]
	}
	return ""
}
