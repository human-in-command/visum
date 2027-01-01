package internal_test

import (
	"go/ast"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// commentCeilings holds the comment lines each package may carry; a ceiling only goes down.
var commentCeilings = map[string]int{
	".": 1,
	"bridges/gmessages/cmd/visum-gmessages-bridge": 0,
	"bridges/gmessages/internal/bridge":            45,
	"bridges/gmessages/internal/pair":              5,
	"cmd/visum":                                    991,
	"internal":                                     18,
	"internal/connectors":                          79,
	"internal/connectors/bluesky":                  9,
	"internal/connectors/bridge":                   9,
	"internal/connectors/caldav":                   8,
	"internal/connectors/contracttest":             18,
	"internal/connectors/demo":                     7,
	"internal/connectors/gmail":                    36,
	"internal/connectors/gmessages":                35,
	"internal/connectors/imap":                     53,
	"internal/connectors/jmap":                     11,
	"internal/connectors/lark":                     14,
	"internal/connectors/m365":                     207,
	"internal/connectors/mattermost":               9,
	"internal/connectors/notifier":                 15,
	"internal/connectors/router":                   12,
	"internal/connectors/slack":                    9,
	"internal/connectors/smsgateway":               25,
	"internal/connectors/whatsapp":                 21,
	"internal/connectors/wire":                     32,
	"internal/core":                                1844,
	"internal/ipc":                                 31,
	"internal/mcp":                                 19,
	"internal/onnx":                                20,
	"internal/platform":                            45,
	"internal/store":                               1712,
	"tools/alerts_doc":                             4,
	"tools/errors_doc":                             4,
}

var migrationFile = regexp.MustCompile(`^internal/store/migration[^/]*\.go$`)

var generatedHeader = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)

var directivePrefixes = []string{"//go:", "//nolint", "//lint:", "//line "}

func TestCommentLinesCeiling(t *testing.T) {
	root := moduleRoot(t)
	counts := map[string]int{}
	total := 0
	for _, rel := range goFiles(t, root) {
		if hiddenPath(rel) || migrationFile.MatchString(rel) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		file, fset := parseGo(t, root, rel)
		if generatedHeader.Match(data[:fset.Position(file.Package).Offset]) {
			continue
		}
		lines := countedCommentLines(file)
		counts[path.Dir(rel)] += lines
		total += lines
	}
	if total == 0 {
		t.Fatal("no comment line counted: the guard would pass blind")
	}

	packages := map[string]bool{}
	for pkg := range counts {
		packages[pkg] = true
	}
	for pkg := range commentCeilings {
		packages[pkg] = true
	}
	names := make([]string, 0, len(packages))
	for pkg := range packages {
		names = append(names, pkg)
	}
	sort.Strings(names)
	for _, pkg := range names {
		have, allowed := counts[pkg], commentCeilings[pkg]
		switch {
		case have > allowed:
			t.Errorf("%s: %d comment lines, ceiling is %d: drop the comments that only describe the code", pkg, have, allowed)
		case have < allowed:
			t.Errorf("%s: %d comment lines, ceiling is %d: lower the ceiling to %d", pkg, have, allowed, have)
		}
	}
}

func countedCommentLines(file *ast.File) int {
	lines := 0
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if isDirective(comment.Text) {
				continue
			}
			lines += strings.Count(comment.Text, "\n") + 1
		}
	}
	return lines
}

func isDirective(text string) bool {
	for _, prefix := range directivePrefixes {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func hiddenPath(rel string) bool {
	for _, segment := range strings.Split(rel, "/") {
		if strings.HasPrefix(segment, ".") {
			return true
		}
	}
	return false
}
