package internal_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var bareChannelWrite = regexp.MustCompile(`(?i)\b(UPDATE(\s+OR\s+\w+)?|INSERT(\s+OR\s+\w+)?\s+INTO|REPLACE\s+INTO|DELETE\s+FROM)\s+"?canal\b`)

func TestChannelWritesNameTheStoredTable(t *testing.T) {
	for text, want := range map[string]bool{
		"UPDATE canal SET titre=?": true, "insert or ignore into canal (id)": true, "DELETE FROM \"canal\"": true,
		"UPDATE main.canal SET titre=?": false, "DELETE FROM canal_membre": false,
	} {
		if bareChannelWrite.MatchString(text) != want {
			t.Fatalf("pattern on %q: want %v", text, want)
		}
	}
	files := token.NewFileSet()
	for _, root := range []string{".", "../cmd"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			name := filepath.Base(path)
			if err != nil || entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") ||
				strings.HasPrefix(name, "migration") || strings.HasPrefix(name, "schema") {
				return err
			}
			file, err := parser.ParseFile(files, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(node ast.Node) bool {
				literal, ok := node.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					return true
				}
				if text, err := strconv.Unquote(literal.Value); err == nil && bareChannelWrite.MatchString(text) {
					t.Errorf("%s: a write on `canal` must name `main.canal`, the bare name may be a view",
						files.Position(literal.Pos()))
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
