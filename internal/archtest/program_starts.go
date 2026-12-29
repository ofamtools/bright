package archtest

import (
	_ "embed"
	"go/ast"
	"strconv"
	"strings"

	oarch "ofam.dev/o-archtest"
)

//go:embed program_starts.json
var programStartsJSON []byte

// ReviewedStarts are the starts of programs that need no gate, each with the reason.
type ReviewedStarts = oarch.ReviewedStarts

// KnownStarts reads the reviewed list.
func KnownStarts() (ReviewedStarts, error) {
	return oarch.LoadReviewedStarts(programStartsJSON)
}

// CheckProgramStarts finds every place in Bright that starts a program without asking first
// whether it is off limits, and every place that makes panes without giving them that gate.
func CheckProgramStarts(root string, known ReviewedStarts) ([]string, error) {
	return oarch.CheckProgramStarts(root, known, oarch.ProgramStartsOptions{
		GateNames:    []string{"mayStart", "MayStart"},
		GuardedPairs: [][2]string{{"ofam.dev/mabuchii/internal/mux.New", "ofam.dev/mabuchii/internal/dispatch.New"}},
		ConfigFile:   "program_starts.json",
	})
}

func importNames(file *ast.File) map[string]string {
	out := map[string]string{}
	for _, imp := range file.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		name := path[strings.LastIndex(path, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		out[name] = path
	}
	return out
}

func selected(expr ast.Expr, packages map[string]string) string {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || packages[pkg.Name] == "" {
		return ""
	}
	return packages[pkg.Name] + "." + sel.Sel.Name
}
