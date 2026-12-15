package torrent

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

func TestParseAudioGroupFallbackTitle(t *testing.T) {
	title, _ := parseAudioGroup("", "", nil)
	if title != "Аудиокнига" {
		t.Fatalf("fallback title = %q, want Аудиокнига", title)
	}
}

func TestManagerStringsNotMojibake(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "manager.go", nil, 0)
	if err != nil {
		t.Fatalf("parse manager.go: %v", err)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		encoded, err := charmap.Windows1251.NewEncoder().Bytes([]byte(s))
		if err != nil || !utf8.Valid(encoded) {
			return true
		}
		decoded := string(encoded)
		if decoded != s && strings.ContainsFunc(decoded, func(r rune) bool {
			return r >= 0x0400 && r <= 0x04FF
		}) {
			t.Errorf("mojibake at %s: %q decodes to %q",
				fset.Position(lit.Pos()), s, decoded)
		}
		return true
	})
}
