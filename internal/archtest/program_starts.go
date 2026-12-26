package archtest

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

//go:embed program_starts.json
var programStartsJSON []byte

// ReviewedStarts are the starts of programs that need no gate, each with the reason. Programs
// are named in the code, like git; Functions start what somebody else names.
type ReviewedStarts struct {
	Programs  map[string]string `json:"programs"`
	Functions map[string]string `json:"functions"`
}

// KnownStarts reads the reviewed list.
func KnownStarts() (ReviewedStarts, error) {
	var out ReviewedStarts
	return out, json.Unmarshal(programStartsJSON, &out)
}

// CheckProgramStarts finds every place in the code that starts a program without asking first
// whether it is off limits, and every place that makes panes without giving them that gate. An
// entry of the reviewed list that nothing uses is a finding too.
func CheckProgramStarts(root string, known ReviewedStarts) ([]string, error) {
	var found []string
	used := map[string]bool{}
	files := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		packages := importNames(file)
		for _, decl := range file.Decls {
			where := filepath.ToSlash(rel)
			if fn, ok := decl.(*ast.FuncDecl); ok {
				where += " " + fn.Name.Name
			}
			found = append(found, startsIn(decl, where, packages, known, used)...)
		}
		return nil
	})
	for _, list := range []map[string]string{known.Programs, known.Functions} {
		for name, reason := range list {
			if !used[name] {
				found = append(found, name+": is in program_starts.json, but nothing starts it any more")
			} else if strings.TrimSpace(reason) == "" {
				found = append(found, name+": has no reason in program_starts.json")
			}
		}
	}
	slices.Sort(found)
	return found, err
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

func startsIn(decl ast.Decl, where string, packages map[string]string, known ReviewedStarts, used map[string]bool) []string {
	var found []string
	gate, makesPanes, guardsPanes := token.Pos(0), false, false
	ast.Inspect(decl, func(n ast.Node) bool {
		call, isCall := n.(*ast.CallExpr)
		if !isCall {
			if lit, ok := n.(*ast.CompositeLit); ok && selected(lit.Type, packages) == "os/exec.Cmd" {
				found = append(found, where+": makes an exec.Cmd by hand; use exec.Command, so that it can be checked")
			}
			return true
		}
		if name := calledName(call); name == "mayStart" || name == "MayStart" {
			gate = max(gate, call.Pos())
		}
		program := 0
		switch selected(call.Fun, packages) {
		case "bright/internal/mux.New":
			makesPanes = true
			return true
		case "bright/internal/dispatch.New":
			guardsPanes = true
			return true
		case "os/exec.CommandContext":
			program = 1
		case "os/exec.Command", "os.StartProcess", "syscall.Exec", "syscall.ForkExec", "syscall.StartProcess", "golang.org/x/sys/unix.Exec":
		default:
			return true
		}
		if gate != 0 && gate < call.Pos() {
			return true
		}
		if name, ok := constant(call.Args, program); ok && known.Programs[name] != "" {
			used[name] = true
			return true
		} else if _, listed := known.Functions[where]; listed {
			used[where] = true
			return true
		} else if ok {
			found = append(found, fmt.Sprintf("%s: starts %s without asking whether it is off limits", where, name))
			return true
		}
		found = append(found, where+": starts a program without asking whether it is off limits")
		return true
	})
	if _, ok := known.Functions[where]; ok && makesPanes {
		used[where] = true
	} else if makesPanes && !guardsPanes {
		found = append(found, where+": makes panes but no dispatcher, which gives them the list of what is off limits")
	}
	return found
}

// selected is the full name of package.Name, or "".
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

func calledName(call *ast.CallExpr) string {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		return fn.Sel.Name
	}
	return ""
}

func constant(args []ast.Expr, at int) (string, bool) {
	if at >= len(args) {
		return "", false
	}
	lit, ok := args[at].(*ast.BasicLit)
	if !ok {
		return "", false
	}
	name, err := strconv.Unquote(lit.Value)
	return name, err == nil
}
