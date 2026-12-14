package app_test

import (
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Check the whole dependency graph, including transitive imports and the
// composition root. A headless build must work without terminal libraries.
func TestFrontendBoundaries(t *testing.T) {
	for _, test := range []struct {
		tags      string
		pkgs      []string
		forbidden []string
	}{
		{"", []string{"axoncode/app", "axoncode/runner", "axoncode/agent", "axoncode/workflow", "axoncode/cli"}, []string{"axoncode/web", "axoncode/tui", "bubbletea"}},
		{"no_tui", []string{"axoncode"}, []string{"axoncode/tui", "bubbletea"}},
		{"no_web", []string{"axoncode"}, []string{"axoncode/web"}},
		{"no_web,no_tui", []string{"axoncode"}, []string{"axoncode/tui", "bubbletea", "axoncode/web"}},
	} {
		args := append([]string{"list", "-deps", "-tags=" + test.tags}, test.pkgs...)
		out, err := exec.Command("go", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("go list %v: %v\n%s", args, err, out)
		}
		for _, dep := range strings.Fields(string(out)) {
			for _, forbidden := range test.forbidden {
				if strings.Contains(dep, forbidden) {
					t.Errorf("%v imports %s", args, dep)
				}
			}
		}
	}
}

// The frontend packages may import the app, which owns these dependencies.
// Direct imports would bring command handling and skill writes back into a UI.
func TestAdaptersDoNotOwnServices(t *testing.T) {
	for _, dir := range []string{"web", "tui", "cli"} {
		files, err := filepath.Glob(filepath.Join("..", dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				switch strings.Trim(imp.Path.Value, "\"") {
				case "axoncode/skill", "axoncode/tui", "axoncode/web":
					t.Errorf("%s directly imports %s", name, imp.Path.Value)
				}
			}
		}
	}
}
