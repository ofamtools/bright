package archtest

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Contract for task-115b5e89 (AC-1, AC-2, AC-3). Locked in step 2: do not edit.
//
// The gate is driven from outside, by re-running TestStrictEncapsulationBoundaries
// in a child process, so this file compiles before the gate's helpers exist:
//
//	BRIGHT_ARCHTEST_ROOT      directory to check instead of this repository
//	BRIGHT_ARCHTEST_STATEFUL  registered structs, "a.go=One,Two;sub/b.go=Three"
//
// Without BRIGHT_ARCHTEST_ROOT the gate checks ../.. of its working directory
// against StatefulStructs(). Each violation is one t.Errorf line:
//
//	path/from/root.go:LINE [rule] message
//
// Fixtures mark every expected violation with a trailing `// want rule text...`
// comment (`;` separates several). The report must match the marks exactly, so
// fixtures check false positives as well as misses.

type gateFinding struct {
	file string
	line int
	rule string
	msg  string
}

func (f gateFinding) String() string {
	return fmt.Sprintf("%s:%d [%s] %s", f.file, f.line, f.rule, f.msg)
}

var gateLine = regexp.MustCompile(`(\S+\.go):(\d+) \[([a-z_]+)\] (.*)$`)

// runGate re-executes the gate. An empty root selects its default repository mode, from dir.
func runGate(t *testing.T, dir, root, stateful string) (passed bool, found []gateFinding, output string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestStrictEncapsulationBoundaries$", "-test.count=1", "-test.v")
	cmd.Dir = dir
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "BRIGHT_ARCHTEST_") && !strings.HasPrefix(kv, "PWD=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	// Under -race each child would otherwise sleep one second at exit.
	cmd.Env = append(cmd.Env, "GORACE=atexit_sleep_ms=0", "PWD="+dir, "BRIGHT_ARCHTEST_ROOT="+root, "BRIGHT_ARCHTEST_STATEFUL="+stateful)
	raw, err := cmd.CombinedOutput()
	output = string(raw)
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("run gate: %v", err)
	}
	if !strings.Contains(output, "=== RUN   TestStrictEncapsulationBoundaries") {
		t.Fatalf("TestStrictEncapsulationBoundaries did not run:\n%s", output)
	}
	if strings.Contains(output, "--- SKIP") || strings.Contains(output, "panic:") {
		t.Fatalf("the gate must neither skip nor panic:\n%s", output)
	}
	for _, l := range strings.Split(output, "\n") {
		if m := gateLine.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[2])
			found = append(found, gateFinding{m[1], n, m[3], m[4]})
		}
	}
	return err == nil, found, output
}

func packageDir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// marks collects the `// want` comments of a fixture.
func marks(files map[string]string) []gateFinding {
	var out []gateFinding
	for name, src := range files {
		for i, l := range strings.Split(src, "\n") {
			_, want, ok := strings.Cut(l, "// want ")
			if !ok {
				continue
			}
			for _, w := range strings.Split(want, ";") {
				rule, text, _ := strings.Cut(strings.TrimSpace(w), " ")
				out = append(out, gateFinding{name, i + 1, rule, text})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

func matches(want, got gateFinding) bool {
	if want.file != got.file || want.line != got.line || want.rule != got.rule {
		return false
	}
	for _, word := range strings.Fields(want.msg) {
		if !strings.Contains(got.msg, word) {
			return false
		}
	}
	return true
}

// wantExactly requires every mark to be reported and nothing else.
func wantExactly(t *testing.T, want, got []gateFinding, output string) {
	t.Helper()
	bad := false
	for _, w := range want {
		hit := false
		for _, g := range got {
			hit = hit || matches(w, g)
		}
		if !hit {
			bad = true
			t.Errorf("not reported: %s", w)
		}
	}
	for _, g := range got {
		hit := false
		for _, w := range want {
			hit = hit || matches(w, g)
		}
		if !hit {
			bad = true
			t.Errorf("false positive: %s", g)
		}
	}
	if bad {
		t.Logf("gate output:\n%s", output)
	}
}

type gateFixture struct {
	name     string
	stateful string
	files    map[string]string
}

func (fx gateFixture) run(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, fx.files)
	passed, got, output := runGate(t, packageDir(t), root, fx.stateful)
	want := marks(fx.files)
	if len(want) == 0 {
		t.Fatal("fixture marks no violation; use runClean")
	}
	if passed {
		t.Errorf("gate passed a tree with %d violation(s)", len(want))
	}
	wantExactly(t, want, got, output)
}

// canary proves that a clean result comes from checking the fixture, not from ignoring it.
const canary = `package canary

type Bird struct{ alive bool }

func (b *Bird) Sing() bool { return b.alive }

type Miner struct{}

func (m *Miner) Look(b *Bird) bool { return b.alive } // want cross_receiver_field Miner.Look Bird.alive
`

// runClean requires a pass, then adds the canary and requires only the canary to be reported.
func (fx gateFixture) runClean(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, fx.files)
	passed, got, output := runGate(t, packageDir(t), root, fx.stateful)
	if !passed || len(got) != 0 {
		t.Errorf("gate rejected a clean tree:\n%s", output)
	}
	extra := map[string]string{"zz_canary/canary.go": canary}
	writeTree(t, root, extra)
	passed, got, output = runGate(t, packageDir(t), root, fx.stateful)
	if passed {
		t.Error("gate missed the canary, so its clean result proves nothing")
	}
	wantExactly(t, marks(extra), got, output)
}

// --- AC-1: private fields of another receiver type ---

func TestGateReportsCrossReceiverAccess(t *testing.T) {
	const b = `package p

import "sync"

type B struct {
	mu     sync.Mutex
	secret int
	items  []int
	byName map[string]int
}

func (b *B) Secret() int { return b.secret }
`
	for _, fx := range []gateFixture{
		{name: "read", files: map[string]string{"p/b.go": b, "p/a.go": `package p

type A struct{}

func (a *A) ReadB(b *B) int {
	return b.secret // want cross_receiver_field A.ReadB B.secret
}
`}},
		{name: "write", files: map[string]string{"p/b.go": b, "p/a.go": `package p

type A struct{}

func (a *A) WriteB(b *B) {
	b.secret = 1  // want cross_receiver_field A.WriteB B.secret
	b.secret += 2 // want cross_receiver_field A.WriteB B.secret
	b.secret++    // want cross_receiver_field A.WriteB B.secret
}
`}},
		{name: "address", files: map[string]string{"p/b.go": b, "p/a.go": `package p

type A struct{}

func (a *A) PointB(b *B) *int {
	return &b.secret // want cross_receiver_field A.PointB B.secret
}
`}},
		{name: "index, range and call through a field", files: map[string]string{"p/b.go": b, "p/a.go": `package p

type A struct{}

func (a *A) UseB(b *B) {
	b.mu.Lock()          // want cross_receiver_field A.UseB B.mu
	defer b.mu.Unlock()  // want cross_receiver_field A.UseB B.mu
	b.byName["x"] = 1    // want cross_receiver_field A.UseB B.byName
	for range b.items {} // want cross_receiver_field A.UseB B.items
}
`}},
		{name: "closure and goroutine", files: map[string]string{"p/b.go": b, "p/a.go": `package p

type A struct{}

func (a *A) LaterB(b *B) func() {
	go func() {
		b.secret = 1 // want cross_receiver_field A.LaterB B.secret
	}()
	return func() {
		b.secret++ // want cross_receiver_field A.LaterB B.secret
	}
}
`}},
		{name: "reached through own state", files: map[string]string{"p/b.go": b, "p/a.go": `package p

type A struct {
	b    *B
	many []*B
}

func (a *A) Nested() int {
	n := a.b.secret // want cross_receiver_field A.Nested B.secret
	return n + a.many[0].secret // want cross_receiver_field A.Nested B.secret
}
`}},
		{name: "value receivers", files: map[string]string{"p/a.go": `package p

type A struct{}

type V struct{ secret int }

func (v V) Secret() int { return v.secret }

func (a A) ReadV(v V) int {
	return v.secret // want cross_receiver_field A.ReadV V.secret
}
`}},
		{name: "non-struct receiver", files: map[string]string{"p/b.go": b, "p/a.go": `package p

type Hook func()

func (h Hook) Peek(b *B) int {
	return b.secret // want cross_receiver_field Hook.Peek B.secret
}
`}},
		{name: "generic receiver", files: map[string]string{"p/a.go": `package p

type Box[T any] struct{ item T }

func (b *Box[T]) Item() T { return b.item }

type A struct{}

func (a *A) Open(b *Box[int]) int {
	return b.item // want cross_receiver_field A.Open Box.item
}
`}},
	} {
		t.Run(fx.name, fx.run)
	}
}

func TestGateReportsFreeFunctionAccess(t *testing.T) {
	const b = `package p

type B struct{ secret int }

func (b *B) Secret() int { return b.secret }
`
	for _, fx := range []gateFixture{
		{name: "helper", files: map[string]string{"p/b.go": b, "p/a.go": `package p

func mutate(b *B) {
	b.secret = 1 // want free_func_private_field mutate B.secret
	go func() {
		b.secret++ // want free_func_private_field mutate B.secret
	}()
}
`}},
		// Constructing one type gives no right to the fields of another.
		{name: "constructor of another type", files: map[string]string{"p/b.go": b, "p/a.go": `package p

type A struct{ n int }

func (a *A) N() int { return a.n }

func newA(b *B) *A {
	a := &A{}
	a.n = b.secret // want free_func_private_field newA B.secret
	return a
}
`}},
	} {
		t.Run(fx.name, fx.run)
	}
}

func TestGateAcceptsMethodBoundaries(t *testing.T) {
	for _, fx := range []gateFixture{
		{name: "methods only", files: map[string]string{"p/p.go": `package p

type B struct{ secret int }

func (b *B) Secret() int     { return b.secret }
func (b *B) SetSecret(n int) { b.secret = n }

type A struct{ b *B }

func (a *A) Bump() { a.b.SetSecret(a.b.Secret() + 1) }

func helper(b *B) int { return b.Secret() }
`}},
		{name: "own type, other instance", files: map[string]string{"p/p.go": `package p

type A struct {
	x    int
	next *A
}

func (a *A) Same(other *A) bool {
	eq := func() bool { return a.x == other.x }
	return eq() || a.next.x == other.next.x
}

type Box[T any] struct{ item T }

func (b *Box[T]) Swap(o *Box[T]) { b.item, o.item = o.item, b.item }
`}},
		{name: "constructors", files: map[string]string{"p/p.go": `package p

type B struct{ secret int }

func (b *B) Secret() int { return b.secret }

func newB() *B {
	b := &B{}
	b.secret = 1
	return b
}

func openB() (*B, error) {
	b := newB()
	b.secret++
	return b, nil
}

func makeB() B {
	var b B
	b.secret = 2
	return b
}
`}},
		{name: "exported data", files: map[string]string{"p/p.go": `package p

type DTO struct{ Name string }

func (d DTO) Label() string { return d.Name }

type A struct{}

func (a *A) Rename(d *DTO) { d.Name = "x" + d.Name }

func rename(d *DTO) { d.Name = "y" }
`}},
		{name: "passive helper struct", files: map[string]string{"p/p.go": `package p

type target struct{ index, size int }

type A struct{}

func (a *A) Clamp(t target) int { return min(t.index, t.size) }

func last(t target) int { return t.size - 1 }
`}},
		{name: "same names in separate packages", files: map[string]string{
			"one/one.go": `package p

type B struct{ secret int }

func (b *B) Secret() int { return b.secret }
`,
			"two/two.go": `package p

type B struct{ secret int }

type A struct{}

func (a *A) Read(b B) int { return b.secret }
`}},
		{name: "empty tree", files: nil},
	} {
		t.Run(fx.name, fx.runClean)
	}
}

func TestGateFileSelection(t *testing.T) {
	const leak = `package p

type B struct{ secret int }

func (b *B) Secret() int { return b.secret }

type A struct{}

func (a *A) Read(b *B) int { return b.secret }

type Worker struct {
	base
	count int
}
`
	gateFixture{files: map[string]string{
		"p/p.go":              "package p\n",
		"p/leak_test.go":      leak,
		"vendor/v/leak.go":    leak,
		"p/testdata/leak.go":  leak,
		".worktrees/w/lea.go": leak,
		"p/notes.txt":         "not Go",
	}}.runClean(t)

	// Only directories below the root are skipped by name, never the root itself.
	root := filepath.Join(t.TempDir(), ".hidden")
	files := map[string]string{"canary.go": canary}
	writeTree(t, root, files)
	passed, got, output := runGate(t, packageDir(t), root, "")
	if passed {
		t.Error("gate skipped a root whose own name starts with a dot")
	}
	wantExactly(t, marks(files), got, output)
}

func TestGateReportIsOrderedAndStable(t *testing.T) {
	src := func(pkg string) string {
		var sb strings.Builder
		sb.WriteString("package " + pkg + "\n\ntype B struct{ secret int }\n\nfunc (b *B) Secret() int { return b.secret }\n\ntype A struct{}\n\nfunc (a *A) Read(b *B) (n int) {\n")
		for range 100 {
			sb.WriteString("\tn += b.secret // want cross_receiver_field A.Read B.secret\n")
		}
		return sb.String() + "\treturn n\n}\n"
	}
	files := map[string]string{"c/c.go": src("c"), "a/a.go": src("a"), "b/b.go": src("b"), "b/sub/s.go": src("s")}
	root := t.TempDir()
	writeTree(t, root, files)
	_, first, output := runGate(t, packageDir(t), root, "")
	wantExactly(t, marks(files), first, output)
	if !sort.SliceIsSorted(first, func(i, j int) bool {
		if first[i].file != first[j].file {
			return first[i].file < first[j].file
		}
		return first[i].line < first[j].line
	}) {
		t.Error("violations are not ordered by file, then numeric line")
	}
	_, second, _ := runGate(t, packageDir(t), root, "")
	if fmt.Sprint(first) != fmt.Sprint(second) {
		t.Error("two runs over one tree report different results")
	}
}

func TestGateFailsOnUnreadableInput(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"p/broken.go": "package p\n\nfunc {\n"})
	if passed, _, output := runGate(t, packageDir(t), root, ""); passed || !strings.Contains(output, "broken.go") {
		t.Errorf("a syntax error must fail the gate and name the file:\n%s", output)
	}
	missing := filepath.Join(root, "does-not-exist")
	if passed, _, output := runGate(t, packageDir(t), missing, ""); passed {
		t.Errorf("a missing root must fail the gate:\n%s", output)
	}
	if passed, _, output := runGate(t, packageDir(t), t.TempDir(), "gone.go=Svc"); passed || !strings.Contains(output, "gone.go") {
		t.Errorf("a missing registered file must fail the gate and be named:\n%s", output)
	}
}

// --- AC-2: embedding, exported fields and the registry ---

func TestGateReportsEmbeddingOnStatefulStructs(t *testing.T) {
	for _, fx := range []gateFixture{
		{name: "mutex", files: map[string]string{"p/p.go": `package p

import "sync"

type Worker struct {
	sync.Mutex // want struct_embedding Worker sync.Mutex
	count int
}
`}},
		{name: "base state", files: map[string]string{"p/p.go": `package p

type baseState struct{ n int }

type Worker struct {
	baseState // want struct_embedding Worker baseState
	count int
}
`}},
		{name: "pointer receiver in another file", files: map[string]string{
			"p/svc.go": `package p

type Helper struct{ Name string }

type Svc struct {
	*Helper // want struct_embedding Svc Helper
}
`,
			"p/run.go": `package p

func (s *Svc) Run() {}
`}},
		{name: "generic pointer receiver", files: map[string]string{"p/p.go": `package p

type Helper struct{ Name string }

type Pool[T any] struct {
	Helper // want struct_embedding Pool Helper
	Items []T
}

func (p *Pool[T]) Run() {}
`}},
		{name: "embedded state is the only field", files: map[string]string{"p/p.go": `package p

import (
	"sync"
	"sync/atomic"
)

type inner struct{ N int }

type Locked struct {
	sync.RWMutex // want struct_embedding Locked sync.RWMutex
}

type Counter struct {
	atomic.Int64 // want struct_embedding Counter atomic.Int64
}

type Outer struct {
	*inner // want struct_embedding Outer inner
}
`}},
		{name: "several embedded fields", files: map[string]string{"p/p.go": `package p

type One struct{ A int }
type Two struct{ B int }

type Both struct {
	One // want struct_embedding Both One
	Two // want struct_embedding Both Two
	n   int
}
`}},
		// Nothing else marks Facade as stateful: only the registry does.
		{name: "registered struct", stateful: "p/p.go=Facade", files: map[string]string{"p/p.go": `package p

type Info struct{ Name string }

type Facade struct {
	Info // want struct_embedding Facade Info
}

type Unregistered struct {
	Info
}
`}},
	} {
		t.Run(fx.name, fx.run)
	}
}

func TestGateChecksRegisteredStructs(t *testing.T) {
	gateFixture{stateful: "a.go=One,Two;sub/b.go=Three", files: map[string]string{
		"a.go": `package a

type One struct {
	Leak int // want exported_field One Leak
	ok   int
}

type Two struct {
	ok, Also int // want exported_field Two Also
}

type Free struct{ Public int }
`,
		"sub/b.go": `package b

type Three struct {
	Count int // want exported_field Three Count
}
`}}.run(t)

	t.Run("missing struct", func(t *testing.T) {
		root := t.TempDir()
		writeTree(t, root, map[string]string{"a.go": "package a\n\ntype Present struct{ n int }\n\ntype NotAStruct int\n"})
		passed, got, output := runGate(t, packageDir(t), root, "a.go=Present,Gone,NotAStruct")
		if passed || len(got) != 2 {
			t.Fatalf("want missing_struct for Gone and NotAStruct:\n%s", output)
		}
		for i, name := range []string{"Gone", "NotAStruct"} {
			if got[i].rule != "missing_struct" || got[i].file != "a.go" || !strings.Contains(got[i].msg, name) {
				t.Errorf("got %s, want missing_struct naming %s", got[i], name)
			}
		}
	})
}

func TestGateAcceptsNamedFieldsAndData(t *testing.T) {
	gateFixture{stateful: "p/p.go=Worker", files: map[string]string{"p/p.go": `package p

import (
	"io"
	"sync"
)

type baseState struct{ n int }

type Worker struct {
	mu    sync.Mutex
	base  baseState
	ptr   *baseState
	count int
}

func (w *Worker) Run() {}

type Info struct{ Name string }

type Detail struct {
	Info
	Size int
}

func (d Detail) Label() string { return d.Name }

type ReadCloser interface {
	io.Reader
	Close() error
}
`}}.runClean(t)
}

// statefulStructs is the registry the gate must hold for this repository.
var statefulStructs = map[string][]string{
	"internal/store/store.go":         {"Store"},
	"internal/catalog/catalog.go":     {"Catalog"},
	"internal/keymap/keymap.go":       {"Resolver"},
	"internal/vt/terminal.go":         {"Terminal"},
	"internal/mux/mux.go":             {"Multiplexer", "paneSession"},
	"internal/pipeline/engine.go":     {"Engine"},
	"internal/signals/extractor.go":   {"Extractor"},
	"internal/scheduler/engine.go":    {"Engine"},
	"internal/dispatch/dispatcher.go": {"Dispatcher"},
	"internal/render/screen.go":       {"Screen"},
	"internal/textedit/buffer.go":     {"Buffer"},
	"internal/cli/cli.go":             {"Runner"},
	"internal/mcp/server.go":          {"Server"},
	"internal/app/app.go":             {"App"},
	"internal/app/state.go":           {"uiState", "dataCache"},
	"internal/app/form.go":            {"recordForm", "formDropdown"},
	"internal/app/forms.go":           {"formDraft"},
}

func repoRoot(t *testing.T) string {
	t.Helper()
	return filepath.Clean(filepath.Join(packageDir(t), "..", ".."))
}

// skipDir matches the directories the gate leaves out below its root.
func skipDir(root, path string, d fs.DirEntry) bool {
	return path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "vendor" || d.Name() == "testdata")
}

// productionFiles returns every non-test Go file of the repository, by slash path.
func productionFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDir(root, path, d) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		out[filepath.ToSlash(rel)] = string(src)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Poison every registered struct in a copy of the repository, then let the gate check
// the copy in default mode. A struct dropped from StatefulStructs() goes unreported.
func TestGateRegistryCoversEveryStatefulStruct(t *testing.T) {
	files := productionFiles(t, repoRoot(t))
	total := 0
	for name, structs := range statefulStructs {
		src, ok := files[name]
		if !ok {
			t.Fatalf("registered file %s does not exist", name)
		}
		for _, s := range structs {
			decl := "type " + s + " struct {"
			if strings.Count(src, decl) != 1 {
				t.Fatalf("%s must declare %q once", name, decl)
			}
			src = strings.Replace(src, decl, decl+"\n\tLeaked"+s+" int\n", 1)
			total++
		}
		files[name] = src
	}
	if total != 20 || len(statefulStructs) != 17 {
		t.Fatalf("contract lists %d structs in %d files, want 20 in 17", total, len(statefulStructs))
	}

	root := t.TempDir()
	writeTree(t, root, files)
	dir := filepath.Join(root, "internal", "archtest")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	passed, got, _ := runGate(t, dir, "", "")
	if passed {
		t.Error("gate passed a repository whose stateful structs all export a field")
	}
	reported := map[string]bool{}
	for _, f := range got {
		if f.rule != "exported_field" {
			continue
		}
		for _, s := range statefulStructs[f.file] {
			if strings.Contains(f.msg, `"Leaked`+s+`"`) {
				reported[f.file+" "+s] = true
			}
		}
	}
	for name, structs := range statefulStructs {
		for _, s := range structs {
			if !reported[name+" "+s] {
				t.Errorf("StatefulStructs() does not cover %s in %s", s, name)
			}
		}
	}
}

// Default mode must run the repository-wide checks too, not only the registry.
func TestGateChecksWholeRepositoryByDefault(t *testing.T) {
	files := productionFiles(t, repoRoot(t))
	planted := map[string]string{
		"internal/zz_planted/planted.go": strings.Replace(canary, "package canary", "package planted", 1) + `
func wake(b *Bird) {
	b.alive = true // want free_func_private_field wake Bird.alive
}

type Cage struct {
	Bird // want struct_embedding Cage Bird
	open bool
}
`}
	for name, src := range planted {
		files[name] = src
	}
	root := t.TempDir()
	writeTree(t, root, files)
	dir := filepath.Join(root, "internal", "archtest")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	passed, got, output := runGate(t, dir, "", "")
	if passed {
		t.Error("gate passed a repository with planted violations")
	}
	// The repository's own violations are TestRepositoryKeepsPrivateFieldsPrivate's subject.
	var here []gateFinding
	for _, f := range got {
		if _, ok := planted[f.file]; ok {
			here = append(here, f)
		}
	}
	wantExactly(t, marks(planted), here, output)
}

// --- AC-3: the repository itself ---

// auditPrivateAccess is this contract's own go/types check. It shares no code with the
// gate, so weakening the gate cannot hide a violation in the repository.
func auditPrivateAccess(t *testing.T, files map[string]string) (byOwner map[string][]string, packages int) {
	t.Helper()
	fset := token.NewFileSet()
	parsed := map[string][]*ast.File{}
	for name, src := range files {
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Dir(name)
		parsed[dir] = append(parsed[dir], f)
	}
	named := func(typ types.Type) *types.TypeName {
		for {
			p, ok := types.Unalias(typ).(*types.Pointer)
			if !ok {
				break
			}
			typ = p.Elem()
		}
		if n, ok := types.Unalias(typ).(*types.Named); ok {
			return n.Obj()
		}
		return nil
	}
	byOwner = map[string][]string{}
	for dir, group := range parsed {
		info := types.Info{
			Selections: map[*ast.SelectorExpr]*types.Selection{},
			Types:      map[ast.Expr]types.TypeAndValue{},
		}
		// Imports stay unresolved on purpose: only package-local types matter here.
		cfg := types.Config{Error: func(error) {}}
		pkg, _ := cfg.Check(dir, fset, group, &info)
		var funcs []*ast.FuncDecl
		receivers := map[*types.TypeName]bool{}
		for _, f := range group {
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				funcs = append(funcs, fn)
				if fn.Recv != nil {
					receivers[named(info.TypeOf(fn.Recv.List[0].Type))] = true
				}
			}
		}
		for _, fn := range funcs {
			allowed := map[*types.TypeName]bool{}
			if fn.Recv != nil {
				allowed[named(info.TypeOf(fn.Recv.List[0].Type))] = true
			} else if fn.Type.Results != nil {
				for _, r := range fn.Type.Results.List {
					allowed[named(info.TypeOf(r.Type))] = true
				}
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				expr, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				sel := info.Selections[expr]
				if sel == nil || sel.Kind() != types.FieldVal || sel.Obj().Pkg() != pkg || sel.Obj().Exported() {
					return true
				}
				if owner := named(sel.Recv()); owner != nil && receivers[owner] && !allowed[owner] {
					key := filepath.ToSlash(dir) + "." + owner.Name()
					byOwner[key] = append(byOwner[key], fmt.Sprintf("%s: %s uses .%s", fset.Position(expr.Pos()), fn.Name.Name, expr.Sel.Name))
				}
				return true
			})
		}
	}
	return byOwner, len(parsed)
}

func TestRepositoryKeepsPrivateFieldsPrivate(t *testing.T) {
	// The audit must see what it claims to see.
	probe, _ := auditPrivateAccess(t, map[string]string{"canary/canary.go": canary})
	if len(probe["canary.Bird"]) != 1 {
		t.Fatalf("audit is blind: %v", probe)
	}

	byOwner, packages := auditPrivateAccess(t, productionFiles(t, repoRoot(t)))
	if packages < 16 {
		t.Fatalf("audit saw %d packages, want at least 16", packages)
	}
	for owner, uses := range byOwner {
		sort.Strings(uses)
		t.Errorf("%s: %d direct uses of private fields from outside its methods, first: %s", owner, len(uses), uses[0])
	}

	if passed, _, output := runGate(t, packageDir(t), "", ""); !passed {
		t.Errorf("the gate rejects this repository:\n%s", output)
	}
}
