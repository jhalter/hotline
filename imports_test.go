package hotline

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestProtocolImports keeps the hotline package light, so programs that import it pull in only
// the standard library: non-test files may import nothing else.
func TestProtocolImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range f.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			first, _, _ := strings.Cut(path, "/")
			stdlib := !strings.Contains(first, ".")
			if !stdlib {
				t.Errorf("%s imports %q; the hotline package may import only the standard library", name, path)
			}
		}
	}
	if len(files) == 0 {
		wd, _ := os.Getwd()
		t.Fatalf("no Go files found in %s", wd)
	}
}
