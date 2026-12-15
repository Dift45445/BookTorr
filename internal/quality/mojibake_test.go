package quality

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// TestNoMojibakeLiterals scans every Go string literal in the repository and
// flags double-encoded Cyrillic (UTF-8 source text that was previously read as
// CP1251, e.g. "РЅРµС‚" instead of "нет"). Russian literals are expected to be
// written as \uXXXX escapes or as plain valid UTF-8.
func TestNoMojibakeLiterals(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", "dist", ".cache":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		checked++
		rel, _ := filepath.Rel(root, path)
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, unquoteErr := strconv.Unquote(lit.Value)
			if unquoteErr != nil {
				return true
			}
			if decoded, ok := decodeCP1251Mojibake(s); ok {
				t.Errorf("%s:%s: double-encoded literal %q decodes to %q",
					rel, fset.Position(lit.Pos()), s, decoded)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("scan Go sources: %v", err)
	}
	if checked == 0 {
		t.Fatal("scanned no Go files: repository root detection failed")
	}
	t.Logf("scanned %d Go files", checked)
}

// decodeCP1251Mojibake reports whether s is UTF-8 text that was mistakenly
// decoded as CP1251. Round-tripping is required: normal Russian text does not
// produce valid UTF-8 when encoded to CP1251.
func decodeCP1251Mojibake(s string) (string, bool) {
	encoded, err := charmap.Windows1251.NewEncoder().Bytes([]byte(s))
	if err != nil || !utf8.Valid(encoded) {
		return "", false
	}
	decoded := string(encoded)
	if decoded == s {
		return "", false
	}
	cyrillic := 0
	for _, r := range decoded {
		if r >= 0x0400 && r <= 0x04FF {
			cyrillic++
		}
	}
	if cyrillic < 2 {
		return "", false
	}
	return decoded, true
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test source file")
	}
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("go.mod not found above %s", filepath.Dir(file))
		}
		dir = parent
	}
}
