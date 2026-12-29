package archtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/page"
)

const (
	ratchetsFile = "ratchets.json"
	tightenEnv   = "BRIGHT_TIGHTEN_RATCHETS"
)

// ratchets are the numbers that may only fall. Lines are counted without test files, and
// packages are named by their folder.
type ratchets struct {
	Note            string                    `json:"note"`
	GodFiles        map[string]int            `json:"godFiles"`
	SnapshotMethods int                       `json:"snapshotMethods"`
	TestingBranches map[string]int            `json:"testingBranches"`
	ProgramStarts   int                       `json:"programStarts"`
	SeedFiles       int                       `json:"seedFiles"`
	SeedLines       int                       `json:"seedLines"`
	Calls           map[string]map[string]int `json:"calls"`
	Headroom        packageHeadroom           `json:"headroom"`
	Packages        map[string]int            `json:"packages"`
}

// packageHeadroom is how far a package may grow above its number, while branches that began at
// the same commit come together.
type packageHeadroom struct {
	Why        string         `json:"why"`
	Default    int            `json:"default"`
	NewPackage int            `json:"newPackage"` // the most lines of a package that is not listed
	Packages   map[string]int `json:"packages"`
}

func (h packageHeadroom) of(pkg string) int {
	if n, ok := h.Packages[pkg]; ok {
		return n
	}
	return h.Default
}

func readRatchets(t *testing.T) ratchets {
	t.Helper()
	var out ratchets
	readStrict(t, ratchetsFile, &out)
	return out
}

func readStrict(t *testing.T, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// eachSource calls do for every Go file below cmd and internal of root that is no test.
func eachSource(root string, do func(rel string, src []byte) error) error {
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(file string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if name := d.Name(); strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, file)
			if err != nil {
				return err
			}
			return do(filepath.ToSlash(rel), src)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func lineCount(src []byte) int {
	n := bytes.Count(src, []byte("\n"))
	if len(src) > 0 && src[len(src)-1] != '\n' {
		n++
	}
	return n
}

// uses counts how often a file names each selector, called or handed on as a value. A selector
// is a method such as DrawText, or a function with its package such as testing.Testing.
func uses(src []byte, selectors ...string) (map[string]int, error) {
	out := map[string]int{}
	if !slices.ContainsFunc(selectors, func(s string) bool { return bytes.Contains(src, []byte(s[strings.LastIndex(s, ".")+1:])) }) {
		return out, nil
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	packages := importNames(file)
	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			for _, name := range []string{sel.Sel.Name, selected(sel, packages)} {
				if slices.Contains(selectors, name) {
					out[name]++
				}
			}
		}
		return true
	})
	return out, nil
}

// measureRatchets counts root now, for the files and scopes that listed names.
func measureRatchets(root string, listed ratchets) (ratchets, error) {
	now := ratchets{
		GodFiles: map[string]int{}, TestingBranches: map[string]int{}, Packages: map[string]int{},
		Calls:           map[string]map[string]int{},
		SnapshotMethods: reflect.TypeFor[page.Snapshot]().NumMethod(),
	}
	for scope := range listed.Calls {
		now.Calls[scope] = map[string]int{}
	}
	err := eachSource(root, func(rel string, src []byte) error {
		lines := lineCount(src)
		now.Packages[path.Dir(rel)] += lines
		if _, ok := listed.GodFiles[rel]; ok {
			now.GodFiles[rel] = lines
		}
		if path.Dir(rel) == "internal/store" && strings.HasPrefix(path.Base(rel), "seed") {
			now.SeedFiles++
			now.SeedLines += lines
		}
		found, err := uses(src, "testing.Testing", "DrawText", "AddHit")
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		if n := found["testing.Testing"]; n > 0 {
			now.TestingBranches[rel] = n
		}
		for scope, calls := range now.Calls {
			if strings.HasPrefix(rel, scope+"/") {
				calls["DrawText"] += found["DrawText"]
				calls["AddHit"] += found["AddHit"]
			}
		}
		return nil
	})
	if err != nil {
		return now, err
	}
	starts, err := KnownStarts()
	now.ProgramStarts = len(starts.Programs) + len(starts.Functions)
	return now, err
}

// compare lists what is above its number, and what is under it and could be lowered.
func (r ratchets) compare(now ratchets) (over, under []string) {
	check := func(what string, got, most int) {
		if got > most {
			over = append(over, fmt.Sprintf("%s: %d, at most %d", what, got, most))
		} else if got < most {
			under = append(under, fmt.Sprintf("%s: %d, was %d", what, got, most))
		}
	}
	checkAll := func(what string, got, most map[string]int) {
		names := map[string]int{}
		maps.Copy(names, most)
		maps.Copy(names, got)
		for name := range names {
			check(what+name, got[name], most[name])
		}
	}
	checkAll("lines of ", now.GodFiles, r.GodFiles)
	checkAll("testing.Testing in ", now.TestingBranches, r.TestingBranches)
	for scope, most := range r.Calls {
		checkAll("uses in "+scope+" of ", now.Calls[scope], most)
	}
	check("methods of page.Snapshot", now.SnapshotMethods, r.SnapshotMethods)
	check("entries of program_starts.json", now.ProgramStarts, r.ProgramStarts)
	check("files internal/store/seed*.go", now.SeedFiles, r.SeedFiles)
	check("lines of internal/store/seed*.go", now.SeedLines, r.SeedLines)

	for pkg, got := range now.Packages {
		most, listed := r.Packages[pkg]
		if !listed {
			if got > r.Headroom.NewPackage {
				over = append(over, fmt.Sprintf("lines of the new package %s: %d, at most %d", pkg, got, r.Headroom.NewPackage))
			}
		} else if got > most {
			if room := r.Headroom.of(pkg); got > most+room {
				over = append(over, fmt.Sprintf("lines of the package %s: %d, at most %d and %d of headroom", pkg, got, most, room))
			}
		}
	}
	for pkg, most := range r.Packages {
		if got := now.Packages[pkg]; got < most {
			under = append(under, fmt.Sprintf("lines of the package %s: %d, was %d", pkg, got, most))
		}
	}
	slices.Sort(over)
	slices.Sort(under)
	return over, under
}

// lowered is r with every number that is smaller now. No number rises, and what is gone goes out.
func (r ratchets) lowered(now ratchets) ratchets {
	lower := func(was, now map[string]int) map[string]int {
		out := map[string]int{}
		for name, n := range was {
			if got, ok := now[name]; ok {
				out[name] = min(n, got)
			}
		}
		return out
	}
	r.GodFiles = lower(r.GodFiles, now.GodFiles)
	r.TestingBranches = lower(r.TestingBranches, now.TestingBranches)
	r.Packages = lower(r.Packages, now.Packages)
	calls := map[string]map[string]int{}
	for scope, was := range r.Calls {
		calls[scope] = lower(was, now.Calls[scope])
	}
	r.Calls = calls
	r.SnapshotMethods = min(r.SnapshotMethods, now.SnapshotMethods)
	r.ProgramStarts = min(r.ProgramStarts, now.ProgramStarts)
	r.SeedFiles = min(r.SeedFiles, now.SeedFiles)
	r.SeedLines = min(r.SeedLines, now.SeedLines)
	return r
}

// Lines, methods, draw calls and seeds may shrink but not grow. A smaller number is only
// reported, so that branches which begin at the same commit do not fail each other. With
// BRIGHT_TIGHTEN_RATCHETS=1 the test writes the smaller numbers into ratchets.json.
func TestRatchets(t *testing.T) {
	listed := readRatchets(t)
	now, err := measureRatchets(filepath.Join("..", ".."), listed)
	if err != nil {
		t.Fatal(err)
	}
	over, under := listed.compare(now)
	for _, msg := range over {
		t.Errorf("%s. These numbers only go down; see %s", msg, ratchetsFile)
	}
	if len(under) == 0 {
		return
	}
	if os.Getenv(tightenEnv) == "" {
		t.Logf("%s=1 lowers these numbers:\n%s", tightenEnv, strings.Join(under, "\n"))
		return
	}
	raw, err := json.MarshalIndent(listed.lowered(now), "", "  ")
	if err == nil {
		err = os.WriteFile(ratchetsFile, append(raw, '\n'), 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestRatchetsOnlyGoDown(t *testing.T) {
	listed := ratchets{
		GodFiles: map[string]int{"internal/big/big.go": 3}, SnapshotMethods: 1000, ProgramStarts: 1000,
		Calls:    map[string]map[string]int{"internal/page": {"DrawText": 1, "AddHit": 0}},
		Packages: map[string]int{"internal/big": 3, "internal/page/one": 1, "internal/gone": 9},
		Headroom: packageHeadroom{Default: 5, NewPackage: 2, Packages: map[string]int{"internal/big": 0}},
	}
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cmd/tool/main.go":            "package main\n",
		"internal/big/big.go":         "package big\n\n\n\n",
		"internal/page/one/one.go":    "package one\n\nfunc draw(s screen) { s.DrawText(); f := s.DrawText; f() }\n",
		"internal/fresh/fresh.go":     "package fresh\n\nimport \"testing\"\n\nvar _ = testing.Testing()\n",
		"internal/store/seed_more.go": "package store\n",
	})
	now, err := measureRatchets(root, listed)
	if err != nil {
		t.Fatal(err)
	}
	over, _ := listed.compare(now)
	want := []string{
		"files internal/store/seed*.go: 1, at most 0",
		"lines of internal/big/big.go: 4, at most 3",
		"lines of internal/store/seed*.go: 1, at most 0",
		"lines of the new package internal/fresh: 5, at most 2",
		"lines of the package internal/big: 4, at most 3 and 0 of headroom",
		"testing.Testing in internal/fresh/fresh.go: 1, at most 0",
		"uses in internal/page of DrawText: 2, at most 1",
	}
	if !slices.Equal(over, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(over, "\n"), strings.Join(want, "\n"))
	}
	low := listed.lowered(now)
	if low.GodFiles["internal/big/big.go"] != 3 || low.Packages["internal/page/one"] != 1 || low.SnapshotMethods == 1000 {
		t.Errorf("lowering raised a number or left one: %+v", low)
	}
	if _, there := low.Packages["internal/gone"]; there {
		t.Error("a package that is gone keeps its number")
	}
}
