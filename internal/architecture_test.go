// Architecture guardrails of the Go module (ADR 0002): the layering the migration promises, checked from day
// one with no baseline. These tests walk the module source with go/parser and refuse a file that grows past
// the ceiling, a layer that reaches across another one, a catch-all file name, an untyped map in the core's
// exported surface, or a production file with no header comment saying why it exists.
package internal_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	modulePath    = "github.com/human-in-command/visum"
	maxFileLines  = 600
	coreDir       = "internal/core"
	storeDir      = "internal/store"
	connectorsDir = "internal/connectors"
	onnxDir       = "internal/onnx"
	platformDir   = "internal/platform"
	ipcDir        = "internal/ipc"
	mcpDir        = "internal/mcp"
)

// moduleRoot is the directory holding go.mod, found by walking up from this package.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("working directory: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no go.mod found above %s", dir)
		}
		dir = parent
	}
}

// goFiles lists every Go file of the module, as slash paths relative to the root, sorted.
func goFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(entry.Name(), ".go") {
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk the module: %v", err)
	}
	sort.Strings(files)
	return files
}

// parseGo parses one file of the module, comments included.
func parseGo(t *testing.T, root, rel string) (*ast.File, *token.FileSet) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(rel)), nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	return file, fset
}

func TestArchitectureGuardIsNotBlind(t *testing.T) {
	files := goFiles(t, moduleRoot(t))
	seen := map[string]bool{}
	for _, rel := range files {
		seen[rel] = true
	}
	for _, want := range []string{
		"embed.go",
		coreDir + "/errors.go",
		coreDir + "/ports.go",
		storeDir + "/driver.go",
		connectorsDir + "/doc.go",
		onnxDir + "/embedder.go",
		platformDir + "/protect.go",
		ipcDir + "/doc.go",
		mcpDir + "/server.go",
		"cmd/visum/main.go",
	} {
		if !seen[want] {
			t.Errorf("the walk does not see %s: the guard would pass blind", want)
		}
	}
}

func TestArchitectureFileLengthCeiling(t *testing.T) {
	root := moduleRoot(t)
	checked := 0
	for _, rel := range goFiles(t, root) {
		if strings.HasSuffix(rel, "_test.go") {
			continue
		}
		checked++
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		lines := strings.Count(string(data), "\n")
		if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
			lines++
		}
		if lines > maxFileLines {
			t.Errorf("%s: %d lines, ceiling is %d: split the file", rel, lines, maxFileLines)
		}
	}
	if checked == 0 {
		t.Fatal("no production file checked: the guard would pass blind")
	}
}

func TestArchitectureForbiddenFileNames(t *testing.T) {
	root := moduleRoot(t)
	forbidden := map[string]bool{"utils.go": true, "helpers.go": true, "common.go": true, "misc.go": true}
	for _, rel := range goFiles(t, root) {
		if !strings.HasPrefix(rel, "internal/") && !strings.HasPrefix(rel, "cmd/") {
			continue
		}
		if forbidden[filepath.Base(filepath.FromSlash(rel))] {
			t.Errorf("%s: a catch-all file name; name the file after what it holds", rel)
		}
	}
}

// hasHeader reports whether a comment stands before the package clause. A package clause may be documented in
// a doc.go of its own, so the header of a file is any comment above its package line, attached or not.
func hasHeader(file *ast.File) bool {
	for _, group := range file.Comments {
		if group.End() <= file.Package && strings.TrimSpace(group.Text()) != "" {
			return true
		}
	}
	return false
}

func TestArchitectureFileHeaders(t *testing.T) {
	root := moduleRoot(t)
	for _, rel := range goFiles(t, root) {
		if strings.HasSuffix(rel, "_test.go") {
			continue
		}
		file, _ := parseGo(t, root, rel)
		if !hasHeader(file) {
			t.Errorf("%s: no header comment; a production file says why it exists", rel)
		}
	}
}

// forbiddenImports is the hexagonal rule of each layer: a pattern is an exact import path, or a prefix when it
// ends in "/". The core may import the root package (embed.go) and the pure standard library — nothing else.
// onnx, platform, ipc and mcp are adapters beside the store and the connectors (#758): they may lean on the core,
// never on the store, the connectors, another adapter of the four or the entry point; platform sits under the
// store, so it reaches neither the network nor the database either.
var forbiddenImports = map[string][]string{
	coreDir: {
		modulePath + "/" + storeDir,
		modulePath + "/" + connectorsDir,
		modulePath + "/" + onnxDir,
		modulePath + "/" + platformDir,
		modulePath + "/" + ipcDir,
		modulePath + "/" + mcpDir,
		modulePath + "/cmd/",
		"database/sql",
		"net/http",
		"os", // and os/... below it, os/exec included
		"modernc.org/sqlite",
	},
	storeDir: {
		modulePath + "/" + connectorsDir,
		modulePath + "/" + ipcDir,
		modulePath + "/" + mcpDir,
		modulePath + "/cmd/",
	},
	connectorsDir: {
		modulePath + "/" + storeDir,
		modulePath + "/" + ipcDir,
		modulePath + "/" + mcpDir,
		modulePath + "/cmd/",
		"database/sql",
		"modernc.org/sqlite",
	},
	onnxDir: {
		modulePath + "/" + storeDir,
		modulePath + "/" + connectorsDir,
		modulePath + "/" + ipcDir,
		modulePath + "/" + mcpDir,
		modulePath + "/cmd/",
		"database/sql",
		"modernc.org/sqlite",
	},
	platformDir: {
		modulePath + "/" + storeDir,
		modulePath + "/" + connectorsDir,
		modulePath + "/" + onnxDir,
		modulePath + "/" + ipcDir,
		modulePath + "/" + mcpDir,
		modulePath + "/cmd/",
		"database/sql",
		"net/http",
		"modernc.org/sqlite",
	},
	ipcDir: {
		modulePath + "/" + storeDir,
		modulePath + "/" + connectorsDir,
		modulePath + "/" + onnxDir,
		modulePath + "/" + platformDir,
		modulePath + "/" + mcpDir,
		modulePath + "/cmd/",
		"database/sql",
		"net/http",
		"modernc.org/sqlite",
	},
	mcpDir: {
		modulePath + "/" + storeDir,
		modulePath + "/" + connectorsDir,
		modulePath + "/" + onnxDir,
		modulePath + "/" + platformDir,
		modulePath + "/" + ipcDir,
		modulePath + "/cmd/",
		"database/sql",
		"net/http",
		"modernc.org/sqlite",
	},
}

// isForbidden reports whether imp matches any pattern of the layer.
func isForbidden(imp string, patterns []string) bool {
	for _, pattern := range patterns {
		if strings.HasSuffix(pattern, "/") {
			if strings.HasPrefix(imp, pattern) {
				return true
			}
			continue
		}
		if imp == pattern || strings.HasPrefix(imp, pattern+"/") {
			return true
		}
	}
	return false
}

func TestArchitectureImportRules(t *testing.T) {
	root := moduleRoot(t)
	for _, rel := range goFiles(t, root) {
		var layer string
		for dir := range forbiddenImports {
			if strings.HasPrefix(rel, dir+"/") {
				layer = dir
			}
		}
		if layer == "" {
			continue
		}
		file, fset := parseGo(t, root, rel)
		for _, spec := range file.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("%s: import path %s: %v", rel, spec.Path.Value, err)
			}
			if isForbidden(imp, forbiddenImports[layer]) {
				line := fset.Position(spec.Path.ValuePos).Line
				t.Errorf("%s:%d: %s imports %s, forbidden in %s", rel, line, rel, imp, layer)
			}
		}
	}
}

// isAnyType reports whether an expression is the empty interface, spelled any or interface{}.
func isAnyType(expr ast.Expr) bool {
	if ident, ok := expr.(*ast.Ident); ok {
		return ident.Name == "any"
	}
	if iface, ok := expr.(*ast.InterfaceType); ok {
		return iface.Methods == nil || len(iface.Methods.List) == 0
	}
	return false
}

// hasStringAnyMap reports whether a subtree holds a map with string keys and untyped values.
func hasStringAnyMap(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(node ast.Node) bool {
		if found {
			return false
		}
		if m, ok := node.(*ast.MapType); ok {
			if key, ok := m.Key.(*ast.Ident); ok && key.Name == "string" && isAnyType(m.Value) {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

// allowedRootFiles and allowedRootDirs are the closed allowlist of the repository root (issue #391): only
// what toolchains or GitHub discover automatically, plus the embedded catalogues and the tests of the tools.
// Anything else at the root fails TestRepositoryRootLayout and must move under docs/guides/, docs/reference/,
// AGENT_GUIDES/, deploy/, tools/, tests/ or .github/.
var allowedRootFiles = map[string]bool{
	".dockerignore": true, ".gitignore": true, ".golangci.yml": true,
	"AGENTS.md": true, "CHANGELOG.md": true, "CLAUDE.md": true, "Dockerfile": true,
	"LICENSE": true, "NOTICE": true, "README.md": true,
	"embed.go": true, "go.mod": true, "go.sum": true,
}

var allowedRootDirs = map[string]bool{
	".githooks": true, ".github": true,
	"bridges": true, "cmd": true, "deploy": true,
	"docs": true, "internal": true, "locales": true, "site": true, "skills": true, "tests": true,
	"tools":        true,
	"AGENT_GUIDES": true,
}

// ignoredRootEntries are local, gitignored artifacts that never get published: the walk skips them by name so a
// maintainer machine (or a worktree, where .git is a file) never fails the guard for unpublished state.
var ignoredRootEntries = map[string]bool{
	".git": true, ".worktrees": true, ".claude": true, ".playwright-mcp": true,
	".venv": true, "venv": true, "__pycache__": true, ".mcp.json": true,
	"AGENT.local.md": true, "CLAUDE.local.md": true,
	"build": true, "dist": true, "pieces": true, "visum-demo": true, ".DS_Store": true,
}

// legacyRootNames are the pre-#391 root names, kept spelled out so a regression fails with the name of the move
// that was undone instead of a bare allowlist complaint.
var legacyRootNames = map[string]bool{
	"guides":                     true,
	"plateforme":                 true,
	"recherche-requirements.txt": true,
	"systemd":                    true,
}

const rootLayoutHint = "move it under docs/guides/, docs/reference/, AGENT_GUIDES/, deploy/, tools/, tests/ or .github/"

func TestRepositoryRootLayout(t *testing.T) {
	root := moduleRoot(t)
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read the repository root: %v", err)
	}
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if ignoredRootEntries[name] {
			continue
		}
		checked++
		if legacyRootNames[name] {
			t.Errorf("root entry %q: legacy root name removed by the #391 cleanup: %s", name, rootLayoutHint)
			continue
		}
		if entry.IsDir() {
			if !allowedRootDirs[name] {
				t.Errorf("root directory %q is not in the closed allowlist: %s", name, rootLayoutHint)
			}
			continue
		}
		if !allowedRootFiles[name] {
			t.Errorf("root file %q is not in the closed allowlist: %s", name, rootLayoutHint)
		}
	}
	if checked == 0 {
		t.Fatal("no root entry checked: the guard would pass blind")
	}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md", "README.md"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Errorf("required root file %s is missing: %v", name, err)
		}
	}
}

var markdownLinkPattern = regexp.MustCompile(`\]\(([^)]+)\)`)

// markdownLinkFiles lists the Markdown pages whose relative links must resolve: the root entry points, every page
// under .github/, and every page under docs/.
func markdownLinkFiles(t *testing.T, root string) []string {
	t.Helper()
	files := []string{"AGENTS.md", "CLAUDE.md", "README.md"}
	for _, dir := range []string{".github", "docs"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
				return nil
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			files = append(files, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	sort.Strings(files)
	return files
}

// stripInlineCode drops backtick-delimited spans from one line: a bracketed target inside backticks is an
// example to copy, not a link to follow.
func stripInlineCode(line string) string {
	kept := []byte{}
	for i := 0; i < len(line); {
		if line[i] != '`' {
			kept = append(kept, line[i])
			i++
			continue
		}
		run := 1
		for i+run < len(line) && line[i+run] == '`' {
			run++
		}
		end := -1
		for j := i + run; j < len(line); {
			if line[j] != '`' {
				j++
				continue
			}
			closing := 1
			for j+closing < len(line) && line[j+closing] == '`' {
				closing++
			}
			if closing == run {
				end = j + closing
				break
			}
			j += closing
		}
		if end < 0 {
			break
		}
		i = end
	}
	return string(kept)
}

// markdownLinkPath extracts the file path of one raw link target, reporting false when the target is external,
// a pure anchor, or empty once its anchor and query are dropped.
func markdownLinkPath(raw string) (string, bool) {
	target := strings.TrimSpace(raw)
	if strings.HasPrefix(target, "<") {
		if end := strings.Index(target, ">"); end >= 0 {
			target = target[1:end]
		}
	} else if fields := strings.Fields(target); len(fields) > 0 {
		target = fields[0]
	}
	lower := strings.ToLower(target)
	for _, prefix := range []string{"http://", "https://", "mailto:", "tel:", "data:", "//", "#"} {
		if strings.HasPrefix(lower, prefix) {
			return "", false
		}
	}
	if cut := strings.IndexAny(target, "#?"); cut >= 0 {
		target = target[:cut]
	}
	if target == "" {
		return "", false
	}
	if unescaped, err := url.PathUnescape(target); err == nil {
		target = unescaped
	}
	return target, true
}

func TestInternalMarkdownLinks(t *testing.T) {
	root := moduleRoot(t)
	files := markdownLinkFiles(t, root)
	checked := 0
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("%s: required Markdown page is missing: %v", rel, err)
			continue
		}
		fence := ""
		for n, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if fence != "" {
				if strings.HasPrefix(trimmed, fence) {
					fence = ""
				}
				continue
			}
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				fence = trimmed[:3]
				continue
			}
			for _, match := range markdownLinkPattern.FindAllStringSubmatch(stripInlineCode(line), -1) {
				target, ok := markdownLinkPath(match[1])
				if !ok {
					continue
				}
				checked++
				resolved := filepath.Join(root, filepath.Dir(filepath.FromSlash(rel)), filepath.FromSlash(target))
				if _, err := os.Stat(resolved); err != nil {
					t.Errorf("%s:%d: link %q does not resolve to an existing file", rel, n+1, match[1])
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no internal Markdown link checked: the guard would pass blind")
	}
}

// TestArchitectureCoreExportedSignatures refuses an untyped map in the core's exported surface: the pure core
// speaks in named values, never in a bag whose contents a caller must guess.
func TestArchitectureCoreExportedSignatures(t *testing.T) {
	root := moduleRoot(t)
	for _, rel := range goFiles(t, root) {
		if !strings.HasPrefix(rel, coreDir+"/") || strings.HasSuffix(rel, "_test.go") {
			continue
		}
		file, fset := parseGo(t, root, rel)
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.IsExported() && hasStringAnyMap(fn.Type) {
				line := fset.Position(fn.Name.Pos()).Line
				t.Errorf("%s:%d: exported %s carries an untyped map in its signature", rel, line, fn.Name.Name)
			}
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, specNode := range gd.Specs {
				spec, ok := specNode.(*ast.TypeSpec)
				if !ok || !spec.Name.IsExported() {
					continue
				}
				if hasStringAnyMap(spec.Type) {
					line := fset.Position(spec.Name.Pos()).Line
					t.Errorf("%s:%d: exported %s carries an untyped map in its declaration", rel, line, spec.Name.Name)
				}
			}
		}
	}
}
