package archtest

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
)

type EncapsulationViolation struct {
	File    string
	Line    int
	Rule    string
	Message string
	Struct  string // owner of the private field, for access violations
}

func sortViolations(v []EncapsulationViolation) {
	slices.SortFunc(v, func(a, b EncapsulationViolation) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Message, b.Message))
	})
}

// StatefulStructs includes state holders even when they have no methods.
func StatefulStructs() map[string][]string {
	return map[string][]string{
		"internal/app/dots.go":                       {"DotStrip"},
		"internal/store/store.go":                    {"Store"},
		"internal/store/mirror.go":                   {"Mirror", "storedRow", "storedLink"},
		"internal/store/changes.go":                  {"changeLog", "touch"},
		"internal/catalog/catalog.go":                {"Catalog"},
		"internal/keymap/keymap.go":                  {"Resolver"},
		"internal/vt/terminal.go":                    {"Terminal"},
		"internal/mux/mux.go":                        {"Multiplexer", "paneSession"},
		"internal/dispatch/courier.go":               {"Courier"},
		"internal/dispatch/message_checker.go":       {"messageChecker"},
		"internal/dispatch/check_ins.go":             {"checkInKeeper"},
		"internal/dispatch/main_folder.go":           {"mainFolderKeeper"},
		"internal/dispatch/topic_sorter.go":          {"topicSorter"},
		"internal/dispatch/turn_summary.go":          {"turnSummarizer"},
		"internal/mux/input_box.go":                  {"inputBox"},
		"internal/mux/keyboard.go":                   {"paneKeys"},
		"internal/mux/gone.go":                       {"leaving"},
		"internal/vt/keyboard.go":                    {"keyboard", "answers"},
		"internal/mux/deliver.go":                    {"attendance"},
		"internal/daemon/server.go":                  {"Server"},
		"internal/daemon/client.go":                  {"Client"},
		"internal/pipeline/engine.go":                {"Engine"},
		"internal/signals/extractor.go":              {"Extractor"},
		"internal/scheduler/engine.go":               {"Engine"},
		"internal/runlayer/client.go":                {"Client"},
		"internal/gittrack/tracker.go":               {"Tracker", "worker"},
		"internal/gittrack/trace.go":                 {"Listener"},
		"internal/gittrack/reconcile.go":             {"Reconciler", "repoRun"},
		"internal/gittrack/links.go":                 {"linker"},
		"internal/gittrack/graph_cache.go":           {"Graphs", "graphEntry"},
		"internal/domain/commit_graph.go":            {"CommitGraph"},
		"internal/domain/register.go":                {"RegisterBank"},
		"internal/page/branches/walker.go":           {"Walker"},
		"internal/page/branches/layout.go":           {"Layout"},
		"internal/daemon/git_tracking.go":            {"gitWatch"},
		"internal/dispatch/dispatcher.go":            {"Dispatcher"},
		"internal/setup/trust.go":                    {"Trust"},
		"internal/render/screen.go":                  {"Screen"},
		"internal/textedit/buffer.go":                {"Buffer"},
		"internal/cli/cli.go":                        {"Runner"},
		"internal/mcp/server.go":                     {"Server"},
		"internal/app/app.go":                        {"App"},
		"internal/app/about_upgrade.go":              {"aboutState"},
		"internal/app/copy_mode.go":                  {"copyModeState"},
		"internal/app/term_viewports.go":             {"termViewportState"},
		"internal/app/replay_host.go":                {"replayHost"},
		"internal/app/state.go":                      {"uiState", "dataCache"},
		"internal/cache/epoch_cache.go":              {"EpochCache"},
		"internal/cache/entry.go":                    {"entry", "flight"},
		"internal/app/frame_clock.go":                {"frameClock"},
		"internal/app/page_host.go":                  {"pageHost"},
		"internal/app/page_reads.go":                 {"pageReads"},
		"internal/app/record_versions.go":            {"recordVersions"},
		"internal/app/page_tabs.go":                  {"pageTabs"},
		"internal/app/decision_news.go":              {"decisionNews"},
		"internal/app/update_badge.go":               {"brandBadge", "updateWatch"},
		"internal/app/side_tabs.go":                  {"sideTabs"},
		"internal/app/page_order.go":                 {"pageMoves"},
		"internal/app/helpers_host.go":               {"helpersHost"},
		"internal/app/runs_host.go":                  {"runsHost"},
		"internal/dispatch/ai_plan.go":               {"planAnswers"},
		"internal/page/helpers/helpers.go":           {"Page"},
		"internal/page/releases/releases.go":         {"Page"},
		"internal/page/onerelease/onerelease.go":     {"Page"},
		"internal/page/releasebook/book.go":          {"Book"},
		"internal/page/activity/activity.go":         {"Page"},
		"internal/page/agents/agents.go":             {"Page"},
		"internal/page/composer/composer.go":         {"Box"},
		"internal/page/custom/custom.go":             {"Page"},
		"internal/page/diff/diff.go":                 {"Page"},
		"internal/page/files/files.go":               {"Page"},
		"internal/page/files/state.go":               {"pickerState"},
		"internal/page/prompts/prompts.go":           {"Page"},
		"internal/page/replay/replay.go":             {"Page"},
		"internal/page/replay/model.go":              {"replayStep", "replaySession"},
		"internal/page/replay/dots.go":               {"dotStepper"},
		"internal/app/record_find.go":                {"recordFinder"},
		"internal/page/config/config.go":             {"Page"},
		"internal/page/confirm/confirm.go":           {"Dialog"},
		"internal/page/data/data.go":                 {"Page"},
		"internal/page/feed/feed.go":                 {"Page"},
		"internal/page/feed/modal.go":                {"Card"},
		"internal/page/feed/turn_groups.go":          {"turnGroups", "paneScan"},
		"internal/page/searchbox/searchbox.go":       {"Box"},
		"internal/page/list/list.go":                 {"List"},
		"internal/page/focus/focus.go":               {"Page"},
		"internal/page/focus/preview.go":             {"Preview"},
		"internal/page/form/dropdown.go":             {"Dropdown"},
		"internal/page/form/form.go":                 {"Page"},
		"internal/page/form/launch.go":               {"Launch"},
		"internal/page/input/input.go":               {"Page"},
		"internal/page/picker/picker.go":             {"Page"},
		"internal/page/pipelines/pipelines.go":       {"Page"},
		"internal/page/questions/questions.go":       {"Page"},
		"internal/page/reply/reply.go":               {"Box"},
		"internal/page/schedules/schedules.go":       {"Page"},
		"internal/page/show/show.go":                 {"Page"},
		"internal/page/navstage/navstage.go":         {"Rail"},
		"internal/view/view.go":                      {"View"},
		"internal/view/bound.go":                     {"Bound"},
		"internal/page/tasks/active_view.go":         {"activeView"},
		"internal/page/tasks/board.go":               {"board"},
		"internal/page/tasks/outline_scroll.go":      {"outlineScroll"},
		"internal/page/tasks/screens.go":             {"screens"},
		"internal/page/tasks/tasks.go":               {"Page"},
		"internal/page/today/today.go":               {"Page", "board"},
		"internal/page/checklists/checklists.go":     {"Page"},
		"internal/page/checklists/outline_scroll.go": {"outlineScroll"},
		"internal/app/pane_queue.go":                 {"paneQueue"},
		"internal/page/messages/messages.go":         {"Page"},
		"internal/app/dialogs.go":                    {"dialog", "dialogStack"},
		"internal/app/indicators_modal.go":           {"indicatorsModalPage"},
		"internal/app/prototype_shelf.go":            {"prototypesPage", "prototypeShelf", "prototypeSlot"},

		"internal/page/coordination/coordination.go": {"Page"},
		"internal/page/checkouts/trees.go":           {"Trees"},
		"internal/page/checkouts/repos.go":           {"Repos"},
		"internal/page/checkouts/checkouts.go":       {"source"},
		"internal/page/checkouts/dirty.go":           {"Dirty"},
		"internal/page/filelist/filelist.go":         {"List"},
		"internal/page/filelist/diff.go":             {"DiffView"},
		"internal/app/out_in_host.go":                {"outInHost"},
		"internal/page/releasebook/places.go":        {"Places"},
		"internal/app/dirty_host.go":                 {"dirtyHost"},
		"internal/app/queues_host.go":                {"queuesHost"},
		"internal/page/queues/queues.go":             {"Page"},
		"internal/app/branches_host.go":              {"branchesHost"},
		"internal/page/branches/page.go":             {"Page"},
		"internal/page/branches/tree.go":             {"picture"},
		"internal/app/background_read.go":            {"backgroundRead"},
		"internal/app/action_run.go":                 {"actionRun", "windowCalls"},
		"internal/app/registers.go":                  {"registerState"},
		"internal/app/input_prefixes.go":             {"inputPrefixState"},
		"internal/app/input_triggers.go":             {"inputTriggerState"},
		"internal/coordination/coordination.go":      {"Records"},
		"internal/coordination/whereabouts.go":       {"Whereabouts", "talk"},
		"internal/transcript/steps.go":               {"workLog"},
		"internal/page/whatsnew/whatsnew.go":         {"Page"},
		"internal/app/whatsnew_host.go":              {"stepsStrip"},
		"internal/page/bypane/bypane.go":             {"Page"},
		"internal/page/prs/prs.go":                   {"Page"},
		"internal/page/noise/noise.go":               {"Page"},
		"internal/page/readlog/readlog.go":           {"Log"},
		"internal/app/prs_host.go":                   {"pullsHost"},
		"internal/app/pull_host.go":                  {"pullHost"},
		"internal/page/pull/pull.go":                 {"Page"},
		"internal/watch/watch.go":                    {"Watcher"},
		"internal/watch/github/github.go":            {"Source"},
		"internal/page/runs/runs.go":                 {"Page"},
		"internal/page/topics/topics.go":             {"Page"},
		"internal/page/talk/exchange.go":             {"Reader", "Senders"},
		"internal/page/talk/stack.go":                {"Stack", "Placed"},
		"internal/page/talk/topics.go":               {"Topics"},
		"internal/page/talk/fix.go":                  {"Fix"},
		"internal/page/asks/asks.go":                 {"side"},
		"internal/page/asks/decisions.go":            {"Decisions"},
		"internal/page/asks/mine.go":                 {"Mine"},
		"internal/app/record_home.go":                {"revealState"},
		"internal/page/nouns/nouns.go":               {"Page"},
		"internal/page/tags/tags.go":                 {"Page"},
		"internal/app/tags_host.go":                  {"tagUses"},
		"internal/page/result/result.go":             {"Page"},
		"internal/page/result/body.go":               {"body"},
		"internal/page/result/choice.go":             {"choice"},
		"internal/page/result/ask.go":                {"ask"},
		"internal/page/result/strip.go":              {"strip"},
		"internal/page/system/system.go":             {"Page"},
		"internal/app/system_host.go":                {"systemHost"},
		"internal/page/audio/audio.go":               {"Page"},
		"internal/page/audio/dictation.go":           {"DictationPage"},
		"internal/app/audio_host.go":                 {"audioHost"},
		"internal/audio/backend.go":                  {"Recorder", "Service"},
		"internal/audio/backend_darwin.go":           {"darwinBackend"},
		"internal/sysmon/monitor.go":                 {"Monitor"},
		"internal/dispatch/system.go":                {"systemDesk"},
		"internal/app/editor_host.go":                {"pageKeys"},
		"internal/modal/editor.go":                   {"Editor"},
		"internal/modal/text.go":                     {"document"},
		"internal/modal/clipboard.go":                {"clipboard"},
		"internal/modal/bindings.go":                 {"keyTable"},
		"internal/structdoc/json.go":                 {"JSON", "Node"},
		"internal/structdoc/table.go":                {"Table"},
		"internal/structdoc/markdown.go":             {"Outline"},
		"internal/page/editor/editor.go":             {"Page"},
		"internal/page/editor/file.go":               {"file"},
		"internal/page/editor/tree.go":               {"treeLens"},
		"internal/page/editor/sheet.go":              {"sheetLens"},
		"internal/page/editor/outline.go":            {"headLens"},
		"internal/page/editor/text.go":               {"textLens"},
		"internal/page/editor/preview.go":            {"previewLens"},
	}
}

// ParseStatefulSpec reads "a.go=One,Two;sub/b.go=Three".
func ParseStatefulSpec(raw string) map[string][]string {
	registry := map[string][]string{}
	for entry := range strings.SplitSeq(raw, ";") {
		path, names, ok := strings.Cut(entry, "=")
		path = strings.TrimSpace(path)
		if !ok || path == "" {
			continue
		}
		for name := range strings.SplitSeq(names, ",") {
			if name = strings.TrimSpace(name); name != "" {
				registry[path] = append(registry[path], name)
			}
		}
	}
	return registry
}

func uninstantiated(expr ast.Expr) ast.Expr {
	switch x := ast.Unparen(expr).(type) {
	case *ast.IndexExpr:
		return x.X
	case *ast.IndexListExpr:
		return x.X
	default:
		return x
	}
}

func pointerReceivers(files []*ast.File) map[string]bool {
	names := map[string]bool{}
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 {
				continue
			}
			if ptr, ok := ast.Unparen(fn.Recv.List[0].Type).(*ast.StarExpr); ok {
				if id, ok := uninstantiated(ptr.X).(*ast.Ident); ok {
					names[id.Name] = true
				}
			}
		}
	}
	return names
}

func hasState(st *ast.StructType) bool {
	for _, field := range st.Fields.List {
		for _, id := range field.Names {
			if !id.IsExported() {
				return true
			}
		}
		if len(field.Names) > 0 {
			continue
		}
		expr := field.Type
		if ptr, ok := expr.(*ast.StarExpr); ok {
			expr = ptr.X
		}
		switch typ := uninstantiated(expr).(type) {
		case *ast.Ident:
			if !typ.IsExported() {
				return true
			}
		case *ast.SelectorExpr:
			if pkg, ok := typ.X.(*ast.Ident); ok && (pkg.Name == "sync" || pkg.Name == "atomic") {
				return true
			}
		}
	}
	return false
}

// CheckStatefulStructs enforces privacy on registered structs and checks
// embedding on both registered and inferred state holders in one pass.
func CheckStatefulStructs(rootDir string, registry map[string][]string) ([]EncapsulationViolation, error) {
	var out []EncapsulationViolation
	seen := map[string]bool{}
	err := walkPackages(rootDir, func(dir string, fset *token.FileSet, files []*ast.File) {
		pointers := pointerReceivers(files)
		for _, file := range files {
			path := sourcePath(dir, fset, file)
			seen[path] = true
			found := map[string]bool{}
			for _, decl := range file.Decls {
				gen, ok := decl.(*ast.GenDecl)
				if !ok || gen.Tok != token.TYPE {
					continue
				}
				for _, spec := range gen.Specs {
					ts := spec.(*ast.TypeSpec)
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					name := ts.Name.Name
					found[name] = true
					registered := slices.Contains(registry[path], name)
					if !registered && !pointers[name] && !hasState(st) {
						continue
					}
					for _, field := range st.Fields.List {
						if len(field.Names) == 0 {
							msg := fmt.Sprintf("EMBEDDING VIOLATION: %s.%s uses anonymous struct embedding %q; use an explicit private field", path, name, types.ExprString(field.Type))
							out = append(out, EncapsulationViolation{File: path, Line: fset.Position(field.Pos()).Line, Rule: "struct_embedding", Message: msg})
						}
						if registered {
							for _, id := range field.Names {
								if id.IsExported() {
									msg := fmt.Sprintf("ENCAPSULATION VIOLATION: %s.%s exposes exported field %q", path, name, id.Name)
									out = append(out, EncapsulationViolation{File: path, Line: fset.Position(id.Pos()).Line, Rule: "exported_field", Message: msg})
								}
							}
						}
					}
				}
			}
			for _, name := range registry[path] {
				if !found[name] {
					out = append(out, EncapsulationViolation{File: path, Line: 1, Rule: "missing_struct", Message: fmt.Sprintf("expected struct %s in %s not found", name, path)})
				}
			}
		}
	})
	if err != nil {
		return nil, err
	}
	for _, path := range slices.Sorted(maps.Keys(registry)) {
		if !seen[path] {
			return nil, fmt.Errorf("registered file %s not found under %s", path, rootDir)
		}
	}
	sortViolations(out)
	return slices.Compact(out), nil
}
