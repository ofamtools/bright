package proto

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
)

type stubComponent struct {
	title   string
	kind    Kind
	handled int
	ticks   int
	panics  bool
}

func (c *stubComponent) Title() string       { return c.title }
func (c *stubComponent) Blurb() string       { return "stub " + c.title }
func (c *stubComponent) Kind() Kind          { return c.kind }
func (c *stubComponent) Hints() []Hint       { return []Hint{{Key: "j", Label: "next"}} }
func (c *stubComponent) Tick(time.Time) bool { c.ticks++; return true }
func (c *stubComponent) Handle(k keymap.Key) bool {
	if c.panics && k.Name == "ctrl+x" {
		panic("boom")
	}
	c.handled++
	return true
}
func (c *stubComponent) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	s.DrawTruncated(r.X, r.Y, r.W, c.title, pal.Text, pal.Bg, 0)
}

func TestGalleryFacadeHasExactFiveMethods(t *testing.T) {
	typ := reflect.TypeFor[Gallery]()
	want := []string{"Draw", "Handle", "Open", "Sets", "Tick"}
	got := make([]string, 0, typ.NumMethod())
	for i := range typ.NumMethod() {
		got = append(got, typ.Method(i).Name)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("Gallery methods = %v, want exact 5-method facade %v", got, want)
	}
}

func TestLauncherLifecycleAndPanicIsolation(t *testing.T) {
	formStub := &stubComponent{title: "FormOne", kind: KindForm}
	pageStub := &stubComponent{title: "PageOne", kind: KindPage, panics: true}

	input := []Set{{
		ModelID: "neon",
		SkillID: "create-agent-tui",
		Title:   "Alpha",
		// Out of canonical order: KindPage must sort ahead of KindForm.
		New: []func() Component{
			func() Component { return formStub },
			func() Component { return pageStub },
		},
	}}

	var g Gallery = NewLauncher(input)

	// Defensive copy on input and output.
	input[0].Title = "Mutated"
	gotSets := g.Sets()
	if len(gotSets) != 1 || gotSets[0].Title != "Alpha" {
		t.Fatalf("Sets() did not isolate caller mutation: %+v", gotSets)
	}
	gotSets[0].Title = "MutatedAgain"
	if g.Sets()[0].Title != "Alpha" {
		t.Fatalf("Sets() returned aliased slice")
	}

	if err := g.Open("missing", "skill", ""); err == nil {
		t.Fatal("expected error for unknown set")
	}
	if err := g.Open("neon", "create-agent-tui", KindOverlay); err == nil {
		t.Fatal("expected error for missing kind")
	}

	// Empty kind opens canonical first slot (KindPage).
	if err := g.Open("neon", "create-agent-tui", ""); err != nil {
		t.Fatalf("Open default kind: %v", err)
	}
	if !g.Handle(keymap.Key{Name: "j"}) || pageStub.handled != 1 {
		t.Fatalf("Handle did not route to KindPage slot (handled=%d)", pageStub.handled)
	}
	if !g.Tick(time.Now()) || pageStub.ticks != 1 {
		t.Fatalf("Tick did not route to KindPage slot (ticks=%d)", pageStub.ticks)
	}

	scr := render.NewScreen(40, 6)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	g.Draw(scr, render.Rect{X: 0, Y: 0, W: 40, H: 6}, pal, false)

	// Panic inside component is contained and rendered cleanly.
	if g.Handle(keymap.Key{Name: "ctrl+x"}) {
		t.Fatal("panicking Handle must not report consumed")
	}
	scr.BeginFrame(pal.Bg)
	g.Draw(scr, render.Rect{X: 0, Y: 0, W: 40, H: 6}, pal, true)

	// Opening another kind in the same set switches cleanly.
	if err := g.Open("neon", "create-agent-tui", KindForm); err != nil {
		t.Fatalf("Open KindForm: %v", err)
	}
	if !g.Handle(keymap.Key{Name: "j"}) || formStub.handled != 1 {
		t.Fatalf("Handle did not route to KindForm slot (handled=%d)", formStub.handled)
	}
}

func TestProtoPackageHasZeroDisallowedImportsOrGoroutines(t *testing.T) {
	allowedBright := []string{"render", "vt", "keymap", "textedit", "domain", "proto", "proto/kit", "proto/sample"}
	banned := []string{"os", "os/exec", "net", "net/http", "syscall", "io/fs", "database/sql"}
	fset := token.NewFileSet()
	seen := 0

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != "." && (d.Name() == "gallery" || d.Name() == "prototest" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		seen++
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		owner, _, _ := strings.Cut(filepath.ToSlash(path), "/")
		for _, imp := range file.Imports {
			name, _ := strconv.Unquote(imp.Path.Value)
			local, ours := strings.CutPrefix(name, "ofam.dev/mabuchii/internal/")
			own := owner != "" && strings.HasPrefix(local+"/", "proto/"+owner+"/")
			if slices.Contains(banned, name) || (ours && !own && !slices.Contains(allowedBright, local)) {
				t.Errorf("%s must not import %s", path, name)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if g, ok := n.(*ast.GoStmt); ok {
				t.Errorf("%s:%d starts a goroutine", path, fset.Position(g.Pos()).Line)
			}
			return true
		})
		return nil
	})
	if err != nil || seen == 0 {
		t.Fatalf("checked %d files: %v", seen, err)
	}
}
