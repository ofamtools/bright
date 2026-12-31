package archtest

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

//go:embed ui_key_debt.json
var uiKeyDebtJSON []byte

const uiKeyDebtFile = "ui_key_debt.json"

var uiKeyScanRoots = []string{
	"internal/page",
	"internal/app",
	"internal/domain",
	"internal/render",
}

// uiKeyExemptFiles lists explicit key-inventory / key-formatting tables where raw key tokens are domain data.
var uiKeyExemptFiles = map[string]bool{
	"internal/page/sandbox/audit/audit.go":       true,
	"internal/page/sandbox/basekeys/basekeys.go": true,
	"internal/page/sandbox/keyboxes/cards.go":    true,
	"internal/page/sandbox/keyfmt/keyfmt.go":     true,
}

var (
	reCaretR     = regexp.MustCompile(`(?:^|[\s(·/\[])\^r(?:$|[\s)·/\]])`)
	reCtrlKey    = regexp.MustCompile(`\bctrl\+[a-z]\b`)
	reAltKey     = regexp.MustCompile(`\balt\+[a-z]\b`)
	reGChord     = regexp.MustCompile(`(?:^|[\s(·/\[])g [A-Z;,.](?:$|[\s)·/\]])`)
	reDotKeyVerb = regexp.MustCompile(`·\s+(?:g [a-zA-Z0-9;,.]|z [a-zA-Z]|(?:enter|esc|tab|backtab|space|bksp|backspace|del|delete|pgup|pgdn|↑/↓|↑↓|←/→|h/l|j/k|gg/G|</>|[a-zA-Z/?\[\]<>:;,.\-+=_!])(?:/(?:enter|esc|tab|space|ctrl\+[a-z]|alt\+[a-z]|[a-zA-Z0-9/?\[\]<>:;,.\-+=_↑↓←→]+))*)\s+[a-z]{2,}`)
	reBareKeyTok = regexp.MustCompile(`^(?:ctrl\+[a-z]|alt\+[a-z]|g [A-Z;,.])$`)
)

type uiKeyHit struct {
	File  string
	Line  int
	Rule  string
	Value string
}

func matchUIKeyHint(val string) (string, bool) {
	switch {
	case reCaretR.MatchString(val):
		return "caret-r", true
	case reCtrlKey.MatchString(val):
		return "ctrl+key", true
	case reAltKey.MatchString(val):
		return "alt+key", true
	case reGChord.MatchString(val):
		return "g-chord", true
	case reDotKeyVerb.MatchString(val):
		return "dot-key-verb", true
	default:
		return "", false
	}
}

func scanUIKeyHints(root string) ([]uiKeyHit, error) {
	var hits []uiKeyHit
	for _, dir := range uiKeyScanRoots {
		base := filepath.Join(root, filepath.FromSlash(dir))
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if uiKeyExemptFiles[rel] {
				return nil
			}
			fileHits, err := scanUIKeyHintsInFile(path, rel)
			if err != nil {
				return err
			}
			hits = append(hits, fileHits...)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(hits, func(a, b uiKeyHit) int {
		if a.File != b.File {
			return strings.Compare(a.File, b.File)
		}
		return a.Line - b.Line
	})
	return hits, nil
}

func scanUIKeyHintsInFile(absPath, rel string) ([]uiKeyHit, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, absPath, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	var hits []uiKeyHit
	var stack []ast.Node

	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			return false
		}
		stack = append(stack, n)

		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		val, err := strconv.Unquote(lit.Value)
		if err != nil || val == "" {
			return true
		}
		if skipUIKeyLiteral(lit, val, stack) {
			return true
		}
		if rule, matched := matchUIKeyHint(val); matched {
			hits = append(hits, uiKeyHit{
				File:  rel,
				Line:  fset.Position(lit.Pos()).Line,
				Rule:  rule,
				Value: val,
			})
		}
		return true
	})
	return hits, nil
}

func skipUIKeyLiteral(lit *ast.BasicLit, val string, stack []ast.Node) bool {
	isBare := reBareKeyTok.MatchString(val)
	for i := len(stack) - 2; i >= 0; i-- {
		switch p := stack[i].(type) {
		case *ast.ImportSpec:
			return true
		case *ast.Field:
			if p.Tag == lit {
				return true
			}
		case *ast.CaseClause:
			// Exclude expressions in the `case ...:` list (not the body).
			child := stack[i+1]
			if expr, ok := child.(ast.Expr); ok && slices.Contains(p.List, expr) {
				return true
			}
		case *ast.CompositeLit:
			if isKeyStructType(p.Type) {
				return true
			}
		case *ast.BinaryExpr:
			if isBare && (p.Op == token.EQL || p.Op == token.NEQ) {
				return true
			}
		case *ast.CallExpr:
			if isKeyOrRegexCall(p.Fun) {
				return true
			}
			if isBare && isKeyNameContainsCall(p) {
				return true
			}
		case *ast.FuncDecl:
			if funcReturnsKeys(p.Type) {
				return true
			}
		case *ast.RangeStmt:
			if i+1 < len(stack) && stack[i+1] == p.X && rangeBuildsPageKeys(p.Body) {
				return true
			}
		case *ast.ValueSpec:
			// Exclude canonical default key constants (e.g. DefaultMuxLeader = "ctrl+a").
			if isBare && i > 0 {
				if gd, ok := stack[i-1].(*ast.GenDecl); ok && gd.Tok == token.CONST {
					return true
				}
			}
		}
	}
	return false
}

func funcReturnsKeys(ft *ast.FuncType) bool {
	if ft == nil || ft.Results == nil {
		return false
	}
	for _, field := range ft.Results.List {
		if arr, ok := field.Type.(*ast.ArrayType); ok && isKeyStructType(arr.Elt) {
			return true
		}
	}
	return false
}

func rangeBuildsPageKeys(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		if cl, ok := n.(*ast.CompositeLit); ok && isKeyStructType(cl.Type) {
			found = true
			return false
		}
		return true
	})
	return found
}

func isKeyNameContainsCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Contains" || len(call.Args) != 2 {
		return false
	}
	if argSel, ok := call.Args[1].(*ast.SelectorExpr); ok && argSel.Sel.Name == "Name" {
		return true
	}
	return false
}

func isKeyStructType(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name == "Key" || t.Name == "Binding"
	case *ast.SelectorExpr:
		if pkg, ok := t.X.(*ast.Ident); ok {
			if (pkg.Name == "page" || pkg.Name == "keymap" || pkg.Name == "okey") && (t.Sel.Name == "Key" || t.Sel.Name == "Binding") {
				return true
			}
		}
	case *ast.ArrayType:
		return isKeyStructType(t.Elt)
	}
	return false
}

func isKeyOrRegexCall(fun ast.Expr) bool {
	name := ""
	switch f := fun.(type) {
	case *ast.Ident:
		name = f.Name
	case *ast.SelectorExpr:
		name = f.Sel.Name
	}
	switch name {
	case "Compile", "MustCompile", "ParseKey", "ParseKeySequence":
		return true
	}
	return false
}

func loadUIKeyDebt(raw []byte) (map[string]int, error) {
	out := map[string]int{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// TestNoNewHardcodedUIKeyHints enforces a strict shrinking ratchet on hardcoded
// UI keybinding hint strings across internal/{page,app,domain,render}.
// New hints fail immediately; lowered counts prompt tightening ui_key_debt.json.
func TestNoNewHardcodedUIKeyHints(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	hits, err := scanUIKeyHints(root)
	if err != nil {
		t.Fatalf("scan UI key hints: %v", err)
	}

	counts := map[string]int{}
	byFile := map[string][]uiKeyHit{}
	for _, h := range hits {
		counts[h.File]++
		byFile[h.File] = append(byFile[h.File], h)
	}

	if os.Getenv("MABUCHII_UPDATE_UI_KEY_DEBT") == "1" {
		raw, err := json.MarshalIndent(counts, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(uiKeyDebtFile, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %d files (%d total hits) to %s", len(counts), len(hits), uiKeyDebtFile)
		return
	}

	debt, err := loadUIKeyDebt(uiKeyDebtJSON)
	if err != nil {
		t.Fatalf("read %s: %v", uiKeyDebtFile, err)
	}

	files := make([]string, 0, len(counts)+len(debt))
	seen := map[string]bool{}
	for f := range counts {
		seen[f] = true
		files = append(files, f)
	}
	for f := range debt {
		if !seen[f] {
			files = append(files, f)
		}
	}
	slices.Sort(files)

	for _, f := range files {
		got := counts[f]
		capN, listed := debt[f]
		if got > capN {
			var lines []string
			for _, h := range byFile[f] {
				lines = append(lines, fmt.Sprintf("  %s:%d [%s] %q", h.File, h.Line, h.Rule, h.Value))
			}
			if !listed {
				t.Errorf("NEW hardcoded UI key hints in %s (%d found; use page.KeyFor / page.FormatKeyHint instead):\n%s",
					f, got, strings.Join(lines, "\n"))
			} else {
				t.Errorf("hardcoded UI key hints grew in %s: got %d, ceiling %d (use page.KeyFor / page.FormatKeyHint instead):\n%s",
					f, got, capN, strings.Join(lines, "\n"))
			}
		} else if listed && got < capN {
			t.Errorf("ui_key_debt.json ceiling for %s can be lowered from %d to %d — tighten internal/archtest/ui_key_debt.json",
				f, capN, got)
		}
	}
}
