# Specification: Stricter Encapsulation Gate — Same-Package Cross-Receiver & No Embedding

- **Task:** `task-115b5e89` — Stricter encapsulation gate: same-package cross-receiver & no embedding
- **Subtasks:**
  - `task-655d723b` — Add `go/types` cross-receiver field-access check to `TestStrictEncapsulationBoundaries`
  - `task-1c52e215` — Ban anonymous struct embedding on stateful subsystem structs
  - `task-3225cf4e` — Refactor any same-package direct field accesses flagged by the stricter gate
- **Reference:** `clout-gpt-6/boundaries_test.go` (`go/types` `types.Info.Selections` + `types.FieldVal` check and `len(field.Names) == 0` embedding ban)
- **Architectural Laws:** Strict Encapsulation (`TestStrictEncapsulationBoundaries`), Complete Transparency (zero hidden properties — pure data structs like `domain.Record` and `domain.NounSchema` keep exported fields), Single System / Reuse First (no parallel renderers or duplicate modal subclasses), 5-Surface Catalog Parity (`TestSurfaceParity`), Zero Binding Clashes (`TestNoBindingClashes`), `[` / `]` Page-Switch Exclusivity (`TestPageSwitchBindingHygiene`).

---

## Baseline Codebase Audit (Grounded in `HEAD` `719a9a8`)

A full `go/ast` + `go/types` scan of all 16 non-test packages (`cmd/` + `internal/`) produced the exact baseline inventory that drives this spec:

- **Anonymous struct embeddings:** `0` across all structs today (ban locks this invariant permanently across all 20 registered stateful structs + all stateful structs repo-wide).
- **Exported fields on registered stateful structs:** `0` across all 16 previously watched structs AND across the 4 newly added stateful UI structs (`dataCache`, `recordForm`, `formDropdown`, `formDraft` -> **20 stateful structs across 17 files**).
- **Same-package cross-receiver & non-constructor free-function private field accesses (121 total violations across 2 packages, 0 across the other 14 packages):**
  1. `internal/mux/mux.go`: **52** accesses from `(*Multiplexer)` -> `(*paneSession)` private fields (`mu`, `id`, `cmd`, `ptmx`, `term`, `alive`, `exitCode`, `cols`, `rows`, `lastOutput`, `needsInput`, `lastStatus`, `lastScanEp`) + **6** accesses in non-constructor free function `terminateSession(sess *paneSession)` = **58 violations**.
  2. `internal/app/{form.go,forms.go,motions.go}`: **63** accesses from `(*App)` -> `(*formDropdown)` private fields (`title`, `multiSelect`, `items`, `selected`, `buf`, `idx`, `insertMode`, `fieldIdx`, `onConfirm`, `onCancel`), including raw address-taking `&u.form.dropdown.idx` in `internal/app/motions.go:150` = **63 violations**.
  3. All other 14 packages (`cmd/bright`, `buildinfo`, `catalog`, `cli`, `dispatch`, `domain`, `keymap`, `mcp`, `pipeline`, `render`, `scheduler`, `signals`, `store`, `textedit`, `vt`): **0** cross-receiver private field accesses.

---

## 1. Disjoint `ownedGlobs` & Execution Ownership

Every subtask and Step 2 contract test suite owns a strictly disjoint file set (`S1 ∩ S2 = ∅`, `S1 ∩ S3 = ∅`, `S2 ∩ S3 = ∅`, and `(S1 ∪ S2 ∪ S3) ∩ LockedTests = ∅`).
In the 7-step TDD pipeline, **Step 2 (Red TDD Contract)** authors and locks `lockedFiles[]` so that every new test compiles cleanly against `HEAD` and fails with deterministic RED assertions; **Step 3 (Hill-Climb Impl)** implements `task-655d723b`, `task-1c52e215`, and `task-3225cf4e` strictly inside their `ownedGlobs` without touching any file in `lockedFiles[]`.

| Owner / Subtask | Role | `ownedGlobs` (Strictly Disjoint) | Constraints & Preservation Notes |
|---|---|---|---|
| `task-655d723b` | `go/types` same-package cross-receiver & non-constructor free-function analyzer + `TestStrictEncapsulationBoundaries` wiring | `internal/archtest/cross_receiver.go` *(new)*<br>`internal/archtest/architecture_test.go` | Preserve all existing tests in `architecture_test.go` (`TestSurfaceParity`, `TestPageSwitchBindingHygiene`, `TestSupportedHarnesses`, `TestNoBindingClashes`, `TestExclusiveFocusColor`). Support `BRIGHT_ARCHTEST_ROOT` & `BRIGHT_ARCHTEST_STATEFUL` env overrides for synthetic fixture testing. |
| `task-1c52e215` | Canonical 20-struct stateful registry, zero-exported-fields check & repo-wide anonymous struct embedding ban | `internal/archtest/stateful_structs.go` *(new)* | Defines `EncapsulationViolation`, `StatefulStructs()`, `ParseStatefulSpec()`, and `CheckStatefulStructs()`. Must itself satisfy all encapsulation rules (pure value struct + package functions, zero stateful structs with exported fields or embeddings). |
| `task-3225cf4e` | Refactor all 121 flagged same-package direct private field accesses (`mux.paneSession` + `app.formDropdown`) + `motionTarget` cursor accessor | `internal/mux/mux.go`<br>`internal/app/form.go`<br>`internal/app/forms.go`<br>`internal/app/motions.go`<br>`internal/app/state.go`<br>`internal/app/tags.go` | Zero runtime behavior regressions, zero exported fields added to stateful structs, zero race conditions (`-race`). Preserve existing unexported field names on `formDropdown` (`multiSelect`, `items`, `selected`, `buf`, `idx`, `insertMode`, etc.) so untouched white-box tests in `internal/app/app_test.go` and `pickers_forms_test.go` stay 100% green. |
| **Step 2 Contract Tests** (`lockedFiles[]`) | Compile-safe failing Red TDD contract tests for AC-1..AC-7 | `internal/archtest/encapsulation_contract_test.go` *(new)*<br>`internal/mux/session_boundary_test.go` *(new)*<br>`internal/app/dropdown_boundary_test.go` *(new)* | Must compile cleanly BEFORE Step 3 edits (drive `TestStrictEncapsulationBoundaries` on `t.TempDir()` fixtures via `exec.Command(os.Args[0], "-test.run=^TestStrictEncapsulationBoundaries$")` with `BRIGHT_ARCHTEST_ROOT` + independent `go/types` verification). Existing `*_test.go` files remain untouched. |

---

## 2. Subtask 1 (`task-655d723b`): `go/types` Cross-Receiver Field-Access Gate

### 2.1 Analyzer API (`internal/archtest/cross_receiver.go`)

```go
package archtest

// CheckCrossReceiverAccess walks all non-test .go packages under rootDir,
// type-checks each package locally with go/types, and returns deterministic
// EncapsulationViolation records for:
//   - "cross_receiver_field": a method on receiver type A directly reading,
//     writing, incrementing, indexing, or taking the address of an unexported
//     field of a different receiver type B in the same package (including inside
//     closures and goroutines).
//   - "free_func_private_field": a non-constructor package-level function
//     (fn.Recv == nil) directly accessing an unexported field of a receiver
//     type B in the same package.
func CheckCrossReceiverAccess(rootDir string) ([]EncapsulationViolation, error)
```

### 2.2 Exact `go/types` Detection Rules (Zero Ambiguity)

1. **Package Discovery & File Filtering:**
   - Walk `rootDir` using `filepath.WalkDir`.
   - Skip subdirectories ONLY when `path != rootDir && (strings.HasPrefix(d.Name(), ".") || d.Name() == "vendor" || d.Name() == "testdata")`. (Checking `path != rootDir` prevents skipping `t.TempDir()` fixtures located under dot-prefixed temp roots.)
   - Collect all `.go` files where `!strings.HasSuffix(path, "_test.go")`. (White-box `*_test.go` tests are intentionally excluded so test assertions can inspect internal state.)
   - Parse every file with `parser.ParseFile(fset, path, nil, 0)`. Any parse error MUST be returned immediately as a non-nil `error` (never silently ignored).
   - Group parsed `*ast.File`s by directory path and iterate directories in sorted order for deterministic output.

2. **Local Type-Checking (`go/types`):**
   - For each package directory `(dir, files)`:
     ```go
     cfg := types.Config{Error: func(error) {}}
     info := types.Info{
         Selections: map[*ast.SelectorExpr]*types.Selection{},
         Types:      map[ast.Expr]types.TypeAndValue{},
     }
     pkg, _ := cfg.Check(pkgImportPath, fset, files, &info)
     ```
   - Local receiver types and same-package struct fields resolve cleanly with zero external build-cache dependency (matching `clout-gpt-6/boundaries_test.go`, verified 100% identical to `importer.Default()` across all 16 packages in `bright`). If `pkg == nil`, skip safely.

3. **Canonical Base-Type & Receiver-Type Resolution:**
   ```go
   func baseType(t types.Type) types.Type {
       for {
           p, ok := t.(*types.Pointer)
           if !ok {
               return t
           }
           t = p.Elem()
       }
   }

   func namedObject(t types.Type) types.Object {
       if t == nil {
           return nil
       }
       if n, ok := baseType(t).(*types.Named); ok {
           return n.Obj()
       }
       return nil
   }
   ```
   - **Pass 1 (Collect Receiver Types):** For every `*ast.FuncDecl` `fn` in `files` where `fn.Recv != nil && len(fn.Recv.List) > 0`:
     if `obj := namedObject(info.TypeOf(fn.Recv.List[0].Type)); obj != nil && obj.Pkg() == pkg`, set `receiverObjs[obj] = true`.
   - This identifies every named type in `pkg` that declares at least one method (value receiver OR pointer receiver, non-generic OR generic).

4. **Pass 2A — Method Cross-Receiver Check (`cross_receiver_field`):**
   - For every `*ast.FuncDecl` `fn` where `fn.Recv != nil && len(fn.Recv.List) > 0 && fn.Body != nil`:
     - `ownerObj := namedObject(info.TypeOf(fn.Recv.List[0].Type))`
     - Walk `fn.Body` with `ast.Inspect` (which automatically descends into nested `*ast.FuncLit` closures and `go func()` goroutines!).
     - For every `*ast.SelectorExpr` `expr`:
       - Look up `sel := info.Selections[expr]`.
       - Flag a violation if and only if ALL FIVE conditions hold:
         1. `sel != nil && sel.Kind() == types.FieldVal` (covers reads `b.x`, writes `b.x = v`, compound assigns `b.x += v`, inc/dec `b.x++`, address-taking `&b.x`, map/slice indexing `b.m[k]`, and method calls on a private field `b.mu.Lock()` / `b.term.Write(...)`; does NOT flag method calls `b.info()` which have `types.MethodVal`).
         2. `sel.Obj() != nil && sel.Obj().Pkg() == pkg` (same package).
         3. `!sel.Obj().Exported()` (unexported/private field — pure exported DTO fields like `domain.Record.ID`, `mux.SpawnOptions.Title`, `render.Rect.W`, `vt.Cell.Rune` remain allowed).
         4. `targetObj := namedObject(sel.Recv())`; `targetObj != nil && receiverObjs[targetObj]` (`B` is a receiver type in `pkg`).
         5. `ownerObj != targetObj` (`B != A`; own-type access `(a *A)` -> `a.x` or `otherA.x` is allowed).
       - Emit `EncapsulationViolation`:
         - `File`: `filepath.ToSlash(relPath)`
         - `Line`: `fset.Position(expr.Pos()).Line`
         - `Rule`: `"cross_receiver_field"`
         - `Message`: `fmt.Sprintf("CROSS-RECEIVER ENCAPSULATION VIOLATION: %s.%s directly accesses private field %s.%s (use a method on %s)", ownerObj.Name(), fn.Name.Name, targetObj.Name(), expr.Sel.Name, targetObj.Name())`

5. **Pass 2B — Non-Constructor Free-Function Check (`free_func_private_field`):**
   - Closes the loophole of extracting `b.x = v` into a package-level helper `func helper(b *B)` (such as `terminateSession(sess *paneSession)` in `internal/mux/mux.go`).
   - For every `*ast.FuncDecl` `fn` where `fn.Recv == nil && fn.Body != nil`:
     - Build `constructedObjs := map[types.Object]bool{}` from `fn.Type.Results`: for every result field, if `obj := namedObject(info.TypeOf(res.Type)); obj != nil`, set `constructedObjs[obj] = true`.
       - Constructors like `New(opts Options) *App`, `vt.New(cols, rows int) *Terminal`, `newPaneSession(...) *paneSession`, and `newFormDropdown(...) *formDropdown` return the constructed type and are legitimately permitted to initialize its fields.
     - Walk `fn.Body` with `ast.Inspect`. For every `*ast.SelectorExpr` matching conditions (1)–(4) above where `!constructedObjs[targetObj]`:
       - Emit `EncapsulationViolation`:
         - `Rule`: `"free_func_private_field"`
         - `Message`: `fmt.Sprintf("FREE-FUNC ENCAPSULATION VIOLATION: func %s directly accesses private field %s.%s (move to a method on %s)", fn.Name.Name, targetObj.Name(), expr.Sel.Name, targetObj.Name())`

6. **Deterministic Ordering:**
   - Sort returned violations by `(File, Line, Rule, Message)`.

### 2.3 `TestStrictEncapsulationBoundaries` Wiring (`internal/archtest/architecture_test.go`)

```go
func TestStrictEncapsulationBoundaries(t *testing.T) {
	rootDir := os.Getenv("BRIGHT_ARCHTEST_ROOT")
	var registry map[string][]string
	if rootDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			t.Fatalf("getwd: %v", err)
		}
		rootDir = filepath.Clean(filepath.Join(wd, "..", ".."))
		registry = StatefulStructs()
	} else if raw := os.Getenv("BRIGHT_ARCHTEST_STATEFUL"); raw != "" {
		registry = ParseStatefulSpec(raw)
	}

	structViolations, err := CheckStatefulStructs(rootDir, registry)
	if err != nil {
		t.Fatalf("check stateful structs: %v", err)
	}
	crossViolations, err := CheckCrossReceiverAccess(rootDir)
	if err != nil {
		t.Fatalf("check cross-receiver access: %v", err)
	}
	for _, v := range append(structViolations, crossViolations...) {
		t.Errorf("%s:%d [%s] %s", v.File, v.Line, v.Rule, v.Message)
	}
}
```

---

## 3. Subtask 2 (`task-1c52e215`): Stateful Subsystem Struct Registry & No-Embedding Ban

### 3.1 API & Data Contract (`internal/archtest/stateful_structs.go`)

```go
package archtest

type EncapsulationViolation struct {
	File    string
	Line    int
	Rule    string // "missing_struct" | "exported_field" | "struct_embedding" | "cross_receiver_field" | "free_func_private_field"
	Message string
}

func StatefulStructs() map[string][]string
func ParseStatefulSpec(raw string) map[string][]string
func CheckStatefulStructs(rootDir string, registry map[string][]string) ([]EncapsulationViolation, error)
```

### 3.2 Complete Registry of 20 Stateful Subsystem Structs (17 Files)

| File (Repo-Relative) | Watched Stateful Struct(s) | Status |
|---|---|---|
| `internal/store/store.go` | `Store` | Existing |
| `internal/catalog/catalog.go` | `Catalog` | Existing |
| `internal/keymap/keymap.go` | `Resolver` | Existing |
| `internal/vt/terminal.go` | `Terminal` | Existing |
| `internal/mux/mux.go` | `Multiplexer`, `paneSession` | Existing |
| `internal/pipeline/engine.go` | `Engine` | Existing |
| `internal/signals/extractor.go` | `Extractor` | Existing |
| `internal/scheduler/engine.go` | `Engine` | Existing |
| `internal/dispatch/dispatcher.go` | `Dispatcher` | Existing |
| `internal/render/screen.go` | `Screen` | Existing |
| `internal/textedit/buffer.go` | `Buffer` | Existing |
| `internal/cli/cli.go` | `Runner` | Existing |
| `internal/mcp/server.go` | `Server` | Existing |
| `internal/app/app.go` | `App` | Existing |
| `internal/app/state.go` | `uiState`, `dataCache` | Expanded (`+dataCache`) |
| `internal/app/form.go` | `recordForm`, `formDropdown` | Added |
| `internal/app/forms.go` | `formDraft` | Added |

### 3.3 Exact Enforcement Rules in `CheckStatefulStructs`

1. **Registry Pass (when `len(registry) > 0`):**
   - For every `(relPath, structNames)` in `registry` (sorted by `relPath`):
     - Parse `filepath.Join(rootDir, filepath.FromSlash(relPath))`. Return error if file cannot be parsed.
     - For each watched `structName`:
       - If not found as a `*ast.TypeSpec` with `*ast.StructType`: emit `Rule: "missing_struct"`.
       - For every `*ast.Field` in `st.Fields.List`:
         - If `len(field.Names) == 0`: emit `Rule: "struct_embedding"`, `Message: fmt.Sprintf("EMBEDDING VIOLATION: %s.%s uses anonymous struct embedding %q; use an explicit private field", relPath, structName, exprString(field.Type))`.
         - For every `ident` in `field.Names`: if `ident.IsExported()`: emit `Rule: "exported_field"`, `Message: fmt.Sprintf("ENCAPSULATION VIOLATION: %s.%s exposes exported field %q", relPath, structName, ident.Name)`.

2. **Repo-Wide Stateful Embedding Ban Pass (always runs on `rootDir`):**
   - Walk all non-test `.go` files under `rootDir` (same dot-dir / `vendor` / `testdata` skip rule as `CheckCrossReceiverAccess`), grouped by package directory.
   - Collect `ptrRecvStructs[pkgDir][typeName] = true` for every `*ast.FuncDecl` whose receiver is a pointer (`*T` or `*T[...]`).
   - For every named `*ast.TypeSpec` (`st, ok := ts.Type.(*ast.StructType)`):
     - Determine if `st` has any anonymous field (`len(field.Names) == 0`). If not, continue.
     - Determine `isStateful`:
       - Listed in `registry[relFile]`, OR
       - Has at least one named unexported field (`!ident.IsExported()`), OR
       - `ptrRecvStructs[pkgDir][ts.Name.Name]` is `true`, OR
       - The embedded field type itself is an unexported identifier (e.g., `baseState`, `*paneState`) or a `sync.*` / `atomic.*` type (e.g., `sync.Mutex`, `sync.RWMutex`, `sync.Once`).
     - If `isStateful`: emit `Rule: "struct_embedding"` for every anonymous field (`len(field.Names) == 0`).
   - Deduplicate violations by `(File, Line, Rule, Message)` and sort deterministically by `(File, Line, Rule, Message)`.

3. **Explicit Non-Goals (Zero False Positives):**
   - Pure value/DTO structs with ONLY exported fields and zero pointer-receiver mutations (e.g., `domain.Record`, `domain.NounSchema`, `catalog.ActionSpec`, `mux.SpawnOptions`, `render.Rect`, `vt.Cell`) are NOT flagged by `exported_field`.
   - Error value types like `store.AmbiguousRefError` (exported inspection fields, zero embeddings) are NOT in `StatefulStructs()` and have zero embeddings, so they pass cleanly.
   - Named private fields (e.g., `mu sync.RWMutex`, `term *vt.Terminal`, `base *innerState`) are ALWAYS allowed — only anonymous embedding (`len(field.Names) == 0`) is banned.

---

## 4. Subtask 3 (`task-3225cf4e`): Refactoring Flagged Same-Package Direct Field Accesses

### 4.1 `internal/mux/mux.go` — Complete `paneSession` Encapsulation (58 Violations -> 0)

Move all direct reads/writes of `paneSession` fields out of `Multiplexer` methods and out of free function `terminateSession` into cohesive lifecycle methods on `*paneSession`:

| Method / Constructor on `paneSession` | Responsibility (Replaces Direct Access In) |
|---|---|
| `newPaneSession(opts SpawnOptions, cmdStr string, cmd *exec.Cmd, ptmx *os.File) *paneSession` | Constructs `paneSession`, initializes `vt.New(opts.Cols, opts.Rows)`, wires `sess.term.SetReplyHandler(sess.replyToPTY)` (`Multiplexer.Spawn`) |
| `(s *paneSession) paneID() string` | Returns immutable `s.id` (`readLoop`, `waitLoop`, `monitorLoop`) |
| `(s *paneSession) replyToPTY(reply []byte)` | Thread-safe write of VT100 DSR/DA/OSC replies to `s.ptmx` while `s.alive` (`Multiplexer.Spawn` closure) |
| `(s *paneSession) write(data []byte) error` | Acquires `s.mu.RLock()`, validates `s.alive && s.ptmx != nil` (else `errors.New("pane is not running")`), writes `data` (`Multiplexer.Write`) |
| `(s *paneSession) resize(cols, rows int)` | Acquires `s.mu.Lock()`, skips no-op size, updates `s.cols`/`s.rows`, resizes `s.term` and kernel PTY (`Multiplexer.Resize`) |
| `(s *paneSession) terminate()` | Replaces free function `terminateSession(sess *paneSession)`: marks `s.alive = false`, closes/nils `s.ptmx`, signals process group `SIGHUP`/`SIGTERM` + 150ms `SIGKILL` (`Multiplexer.Stop`, `Multiplexer.Close`) |
| `(s *paneSession) snapshotCells(dst []vt.Cell) vt.Snapshot` | Delegates to `s.term.Snapshot(dst)` (`Multiplexer.SnapshotCells`) |
| `(s *paneSession) snapshotText() string` | Delegates to `s.term.PlainText()` (`Multiplexer.SnapshotText`) |
| `(s *paneSession) recentLines(n int) []string` | Delegates to `s.term.RecentLines(n)` (`Multiplexer.RecentLines`) |
| `(s *paneSession) readLoop(ptmx *os.File, onDirty func(string))` | Background 32KB PTY read loop, feeds `s.term.Write`, updates `s.lastOutput`/`s.needsInput` under `s.mu.Lock()`, fires `onDirty(s.id)` (`Multiplexer.readLoop`) |
| `(s *paneSession) waitLoop(onExit func(*paneSession))` | Waits on `s.cmd.Wait()`, updates `s.alive`/`s.exitCode`, closes `s.ptmx` under `s.mu.Lock()`, invokes `onExit(s)` (`Multiplexer.waitLoop`) |
| `(s *paneSession) pollStateChange() (info PaneInfo, plainText string, statusChanged bool, shouldNotify bool)` | Atomically checks status/epoch delta against `s.lastStatus`/`s.lastScanEp`, returns snapshot + text (`Multiplexer.monitorLoop`) |
| `(s *paneSession) captureStateChange() (info PaneInfo, plainText string)` | Records current status + epoch under `s.mu.Lock()`, returns `(info, s.term.PlainText())` (`Multiplexer.notifyStateChange`) |
| `(s *paneSession) info() PaneInfo` | Existing immutable `PaneInfo` snapshot method (unchanged semantics) |

- Delete free function `terminateSession(sess *paneSession)`.
- Add private `Multiplexer.onSessionExit(sess *paneSession)` callback calling `m.fireDirty(sess.paneID())` and `m.notifyStateChange(sess)`.
- **Locking invariant preserved:** `Multiplexer.mu` is NEVER held while acquiring `paneSession.mu`, and `paneSession.mu` is NEVER held across blocking PTY/VT calls or callbacks.

### 4.2 `internal/app` — Complete `formDropdown` Encapsulation (63 Violations -> 0)

Keep all 11 unexported field names of `formDropdown` unchanged (`fieldIdx`, `title`, `multiSelect`, `allowCreate`, `items`, `selected`, `buf`, `idx`, `insertMode`, `onConfirm`, `onCancel`) so untouched white-box tests in `internal/app/app_test.go` and `pickers_forms_test.go` compile and pass verbatim. Add constructor and cohesive methods in `internal/app/form.go`:

| Constructor / Method on `formDropdown` | Responsibility (Replaces Direct Access In) |
|---|---|
| `newFormDropdown(fieldIdx int, title string, multiSelect, allowCreate bool, items []pickerItem, selected map[string]bool, startIdx int, onConfirm func([]string), onCancel func()) *formDropdown` | Safe constructor (guarantees non-nil `selected` map, `buf: textedit.New("")`, `insertMode: true`, clamped `idx`) (`form.go:openFormDropdown`, `tags.go:openTagMultiPicker`) |
| `(d *formDropdown) titleText() string` | Header title (`form.go:drawFormDropdown`) |
| `(d *formDropdown) isMultiSelect() bool` | Multi-select mode query (`form.go:drawFormDropdown`, `handleFormDropdownKey`) |
| `(d *formDropdown) isInsertMode() bool` | Filter vs Normal mode query (`form.go:drawFormDropdown`, `handleFormDropdownKey`) |
| `(d *formDropdown) fieldIndex() int` | Target `recordForm.fields` index (`form.go:handleFormDropdownKey`) |
| `(d *formDropdown) filterBuffer() *textedit.Buffer` | Returns `d.buf` for Readline input routing & rendering (`form.go:drawFormDropdown`, `motions.go:inputBuffer`, `afterInput`, `applyReadline`) |
| `(d *formDropdown) filtered() []pickerItem` | Existing fuzzy filter + `+ Create #tag` synthesis (unchanged) |
| `(d *formDropdown) itemCount() int` | Returns `len(d.filtered())` (`motions.go:motionTarget`) |
| `(d *formDropdown) cursor() int` | Clamps and returns `d.idx` against `len(d.filtered())` (`form.go:drawFormDropdown`, `motions.go:motionTarget`) |
| `(d *formDropdown) setCursor(idx int)` | Clamps and sets `d.idx` (`motions.go:motionTarget`, `form.go:handleFormDropdownKey`) |
| `(d *formDropdown) resetCursor()` | Sets `d.idx = 0` (`motions.go:afterInput`) |
| `(d *formDropdown) stepCursor(delta int)` | Advances `d.idx` clamped to `len(d.filtered())` (`form.go:handleFormDropdownKey`) |
| `(d *formDropdown) isSelected(id string) bool` | Reports `d.selected[id]` (`form.go:drawFormDropdown`) |
| `(d *formDropdown) selectedIDs() []string` | Collects all selected IDs in `d.items` order (`form.go:handleFormDropdownKey`, `forms.go:structuredKey`) |
| `(d *formDropdown) relabelItems(fn func([]pickerItem))` | Passes `d.items` slice to relabeler without exposing field (`forms.go:structuredKey`) |
| `(d *formDropdown) enterInsertMode()` / `exitInsertMode()` | Toggles `d.insertMode` (clamping `d.buf.ClampNormal()` on exit) (`form.go:handleFormDropdownKey`) |
| `(d *formDropdown) toggleCurrent() bool` | Handles `space`/`tab` toggle and inline `__create__:<tag>` append+select+buffer-clear (`form.go:handleFormDropdownKey`) |
| `(d *formDropdown) confirmCurrent() (createdTag bool, multiChosen []string, singlePicked string, ok bool)` | Handles `enter`: creates inline tag if `__create__:` highlighted, else returns multi-selected slice or single picked ID (`form.go:handleFormDropdownKey`) |
| `(d *formDropdown) handleFilterReadline(k keymap.Key) bool` | Runs `d.buf.HandleReadline(k)` and resets `d.idx = 0` on edit (`form.go:handleFormDropdownKey`) |
| `(d *formDropdown) confirmCallback() func([]string)` / `cancelCallback() func()` | Returns `d.onConfirm` / `d.onCancel` (`form.go:handleFormDropdownKey`) |

### 4.3 `motionTarget` Cursor Accessor (`internal/app/motions.go`, `internal/app/state.go`)

Eliminate `&u.form.dropdown.idx` raw field pointer exposure while keeping `motionTarget` a passive descriptor struct (0 methods):

```go
type motionTarget struct {
	index            *int
	get              func() int
	set              func(int)
	size, rows, cols int
}

func motionTargetHasCursor(t motionTarget) bool {
	return t.index != nil || (t.get != nil && t.set != nil)
}

func motionTargetPos(t motionTarget) int {
	if t.get != nil {
		return t.get()
	}
	if t.index != nil {
		return *t.index
	}
	return 0
}
```

- In `App.motionTarget` (`internal/app/motions.go`): when `u.form.dropdown != nil`, construct `motionTarget{get: dd.cursor, set: dd.setCursor, size: dd.itemCount(), rows: max(1, boxH-6), cols: 1}`.
- In `App.moveCursor`, `App.selectIndex`, `App.applyMotion` (`internal/app/motions.go`) and `App.currentFacts` (`internal/app/state.go`): replace `t.index != nil` / `*t.index` with `motionTargetHasCursor(t)` / `motionTargetPos(t)`, and in `selectIndex` write via `if t.set != nil { t.set(clamped) } else { *t.index = clamped }`.

---

## 5. End-to-End Wiring Map

```mermaid
flowchart LR
    subgraph GATE["Static Architecture Gate (internal/archtest)"]
        TEST["TestStrictEncapsulationBoundaries\n(architecture_test.go)"]
        STATEFUL["CheckStatefulStructs\n(stateful_structs.go)"]
        XRECV["CheckCrossReceiverAccess\n(cross_receiver.go)"]
        CONTRACT["Step 2 Locked Contract\n(encapsulation_contract_test.go)"]
    end

    subgraph MUX["Multiplexer Subsystem (internal/mux)"]
        M["Multiplexer\n(Spawn / Write / Resize / Stop / Close / Monitor)"]
        PS["paneSession\n(newPaneSession / write / resize / terminate /\nreadLoop / waitLoop / pollStateChange / info)"]
    end

    subgraph APP["TUI Form & Motion Subsystem (internal/app)"]
        A["App\n(form.go / forms.go / motions.go / state.go / tags.go)"]
        MT["motionTarget\n(get / set closures)"]
        DD["formDropdown\n(newFormDropdown / cursor / setCursor /\nfiltered / toggleCurrent / confirmCurrent)"]
    end

    CONTRACT -->|"re-execs with\nBRIGHT_ARCHTEST_ROOT"| TEST
    TEST -->|"Rule 1 & 2:\n0 exported fields +\n0 anonymous embedding"| STATEFUL
    TEST -->|"Rule 3:\ngo/types FieldVal\ncross-receiver & free-func"| XRECV

    STATEFUL -.->|"audits 20 structs\n+ all stateful structs"| MUX
    STATEFUL -.->|"audits 20 structs\n+ all stateful structs"| APP
    XRECV -.->|"audits all non-test\npackages"| MUX
    XRECV -.->|"audits all non-test\npackages"| APP

    M -->|"methods only\n(0 field accesses)"| PS
    A -->|"methods only\n(0 field accesses)"| DD
    A --> MT
    MT -->|"dd.cursor / dd.setCursor"| DD
```

| Layer | File(s) | Exact Responsibility |
|---|---|---|
| Static Gate — Structs & Embedding | `internal/archtest/stateful_structs.go` | Defines `EncapsulationViolation`, 20-struct `StatefulStructs()` registry, `ParseStatefulSpec()`, and `CheckStatefulStructs()` enforcing zero exported fields + repo-wide no-embedding on stateful structs |
| Static Gate — `go/types` Cross-Receiver | `internal/archtest/cross_receiver.go` | Type-checks every non-test Go package with `go/types`, flagging cross-receiver private field reads/writes (`cross_receiver_field`) and non-constructor free-function private field accesses (`free_func_private_field`) |
| Static Gate — Runner | `internal/archtest/architecture_test.go` | Runs both checks in `TestStrictEncapsulationBoundaries` against repo root (or `BRIGHT_ARCHTEST_ROOT` + `BRIGHT_ARCHTEST_STATEFUL` for fixture tests) |
| Multiplexer Boundary | `internal/mux/mux.go` | Isolates all `paneSession` mutex, PTY FD, `vt.Terminal`, process lifecycle, and state-scan fields behind `*paneSession` methods |
| App Dropdown & Motion Boundary | `internal/app/form.go`, `forms.go`, `motions.go`, `state.go`, `tags.go` | Isolates all `formDropdown` fields behind `*formDropdown` methods; routes counted Vim motions & `currentFacts()` through `motionTarget.get`/`set` closures |
| Locked Step 2 Contract Tests | `internal/archtest/encapsulation_contract_test.go`, `internal/mux/session_boundary_test.go`, `internal/app/dropdown_boundary_test.go` | Deterministic RED->GREEN behavioral & static verification of all rules, fixtures, PTY lifecycle, and dropdown UI states |

---

## 6. All UI States (`empty`, `loading`, `populated`, `error`, `esc`)

| State | Exact Behavior & Visual Contract Across `formDropdown`, `paneSession` & Static Gate |
|---|---|
| **`empty`** | **1) Empty `formDropdown` (0 items OR filter matches 0 items):** `dd.filtered()` returns empty slice; `dd.cursor()` returns `0`; `dd.itemCount()` returns `0`; `currentFacts()` projects `Facts.Empty == true`, `Facts.AtTop == true`, `Facts.AtBottom == true`; `drawFormDropdown` renders `"No matching options."` in `pal.Muted` italic. Pressing `enter`, `space`, `tab`, `j`, `k`, `3j`, `G`, `gg` is a safe no-op (zero panics, zero index out-of-range). When `allowCreate == true` and normalized filter query is non-empty, `dd.filtered()` still synthesizes the `"+ Create #<tag>"` row cleanly.<br>**2) Empty `Multiplexer` (0 live panes):** `List()` returns empty slice; `StopAll()` is a safe no-op.<br>**3) Empty fixture directory passed to `CheckCrossReceiverAccess` / `CheckStatefulStructs(dir, nil)`:** returns 0 violations and `nil` error cleanly. |
| **`loading`** | **1) Opening `formDropdown` (`openFormDropdown` / `openTagMultiPicker` / `structuredKey`):** hydrates option items from cache/store synchronously before first render; `newFormDropdown` guarantees non-nil `selected` map, initialized `buf`, `insertMode == true`, and valid clamped `idx` on frame 0.<br>**2) Freshly spawned `mux.paneSession` (before first PTY byte arrives):** `sess.info()` returns valid `PaneInfo{Status: "running", Alive: true}` and `sess.snapshotCells` / `sess.snapshotText` return clean empty VT100 snapshots with zero race conditions under `-race`. |
| **`populated`** | **1) `formDropdown` single-select & multi-select:** renders title (+ `(multi-select)`), `FILTER` (`pal.Emerald`) or `NORMAL` (`pal.Cyan`) badge, `> <query>` Readline buffer with cursor in `FILTER`, `[✓]`/`[ ]` or `●`/`○` indicators, scrolled list window, and contextual footer hints. Supports Readline editing (`ctrl+a/e/w/u/k/n/p`) in `FILTER`, `space`/`tab` toggle and live `+ Create #<tag>` insertion in multi-select, counted Vim motions (`3j`, `2k`, `G`, `gg`, `ctrl+d/u`) in `NORMAL` via `motionTarget.get`/`set`, and `enter` confirmation.<br>**2) Active `paneSession`:** streams PTY output via `sess.readLoop`, answers VT100 DSR/DA/OSC queries via `sess.replyToPTY`, resizes both VT grid and kernel PTY via `sess.resize`, detects `needs_input`/`idle`/`running`/`exited` via `sess.pollStateChange` / `sess.info`. |
| **`error`** | **1) `mux.paneSession` error paths:** `Write` on an exited/closed pane returns `errors.New("pane is not running")` without panicking or double-closing FD; `Get`/`Write`/`Resize`/`Stop`/`Close`/`Snapshot*` on unknown `paneID` return `"pane %q not found"`; `Resize` with `cols < 10 || rows < 4` is a safe no-op.<br>**2) `formDropdown` error paths:** `commitFormFieldValue` failure sets `statusIsErr = true` with error message without panicking; `nil` `onConfirm` / `onCancel` callbacks degrade safely.<br>**3) Static gate error paths:** invalid Go syntax or unreadable `rootDir` returns non-nil `error` (causes `t.Fatalf`); missing registered struct, exported field, anonymous struct embedding, cross-receiver private field access, or non-constructor free-function private field access emits exact `file:line [rule] message` failure via `t.Errorf`. |
| **`esc`** | **1) `formDropdown` in `FILTER` (`isInsertMode() == true`):** 1st `esc` calls `dd.exitInsertMode()`, sets `a.ui.overlayInsert = false`, clamps filter cursor — keeps dropdown open in `NORMAL` mode.<br>**2) `formDropdown` in `NORMAL` (`isInsertMode() == false`):** if `vimCount > 0 || keymap.Pending() != ""`, cancels pending count/chord and keeps dropdown open; otherwise closes dropdown (`f.dropdown = nil`, `overlayInsert = false`) and invokes `dd.cancelCallback()` if non-nil (for standalone `#` tag picker, closes `overlayForm` cleanly; for nested record-form dropdown, returns directly to parent `recordForm` with all other fields intact!).<br>**3) Modal isolation:** `[` and `]` inside `formDropdown` (both `FILTER` and `NORMAL`) NEVER switch the background workspace page. |

---

## 7. Observable Acceptance Criteria

Every criterion below is deterministic and directly verified by Step 2 locked tests (`lockedFiles[]`) and the existing regression suite:

1. **AC-1 (`go/types` Cross-Receiver Private Field Read & Write Detection — `task-655d723b`):**
   - Running `TestStrictEncapsulationBoundaries` against a `t.TempDir()` fixture (`BRIGHT_ARCHTEST_ROOT`) where method `(*A).ReadB` reads `b.secret` of same-package receiver type `B` **FAILS** with `cross_receiver_field` naming `A`, `B`, and `secret`.
   - Running against a fixture where method `(*A).WriteB` mutates `b.secret = 1`, `b.secret++`, or takes `&b.secret` (including inside a closure/goroutine in `(*A)`) **FAILS** with `cross_receiver_field`.
   - Running against a fixture where a non-constructor free function `func mutate(b *B) { b.secret = 1 }` accesses `b.secret` **FAILS** with `free_func_private_field`.
   - Running against fixtures with (a) method-only boundary `b.Secret()`, (b) own-type access `(*A).Self` reading `a.x` or `otherA.x`, (c) constructor `func newB() *B { b := &B{}; b.secret = 1; return b }`, (d) exported DTO fields `dto.Name`, and (e) passive non-receiver helper structs **PASSES** with 0 violations.

2. **AC-2 (Anonymous Struct Embedding Ban on Stateful Structs — `task-1c52e215`):**
   - Running `TestStrictEncapsulationBoundaries` against a `t.TempDir()` fixture where a stateful struct embeds an anonymous field (e.g., `type Worker struct { sync.Mutex; count int }`, `type Worker struct { baseState; count int }`, or a pointer-receiver struct `type Svc struct { *Helper }`) **FAILS** with `struct_embedding`.
   - Running against a fixture where a registered struct (`BRIGHT_ARCHTEST_STATEFUL`) exposes an exported field **FAILS** with `exported_field`; if the registered struct is missing, it **FAILS** with `missing_struct`.
   - Running against a fixture using explicit named private fields (`type Worker struct { mu sync.Mutex; base baseState; count int }`) **PASSES** with 0 violations.
   - `StatefulStructs()` covers all **20** stateful subsystem structs across **17** files (original 16 + `dataCache`, `recordForm`, `formDropdown`, `formDraft`).

3. **AC-3 (Zero Same-Package Cross-Receiver Violations Across Entire `bright` Repo — `task-3225cf4e`):**
   - Running `TestStrictEncapsulationBoundaries` on the real `bright` repository (`BRIGHT_ARCHTEST_ROOT=""`) **PASSES** with **0** violations across all 16 non-test packages (`cmd/` + `internal/`).
   - Independent `go/types` audit in `internal/archtest/encapsulation_contract_test.go` confirms **0** direct accesses from `(*Multiplexer)` or free functions to `paneSession` private fields and **0** direct accesses from `(*App)` or free functions to `formDropdown` private fields.

4. **AC-4 (`internal/mux` Behavioral Parity & Race Safety — `task-3225cf4e`):**
   - `internal/mux/session_boundary_test.go` verifies real PTY spawn, live `Write` & `SendLine`, `Resize` (including `<10x4` no-op guard), `SnapshotCells` / `SnapshotText` / `RecentLines`, state-change callback firing on output & exit, `Stop` / `Close` termination, and `Write` returning error on exited pane — all clean under `go test -race`.

5. **AC-5 (`internal/app` `formDropdown` Behavioral & UI State Parity — `task-3225cf4e`):**
   - `internal/app/dropdown_boundary_test.go` verifies all 5 UI states on `formDropdown`:
     - **`empty`**: filtering to unmatched query shows `"No matching options."`, sets `Facts.Empty == true`, safe on `enter`/`space`/`j`/`k`/`3j`/`G`.
     - **`loading`**: opening dropdown on single-select (`recordForm` enum/ref) and multi-select (`#` tag picker) hydrates items immediately with `FILTER` active.
     - **`populated`**: typing filter + `ctrl+n`/`ctrl+p`, `esc` to `NORMAL` + counted Vim motions (`2j`, `G`, `gg`) via `motionTarget`, `space`/`tab` toggle, inline `+ Create #<tag>` creation, and `enter` commit.
     - **`error`**: unknown/failed actions or empty selection never panic.
     - **`esc`**: 1st `esc` exits `FILTER -> NORMAL` (keeps dropdown open); 2nd `esc` cancels dropdown and returns cleanly to parent `recordForm` (or closes standalone `#` tag picker); `[` and `]` never switch background page.

6. **AC-6 (Step 2 Red -> Step 3 Green Determinism):**
   - Every test in `lockedFiles[]` (`encapsulation_contract_test.go`, `session_boundary_test.go`, `dropdown_boundary_test.go`) compiles cleanly before Step 3; `encapsulation_contract_test.go` fails RED before Step 3 and passes 100% GREEN after Step 3 with zero edits to `lockedFiles[]`.

7. **AC-7 (Full Regression & Hygiene Suite):**
   - `go vet ./...` passes with zero warnings.
   - `go test -race -count=1 ./...` passes 100% across all packages, including `TestStrictEncapsulationBoundaries`, `TestSurfaceParity`, `TestNoBindingClashes`, `TestPageSwitchBindingHygiene`, `TestExclusiveFocusColor`, `TestReferenceParamsDeclareTheirTarget`, `TestNoRawSyntaxPromptsInApp`, `TestAppAllSevenPagesOverlaysAndZeroLagPerf`, and all `internal/app`, `internal/mux`, `internal/store`, `internal/cli`, `internal/dispatch` suites.
