package archtest

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	modulePrefix  = "ofam.dev/mabuchii/"
	appPackage    = modulePrefix + "internal/app"
	daemonPackage = modulePrefix + "internal/daemon"
	muxPackage    = modulePrefix + "internal/mux"
	pagePackage   = modulePrefix + "internal/page"
)

// The multiplexer owns terminals, their screens and their lives. What a record or a page is, it
// must not know, not even through another package.
func TestMuxKnowsNoStoreAndNoPage(t *testing.T) {
	found, err := wayTo(filepath.Join("..", ".."), muxPackage, storePackage, pagePackage)
	if err != nil {
		t.Fatal(err)
	}
	for _, way := range found {
		t.Errorf("internal/mux gets to what it must not know: %s", way)
	}
}

func TestAWayFromMuxToThePagesIsFound(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"cmd/mabu/main.go":            "package main\n", // eachSource walks cmd too
		"internal/mux/mux.go":         "package mux\n\nimport \"ofam.dev/mabuchii/internal/between\"\n",
		"internal/mux/box/box.go":     "package box\n\nimport \"ofam.dev/mabuchii/internal/store\"\n",
		"internal/between/between.go": "package between\n\nimport \"ofam.dev/mabuchii/internal/page/feed\"\n",
		"internal/page/feed/feed.go":  "package feed\n",
		"internal/store/store.go":     "package store\n",
	})
	got, err := wayTo(root, muxPackage, storePackage, pagePackage)
	want := []string{"internal/mux > internal/between > internal/page/feed", "internal/mux/box > internal/store"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q (%v), want %q", got, err, want)
	}
}

func TestAFrameThatWaitsForTheDaemonIsFound(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"internal/daemon/client.go": `package daemon

type Client struct{}

func (c *Client) callOn(method string) error { return nil }
func (c *Client) call(method string) error   { return c.callOn(method) }
func (c *Client) Text(id string) error       { return c.call("text") }
func (c *Client) Resize(id string) error     { return c.call("resize") }
func (c *Client) List() []string             { return nil }
func (c *Client) Refresh()                   { go func() { _ = c.call("list") }() }
`,
		"internal/app/app.go": `package app

import "ofam.dev/mabuchii/internal/daemon"

type backend interface {
	List() []string
	Resize(id string) error
}
type other interface {
	Resize(id string) error
	Unknown()
}
type App struct {
	mux    backend
	client *daemon.Client
	other  other
}
type pageSnapshot struct{ app *App }

func (a *App) renderFrame() { a.mux.List(); a.client.Refresh(); a.other.Resize(""); a.draw(); a.do() }
func (a *App) draw() {
	_ = a.mux.Resize("")
	go a.late()
	a.inBackground(func() { a.late() })
	each(a.row)
}
func (a *App) row()                  { type texter interface{ Text(string) error }; _ = a.mux.(texter).Text("") }
func (a *App) late()                 { _ = a.client.Text("") }
func (a *App) do()                   { _ = a.client.Text("") }
func (a *App) key()                  { _ = a.client.Text("") }
func (a *App) inBackground(f func()) {}
func (d pageSnapshot) Lines() error  { return d.app.client.Text("") }
func each(f func())                  { f() }
`,
	})
	got, err := waitsWhileDrawing(root)
	want := map[string]string{
		"App.draw Resize":         "App.renderFrame > App.draw",
		"App.row Text":            "App.renderFrame > App.draw > App.row",
		"pageSnapshot.Lines Text": "pageSnapshot.Lines",
	}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("got %q (%v), want %q", got, err, want)
	}
}

// wayTo gives a chain of imports to each forbidden package that a package, or one below it, reaches.
func wayTo(root, from string, forbidden ...string) ([]string, error) {
	below := func(path, parent string) bool { return path == parent || strings.HasPrefix(path, parent+"/") }
	imports := map[string][]string{}
	err := eachSource(root, func(rel string, src []byte) error {
		file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.ImportsOnly)
		if err != nil {
			return err
		}
		pkg := modulePrefix + filepath.ToSlash(filepath.Dir(rel))
		for _, path := range slices.Sorted(maps.Values(importNames(file))) {
			imports[pkg] = append(imports[pkg], path)
		}
		return nil
	})
	var found []string
	seen := map[string]bool{}
	var walk func(pkg, way string)
	walk = func(pkg, way string) {
		if seen[pkg] {
			return
		}
		seen[pkg] = true
		way += strings.TrimPrefix(pkg, modulePrefix)
		if slices.ContainsFunc(forbidden, func(f string) bool { return below(pkg, f) }) {
			found = append(found, way)
			return
		}
		for _, next := range imports[pkg] {
			walk(next, way+" > ")
		}
	}
	for _, pkg := range slices.Sorted(maps.Keys(imports)) {
		if below(pkg, from) {
			walk(pkg, "")
		}
	}
	return found, err
}

// lateCode are the ways out of a frame: what they get runs on a worker, or when a key is pressed.
var lateCode = []string{"inBackground", "BackgroundProjection", "AfterFunc", "Go"}

// notDrawing are the functions behind which the code no longer draws. They carry out what somebody
// asked for with a key, such as to start or to stop a pane, also when an action that ran in the
// background asks for it at its end. previewSideTab follows a motion key.
var notDrawing = []string{"App.do", "App.runAction", "App.SpawnCompanionPane", "App.previewSideTab", "App.attachLivePane"}

// drawsLocally are the places that call a method of the backend which would wait for a daemon, but
// only when there is none, or on a worker. The reason stands beside each. TestFramesReadNoTables
// draws with a daemon and counts the calls. A place that is not needed any more fails the test.
var drawsLocally = map[string]string{
	"App.askFollowed Active":                 "a window with an event loop asks in the background (followedRuns)",
	"App.recentLines RecentLines":            "only a projection reads them here, on its worker",
	"App.replayHistoryLines SnapshotHistory": "pollReplayPane asks a daemon in the background",
	"App.replayHistoryLines SnapshotText":    "pollReplayPane asks a daemon in the background",
	"LivePane Get":                           "the daemon's client answers from CachedGet before",
	"State.ClosePane Close":                  "only without a State, which every window has",
	"closeQueue.closePane Close":             "a daemon is asked in the background",
	"pictureRequest.read Resize":             "of a daemon a frame takes panePictures.cached",
	"pictureRequest.read SnapshotCells":      "of a daemon a frame takes panePictures.cached",
	"pictureRequest.read SnapshotCellsAt":    "of a daemon a frame takes panePictures.cached",
	"tailCache.get RecentLines":              "a daemon is asked in the background",
}

// A frame takes what the window has. Whoever draws, or reads for a page, never calls a method of the
// daemon's client that waits for an answer.
func TestDrawingNeverWaitsForTheDaemon(t *testing.T) {
	found, err := waitsWhileDrawing(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, place := range slices.Sorted(maps.Keys(found)) {
		if drawsLocally[place] == "" {
			t.Errorf("%s waits for the daemon in a frame: %s. Keep the last answer, and ask in the background", place, found[place])
		}
	}
	for place := range drawsLocally {
		if found[place] == "" {
			t.Errorf("%s does not wait any more: take it out of drawsLocally", place)
		}
	}
}

// waitsWhileDrawing gives the functions that call the daemon while a frame is drawn, as
// "Receiver.Name Method", with the way that leads there.
func waitsWhileDrawing(root string) (map[string]string, error) {
	m := &moduleTypes{root: root, fset: token.NewFileSet(), done: map[string]*types.Package{}, info: &types.Info{
		Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}, Types: map[ast.Expr]types.TypeAndValue{},
	}, bodies: map[*types.Func]*ast.FuncDecl{}}
	client, err := m.Import(daemonPackage)
	if err != nil {
		return nil, err
	}
	if _, err := m.Import(appPackage); err != nil {
		return nil, err
	}
	waits, methods := m.clientMethods(client)
	if len(waits) == 0 {
		return nil, errors.New("no method of daemon.Client waits: how it asks has changed")
	}
	way := map[*types.Func]string{}
	var queue []*types.Func
	add := func(fn *types.Func, from string) {
		if _, seen := way[fn]; !seen && m.bodies[fn] != nil && !slices.Contains(notDrawing, funcName(fn)) {
			way[fn], queue = from+funcName(fn), append(queue, fn)
		}
	}
	for fn := range m.bodies {
		if inApp(fn) && (fn.Name() == "renderFrame" || strings.HasPrefix(funcName(fn), "pageSnapshot.")) {
			queue = append(queue, fn)
		}
	}
	slices.SortFunc(queue, func(a, b *types.Func) int { return strings.Compare(funcName(a), funcName(b)) })
	if len(queue) == 0 {
		return nil, errors.New("nothing draws: renderFrame has another name")
	}
	for _, fn := range queue {
		way[fn] = funcName(fn)
	}
	found := map[string]string{}
	for len(queue) > 0 {
		fn := queue[0]
		queue = queue[1:]
		m.eachUse(m.bodies[fn].Body, func(used *types.Func) {
			if recv := used.Signature().Recv(); recv != nil && waits[used.Name()] && isClient(recv.Type(), client, methods) {
				found[funcName(fn)+" "+used.Name()] = way[fn]
			} else if inApp(used) {
				add(used.Origin(), way[fn]+" > ")
			}
		})
	}
	return found, nil
}

func inApp(fn *types.Func) bool {
	return fn.Pkg() != nil && (fn.Pkg().Path() == appPackage || strings.HasPrefix(fn.Pkg().Path(), appPackage+"/"))
}

func funcName(fn *types.Func) string {
	if recv := fn.Signature().Recv(); recv != nil {
		if named := namedOf(recv.Type()); named != nil {
			return named.Obj().Name() + "." + fn.Name()
		}
	}
	return fn.Name()
}

func namedOf(t types.Type) *types.Named {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	named, _ := types.Unalias(t).(*types.Named)
	return named
}

// isClient is true for the client itself, and for an interface that it can stand behind.
func isClient(recv types.Type, client *types.Package, methods map[string]bool) bool {
	if face, ok := recv.Underlying().(*types.Interface); ok {
		for i := range face.NumMethods() {
			if !methods[face.Method(i).Name()] {
				return false
			}
		}
		return true
	}
	named := namedOf(recv)
	return named != nil && named.Obj().Pkg() == client && named.Obj().Name() == "Client"
}

// moduleTypes checks the types of the packages of Mabuchii from their sources, plus extracted
// ofam.dev / github.com/ofamtools library packages whose interfaces (such as mux.Backend) are
// aliased by Mabuchii packages. Other third-party modules are left as opaque stubs.
type moduleTypes struct {
	root        string
	fset        *token.FileSet
	info        *types.Info
	done        map[string]*types.Package
	bodies      map[*types.Func]*ast.FuncDecl
	modDirsOnce bool
	modDirs     map[string]string
}

func (m *moduleTypes) externalDir(path string) (string, bool) {
	if !strings.HasPrefix(path, "ofam.dev/") && !strings.HasPrefix(path, "github.com/ofamtools/") {
		return "", false
	}
	if !m.modDirsOnce {
		m.modDirsOnce = true
		m.modDirs = map[string]string{}
		if _, err := os.Stat(filepath.Join(m.root, "go.mod")); err == nil {
			cmd := exec.Command("go", "list", "-m", "-f", "{{.Path}} {{.Dir}}", "all")
			cmd.Dir = m.root
			if out, err := cmd.Output(); err == nil {
				for line := range strings.Lines(string(out)) {
					mod, dir, ok := strings.Cut(strings.TrimSpace(line), " ")
					if ok && dir != "" {
						m.modDirs[mod] = dir
					}
				}
			}
		}
	}
	for mod, dir := range m.modDirs {
		if path == mod {
			return dir, true
		}
		if sub, ok := strings.CutPrefix(path, mod+"/"); ok {
			return filepath.Join(dir, filepath.FromSlash(sub)), true
		}
	}
	return "", false
}

func (m *moduleTypes) Import(path string) (*types.Package, error) {
	if pkg := m.done[path]; pkg != nil {
		return pkg, nil
	}
	var dir string
	rel, ours := strings.CutPrefix(path, modulePrefix)
	if ours {
		dir = filepath.Join(m.root, filepath.FromSlash(rel))
	} else if extDir, ok := m.externalDir(path); ok {
		dir = extDir
	} else {
		pkg := types.NewPackage(path, path[strings.LastIndex(path, "/")+1:])
		pkg.MarkComplete()
		m.done[path] = pkg
		return pkg, nil
	}
	conf := types.Config{Importer: m, Error: func(error) {}, FakeImportC: true}
	withBodies := ours && (path == daemonPackage || path == appPackage || strings.HasPrefix(path, appPackage+"/"))
	conf.IgnoreFuncBodies = !withBodies
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		if !ours {
			if ok, err := build.Default.MatchFile(dir, filepath.Base(name)); err != nil || !ok {
				continue
			}
		}
		file, err := parser.ParseFile(m.fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	if len(files) == 0 {
		if !ours {
			pkg := types.NewPackage(path, path[strings.LastIndex(path, "/")+1:])
			pkg.MarkComplete()
			m.done[path] = pkg
			return pkg, nil
		}
		return nil, fmt.Errorf("%s: %w", path, fs.ErrNotExist)
	}
	pkg, _ := conf.Check(path, m.fset, files, m.info)
	m.done[path] = pkg
	if withBodies {
		for _, file := range files {
			for _, decl := range file.Decls {
				if decl, ok := decl.(*ast.FuncDecl); ok && decl.Body != nil {
					if fn, ok := m.info.Defs[decl.Name].(*types.Func); ok {
						m.bodies[fn] = decl
					}
				}
			}
		}
	}
	return pkg, nil
}

// clientMethods are the methods of daemon.Client, and those of them that wait for an answer.
func (m *moduleTypes) clientMethods(client *types.Package) (waits, all map[string]bool) {
	waits, all = map[string]bool{}, map[string]bool{}
	calls := map[string][]string{}
	for fn, decl := range m.bodies {
		if fn.Pkg() != client || !strings.HasPrefix(funcName(fn), "Client.") {
			continue
		}
		all[fn.Name()] = true
		m.eachUse(decl.Body, func(used *types.Func) {
			if used.Pkg() == client && strings.HasPrefix(funcName(used), "Client.") {
				calls[fn.Name()] = append(calls[fn.Name()], used.Name())
			}
		})
	}
	if all["callOn"] { // all questions go through it
		waits["callOn"] = true
	}
	for grown := true; grown; {
		grown = false
		for name, used := range calls {
			if !waits[name] && slices.ContainsFunc(used, func(u string) bool { return waits[u] }) {
				waits[name], grown = true, true
			}
		}
	}
	return waits, all
}

// eachUse names the functions that a body calls or hands on, but for the code that runs later.
func (m *moduleTypes) eachUse(body ast.Node, use func(*types.Func)) {
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt:
			return false
		case *ast.CallExpr:
			name := ""
			switch fun := n.Fun.(type) {
			case *ast.SelectorExpr:
				name = fun.Sel.Name
			case *ast.Ident:
				name = fun.Name
			}
			return !slices.Contains(lateCode, name)
		case *ast.Ident:
			if fn, ok := m.info.Uses[n].(*types.Func); ok {
				use(fn)
			}
		}
		return true
	})
}
