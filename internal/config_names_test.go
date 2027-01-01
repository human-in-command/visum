package internal_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

var configReaders = []string{"Opt", "Value", "Bool", "Int", "Section", "HasSection", "Set", "Delete",
	"confIntValue", "confFloatValue", "intINIOpt", "confValue", "configuredArgv", "splitRouterCommand"}

func TestNoReaderAsksForAFormerConfigName(t *testing.T) {
	former := map[string]bool{}
	for _, s := range core.SectionRenames {
		former[s.Old] = true
	}
	for _, k := range core.KeyRenames {
		former[k.Old] = true
	}
	var sections []string
	for _, s := range core.SectionRenames {
		sections = append(sections, s.Old)
	}
	written := regexp.MustCompile(`\[(` + strings.Join(sections, "|") + `)[\].]|^(espace|compte)\.`)

	for _, root := range []string{".", "../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
				strings.HasSuffix(path, "config_rename.go") {
				return err
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if text, _ := strconv.Unquote(lit.Value); written.MatchString(text) {
						t.Errorf("%s: former section name in %s", fset.Position(lit.Pos()), lit.Value)
					}
				}
				for _, lit := range configNameArguments(n) {
					if text, _ := strconv.Unquote(lit.Value); former[text] {
						t.Errorf("%s: former configuration name %s is still asked for", fset.Position(lit.Pos()), lit.Value)
					}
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

func configNameArguments(n ast.Node) []*ast.BasicLit {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return nil
	}
	name := ""
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		name = fn.Name
	case *ast.SelectorExpr:
		name = fn.Sel.Name
	}
	if !slices.Contains(configReaders, name) || (name == "Value" && len(call.Args) != 2) ||
		(name == "Set" && len(call.Args) != 3) {
		return nil
	}
	var out []*ast.BasicLit
	for i, arg := range call.Args {
		if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING && (name != "Set" || i != 2) {
			out = append(out, lit)
		}
	}
	return out
}
