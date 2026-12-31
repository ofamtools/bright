package archtest

import (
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

const perfDebtFile = "perf_debt.json"

var reInstrPropsJSON = regexp.MustCompile(`(?i)\binstr\s*\(\s*props_json`)

type perfDebt struct {
	RegexCompileInFuncs      map[string]int `json:"regexCompileInFuncs"`
	HotPathIOOrJSONInDraw    map[string]int `json:"hotPathIOOrJSONInDraw"`
	DeclarativeMissingStamp  map[string]int `json:"declarativeMissingStamp"`
	UnindexedJSONScanSQL     map[string]int `json:"unindexedJSONScanSQL"`
	UnboundedTurnScansDaemon map[string]int `json:"unboundedTurnScansDaemon"`
}

// TestNoRegexCompileInFunctions bans compiling regular expressions inside function bodies
// across internal/, enforcing a zero-slack ratchet in perf_debt.json for pre-existing sites.
func TestNoRegexCompileInFunctions(t *testing.T) {
	var debt perfDebt
	readStrict(t, perfDebtFile, &debt)
	checkPerfRatchet(t, debt.RegexCompileInFuncs, []string{"internal"},
		findRegexCompileInFuncs,
		"hoist regexp.MustCompile to a package-level var instead of compiling inside a function",
	)
}

// TestNoHotPathIOOrJSONInDraw bans JSON encoding/decoding, filesystem I/O, and subprocesses
// inside Draw(...) or Facts(...) methods under internal/page/ and internal/render/.
func TestNoHotPathIOOrJSONInDraw(t *testing.T) {
	var debt perfDebt
	readStrict(t, perfDebtFile, &debt)
	checkPerfRatchet(t, debt.HotPathIOOrJSONInDraw, []string{"internal/page", "internal/render"},
		findHotPathIOOrJSONInDraw,
		"avoid json.Marshal/Unmarshal, os.Stat/ReadFile, or exec.Command inside Draw/Facts; precompute on state change",
	)
}

// TestDeclarativeHostsMustHaveStamp requires declarative.New(declarative.Spec{...}) calls
// to declare Stamp: so unchanged frames reuse the arranged view tree.
func TestDeclarativeHostsMustHaveStamp(t *testing.T) {
	var debt perfDebt
	readStrict(t, perfDebtFile, &debt)
	checkPerfRatchet(t, debt.DeclarativeMissingStamp, []string{"internal"},
		findDeclarativeMissingStamp,
		"add Stamp: to declarative.Spec so unchanged frames skip re-arranging the view tree",
	)
}

// TestNoUnindexedJSONScanSQL bans full-table instr(props_json, ...) scans in internal/store/.
func TestNoUnindexedJSONScanSQL(t *testing.T) {
	var debt perfDebt
	readStrict(t, perfDebtFile, &debt)
	checkPerfRatchet(t, debt.UnindexedJSONScanSQL, []string{"internal/store"},
		findUnindexedJSONScanSQL,
		"replace instr(props_json, ...) full-table scan with an indexed column or partial json_extract index",
	)
}

// TestNoUnboundedTurnScansInDaemon bans Query{Kind: "turn"} literals without Limit, Filters,
// or Conditions in background daemon, signal, worker, and pipeline packages.
func TestNoUnboundedTurnScansInDaemon(t *testing.T) {
	var debt perfDebt
	readStrict(t, perfDebtFile, &debt)
	checkPerfRatchet(t, debt.UnboundedTurnScansDaemon,
		[]string{"internal/daemon", "internal/signals", "internal/workers", "internal/pipeline"},
		findUnboundedTurnScans,
		"bound turn queries with Limit, Filters, or Conditions instead of scanning all turns",
	)
}

func checkPerfRatchet(
	t *testing.T,
	debt map[string]int,
	roots []string,
	find func(file *ast.File) []token.Pos,
	advice string,
) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Clean(filepath.Join(wd, "..", ".."))

	remaining := make(map[string]int, len(debt))
	for k, v := range debt {
		remaining[k] = v
	}

	type fileResult struct {
		rel   string
		lines []int
	}
	var results []fileResult

	for _, dir := range roots {
		base := filepath.Join(repoRoot, filepath.FromSlash(dir))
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
			rel, err := filepath.Rel(repoRoot, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			sites := find(file)
			var lines []int
			for _, pos := range sites {
				lines = append(lines, fset.Position(pos).Line)
			}
			slices.Sort(lines)
			results = append(results, fileResult{rel: rel, lines: lines})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}

	slices.SortFunc(results, func(a, b fileResult) int {
		return strings.Compare(a.rel, b.rel)
	})

	for _, res := range results {
		limit, listed := remaining[res.rel]
		delete(remaining, res.rel)
		if listed && limit <= 0 {
			t.Errorf("remove nonpositive ceiling for %s in %s", res.rel, perfDebtFile)
			continue
		}
		if len(res.lines) > limit {
			t.Errorf("%s lines %v: found %d, ceiling %d: %s", res.rel, res.lines, len(res.lines), limit, advice)
		} else if len(res.lines) < limit {
			t.Errorf("lower %s in %s from %d to %d", res.rel, perfDebtFile, limit, len(res.lines))
		}
	}

	stale := make([]string, 0, len(remaining))
	for name := range remaining {
		stale = append(stale, name)
	}
	slices.Sort(stale)
	for _, name := range stale {
		t.Errorf("remove missing or zero-hit %s from %s", name, perfDebtFile)
	}
}

// importAliases maps imported package paths to their local identifier in file.
func importAliases(file *ast.File) map[string]string {
	out := make(map[string]string, len(file.Imports))
	for _, imp := range file.Imports {
		pkgPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if imp.Name != nil {
			if imp.Name.Name == "_" || imp.Name.Name == "." {
				continue
			}
			out[pkgPath] = imp.Name.Name
			continue
		}
		if idx := strings.LastIndexByte(pkgPath, '/'); idx >= 0 {
			out[pkgPath] = pkgPath[idx+1:]
		} else {
			out[pkgPath] = pkgPath
		}
	}
	return out
}

func callTarget(call *ast.CallExpr) (pkg, fn string, ok bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", "", false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", "", false
	}
	return id.Name, sel.Sel.Name, true
}

func findRegexCompileInFuncs(file *ast.File) (sites []token.Pos) {
	aliases := importAliases(file)
	rePkg := aliases["regexp"]
	if rePkg == "" {
		return nil
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || (fn.Recv == nil && fn.Name.Name == "init") {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if pkg, name, ok := callTarget(call); ok && pkg == rePkg && (name == "Compile" || name == "MustCompile") {
				sites = append(sites, call.Pos())
			}
			return true
		})
	}
	return sites
}

func findHotPathIOOrJSONInDraw(file *ast.File) (sites []token.Pos) {
	aliases := importAliases(file)
	jsonPkg := aliases["encoding/json"]
	osPkg := aliases["os"]
	execPkg := aliases["os/exec"]
	if jsonPkg == "" && osPkg == "" && execPkg == "" {
		return nil
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || fn.Body == nil {
			continue
		}
		if fn.Name.Name != "Draw" && fn.Name.Name != "Facts" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			pkg, name, ok := callTarget(call)
			if !ok {
				return true
			}
			switch {
			case jsonPkg != "" && pkg == jsonPkg && (name == "Unmarshal" || name == "Marshal" || name == "MarshalIndent"):
				sites = append(sites, call.Pos())
			case osPkg != "" && pkg == osPkg && (name == "Stat" || name == "ReadFile"):
				sites = append(sites, call.Pos())
			case execPkg != "" && pkg == execPkg && (name == "Command" || name == "CommandContext"):
				sites = append(sites, call.Pos())
			}
			return true
		})
	}
	return sites
}

func findDeclarativeMissingStamp(file *ast.File) (sites []token.Pos) {
	aliases := importAliases(file)
	declPkg := aliases["ofam.dev/mabuchii/internal/page/declarative"]
	if declPkg == "" {
		return nil
	}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		pkg, name, ok := callTarget(call)
		if !ok || pkg != declPkg || name != "New" {
			return true
		}
		arg := call.Args[0]
		if u, ok := arg.(*ast.UnaryExpr); ok && u.Op == token.AND {
			arg = u.X
		}
		lit, ok := arg.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if !isSelectorType(lit.Type, declPkg, "Spec") {
			return true
		}
		if !hasKeyField(lit, "Stamp") {
			sites = append(sites, call.Pos())
		}
		return true
	})
	return sites
}

func findUnindexedJSONScanSQL(file *ast.File) (sites []token.Pos) {
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		val, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		if reInstrPropsJSON.MatchString(val) {
			sites = append(sites, lit.Pos())
		}
		return true
	})
	return sites
}

func findUnboundedTurnScans(file *ast.File) (sites []token.Pos) {
	aliases := importAliases(file)
	domPkg := aliases["ofam.dev/mabuchii/internal/domain"]
	if domPkg == "" && file.Name.Name != "domain" {
		return nil
	}
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if !isQueryType(lit.Type, domPkg, file.Name.Name == "domain") {
			return true
		}
		isTurn := false
		bounded := false
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			switch key.Name {
			case "Kind":
				if str, ok := kv.Value.(*ast.BasicLit); ok && str.Kind == token.STRING {
					if v, err := strconv.Unquote(str.Value); err == nil && v == "turn" {
						isTurn = true
					}
				}
			case "Limit", "Filters", "Conditions":
				bounded = true
			}
		}
		if isTurn && !bounded {
			sites = append(sites, lit.Pos())
		}
		return true
	})
	return sites
}

func isSelectorType(expr ast.Expr, pkg, typ string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg && sel.Sel.Name == typ
}

func isQueryType(expr ast.Expr, domPkg string, inDomain bool) bool {
	if domPkg != "" && isSelectorType(expr, domPkg, "Query") {
		return true
	}
	if inDomain {
		id, ok := expr.(*ast.Ident)
		return ok && id.Name == "Query"
	}
	return false
}

func hasKeyField(lit *ast.CompositeLit, field string) bool {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if id, ok := kv.Key.(*ast.Ident); ok && id.Name == field {
			return true
		}
	}
	return false
}
