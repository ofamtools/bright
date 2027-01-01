package setup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-agentkit/harnesses"
	"ofam.dev/o-hostkit/shortcuts"
)

const (
	markerBegin       = "<!-- mabuchii:begin -->"
	markerEnd         = "<!-- mabuchii:end -->"
	legacyMarkerBegin = "<!-- bright:begin -->"
	legacyMarkerEnd   = "<!-- bright:end -->"
)

// Options configures where setup writes skills, instruction markers, and sync state.
type Options struct {
	HomeDir     string
	StateDir    string
	MabuchiiBin string
	Force       bool
	AutoSync    bool           // the setting setup.auto_sync is on (opt-in)
	SkipHooks   bool           // the setting agent.hooks is off
	AgyHooks    bool           // install hooks for Antigravity too
	Shortcuts   shortcuts.Plan // the tagged Links, see Saved

	hookBin string // the mabu binary that hooks run; "" when this is not an installed one
}

// Report describes what Sync, Status, or Purge inspected or changed.
type Report struct {
	Synced           bool     `json:"synced"`
	Changed          bool     `json:"changed"`
	Hash             string   `json:"hash"`
	SkillFiles       []string `json:"skillFiles"`
	InstructionFiles []string `json:"instructionFiles"`
	SkippedSymlinks  []string `json:"skippedSymlinks,omitempty"`
	MCPServeCommand  string   `json:"mcpServeCommand"`

	Hooks     []HookReport     `json:"hooks,omitempty"`
	Shortcuts shortcuts.Report `json:"shortcuts"`
}

func resolveOpts(opts Options) Options {
	if opts.HomeDir == "" {
		opts.HomeDir, _ = os.UserHomeDir()
	}
	opts.Shortcuts.Home = opts.HomeDir
	if opts.StateDir == "" {
		opts.StateDir = filepath.Join(opts.HomeDir, ".local", "share", "mabuchii")
	}
	if opts.hookBin = opts.MabuchiiBin; opts.hookBin == "" {
		opts.hookBin = installedMabuchii(opts.HomeDir)
	}
	if opts.MabuchiiBin == "" {
		if exe, err := os.Executable(); err == nil && exe != "" {
			opts.MabuchiiBin = exe
		} else {
			opts.MabuchiiBin = "mabu"
		}
	}
	return opts
}

// ContentHash returns the SHA-256 digest of the embedded skill + pointer block.
func ContentHash() string {
	sum := sha256.Sum256([]byte(SkillMarkdown + "\n---\n" + PrimePointerBlock))
	return hex.EncodeToString(sum[:])
}

func skillTargets(home string) []string {
	out := []string{filepath.Join(home, ".agents", "skills", "mabuchii", "SKILL.md")}
	for _, rel := range harnesses.SkillDirs() {
		top, _, _ := strings.Cut(rel, "/")
		if st, err := os.Stat(filepath.Join(home, top)); err == nil && st.IsDir() {
			out = append(out, filepath.Join(home, filepath.FromSlash(rel), "SKILL.md"))
		}
	}
	return out
}

func instructionTargets(home string) []string {
	var out []string
	for _, rel := range harnesses.InstructionFiles() {
		p := filepath.Join(home, filepath.FromSlash(rel))
		if _, err := os.Lstat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func hashFilePath(stateDir string) string {
	return filepath.Join(stateDir, "setup.sha256")
}

// AutoSync performs a hash-gated sync on TUI startup / daemon upgrade when the
// user opted in via setup.auto_sync; it returns after the shortcuts when the current
// content hash is already synced. Links change without the hash, so missing shortcuts
// are made at each start.
// A test, development build, or fresh install with setup.auto_sync off only inspects
// status and never silently mutates agent config files.
func AutoSync(opts Options) (Report, error) {
	opts = resolveOpts(opts)
	if opts.hookBin == "" || buildinfo.Current().Version == "dev" || !opts.AutoSync {
		return Status(opts), nil
	}
	want := hooksHash(opts)
	if raw, err := os.ReadFile(hashFilePath(opts.StateDir)); err == nil && strings.TrimSpace(string(raw)) == want {
		// Verify primary skill file still exists before fast-returning.
		primary := filepath.Join(opts.HomeDir, ".agents", "skills", "mabuchii", "SKILL.md")
		if _, serr := os.Stat(primary); serr == nil {
			rep := status(opts)
			rep.Shortcuts = shortcuts.Make(opts.Shortcuts)
			rep.Changed = rep.Shortcuts.Created()
			return rep, nil
		}
	}
	return Sync(opts)
}

// Sync installs the embedded mabuchii SKILL.md into detected agent skill directories
// and upserts the compact `<!-- mabuchii:begin -->` pointer in regular global instruction files.
func Sync(opts Options) (Report, error) {
	opts = resolveOpts(opts)
	want := ContentHash()
	rep := Report{
		Hash:            want,
		MCPServeCommand: opts.MabuchiiBin + " mcp serve",
	}

	changed := false
	for _, path := range skillTargets(opts.HomeDir) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return rep, fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
		}
		existing, err := os.ReadFile(path)
		if opts.Force || err != nil || string(existing) != SkillMarkdown {
			if err := os.WriteFile(path, []byte(SkillMarkdown), 0o644); err != nil {
				return rep, fmt.Errorf("write %s: %w", path, err)
			}
			changed = true
		}
		rep.SkillFiles = append(rep.SkillFiles, path)
	}

	for _, path := range instructionTargets(opts.HomeDir) {
		fi, err := os.Lstat(path)
		if err != nil {
			continue
		}
		// Never silently mutate a symlinked dotfiles/git-tracked instruction file.
		if fi.Mode()&os.ModeSymlink != 0 {
			rep.SkippedSymlinks = append(rep.SkippedSymlinks, path)
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		updated, mod := upsertMarkerBlock(string(raw), PrimePointerBlock)
		if mod {
			if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
				return rep, fmt.Errorf("update %s: %w", path, err)
			}
			changed = true
		}
		rep.InstructionFiles = append(rep.InstructionFiles, path)
	}

	rep.Hooks = syncHooks(opts)
	refused := false
	for _, h := range rep.Hooks {
		changed = changed || h.Changed
		refused = refused || h.State == HooksRefused
	}

	// With a refused file the next start tries again.
	if err := os.MkdirAll(opts.StateDir, 0o755); err == nil && !refused {
		_ = os.WriteFile(hashFilePath(opts.StateDir), []byte(hooksHash(opts)+"\n"), 0o644)
	}
	rep.Shortcuts = shortcuts.Make(opts.Shortcuts)
	rep.Synced = true
	rep.Changed = changed || rep.Shortcuts.Created()
	return rep, nil
}

// Status reports current installation status without modifying any files.
func Status(opts Options) Report {
	opts = resolveOpts(opts)
	rep := status(opts)
	rep.Shortcuts = shortcuts.Look(opts.Shortcuts)
	return rep
}

// status is Status without the shortcuts, for opts that are resolved.
func status(opts Options) Report {
	want := ContentHash()
	rep := Report{
		Hash:            want,
		MCPServeCommand: opts.MabuchiiBin + " mcp serve",
	}
	allSkillsOK := true
	for _, path := range skillTargets(opts.HomeDir) {
		raw, err := os.ReadFile(path)
		if err == nil && string(raw) == SkillMarkdown {
			rep.SkillFiles = append(rep.SkillFiles, path)
		} else {
			allSkillsOK = false
		}
	}
	for _, path := range instructionTargets(opts.HomeDir) {
		fi, err := os.Lstat(path)
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			rep.SkippedSymlinks = append(rep.SkippedSymlinks, path)
			continue
		}
		if raw, err := os.ReadFile(path); err == nil && strings.Contains(string(raw), markerBegin) {
			rep.InstructionFiles = append(rep.InstructionFiles, path)
		}
	}
	rep.Synced = allSkillsOK && len(rep.SkillFiles) > 0
	rep.Hooks = hooksStatus(opts)
	return rep
}

// Purge removes all mabuchii-managed SKILL.md files, marker blocks, hooks, and hash state.
// Shortcuts stay.
func Purge(opts Options) (Report, error) {
	opts = resolveOpts(opts)
	rep := Report{
		Hash:            ContentHash(),
		MCPServeCommand: opts.MabuchiiBin + " mcp serve",
	}
	for _, path := range skillTargets(opts.HomeDir) {
		if _, err := os.Stat(path); err == nil {
			if err := os.Remove(path); err != nil {
				return rep, err
			}
			_ = os.Remove(filepath.Dir(path)) // remove dir if now empty
			rep.SkillFiles = append(rep.SkillFiles, path)
			rep.Changed = true
		}
	}
	for _, path := range instructionTargets(opts.HomeDir) {
		fi, err := os.Lstat(path)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		cleaned, mod := removeMarkerBlock(string(raw))
		if mod {
			if err := os.WriteFile(path, []byte(cleaned), 0o644); err != nil {
				return rep, err
			}
			rep.InstructionFiles = append(rep.InstructionFiles, path)
			rep.Changed = true
		}
	}
	rep.Hooks = purgeHooks(opts)
	for _, h := range rep.Hooks {
		rep.Changed = rep.Changed || h.Changed
	}
	_ = os.Remove(hashFilePath(opts.StateDir))
	rep.Synced = false
	return rep, nil
}

func upsertMarkerBlock(src, block string) (string, bool) {
	next := src
	start := strings.Index(next, markerBegin)
	end := strings.Index(next, markerEnd)
	if start >= 0 && end > start {
		end += len(markerEnd)
		next = next[:start] + block + next[end:]
		// Strip any stale legacy bright marker block so no duplicates remain.
		next, _ = removeMarkerSpan(next, legacyMarkerBegin, legacyMarkerEnd)
		return next, next != src
	}
	if lStart, lEnd := strings.Index(next, legacyMarkerBegin), strings.Index(next, legacyMarkerEnd); lStart >= 0 && lEnd > lStart {
		lEnd += len(legacyMarkerEnd)
		next = next[:lStart] + block + next[lEnd:]
		return next, next != src
	}
	trimmed := strings.TrimRight(src, "\n")
	if trimmed == "" {
		return block + "\n", true
	}
	return trimmed + "\n\n" + block + "\n", true
}

func removeMarkerBlock(src string) (string, bool) {
	next, mod1 := removeMarkerSpan(src, markerBegin, markerEnd)
	next, mod2 := removeMarkerSpan(next, legacyMarkerBegin, legacyMarkerEnd)
	return next, mod1 || mod2
}

func removeMarkerSpan(src, begin, endMark string) (string, bool) {
	start := strings.Index(src, begin)
	end := strings.Index(src, endMark)
	if start < 0 || end <= start {
		return src, false
	}
	end += len(endMark)
	before := strings.TrimRight(src[:start], "\n")
	after := strings.TrimLeft(src[end:], "\n")
	switch {
	case before == "" && after == "":
		return "", true
	case before == "":
		return after, true
	case after == "":
		return before + "\n", true
	default:
		return before + "\n\n" + after, true
	}
}

// FormatPrime renders live pane, current project, task tree, custom pages, and CLI/MCP context
// for an agent running inside a Mabuchii pane (`mabu prime`).
func FormatPrime(ctx context.Context, st *store.Store, paneID, taskID string) string {
	return FormatPrimeFor(ctx, st, paneID, taskID, domain.Env("PROJECT_ID"))
}

// FormatPrimeFor renders `mabu prime` with an explicit projectID override.
func FormatPrimeFor(ctx context.Context, st *store.Store, paneID, taskID, projectID string) string {
	var b strings.Builder
	b.WriteString("# mabu prime\n\n")
	if paneID != "" {
		fmt.Fprintf(&b, "- **Pane:** `%s`\n", paneID)
	} else {
		b.WriteString("- **Pane:** (none — set `MABUCHII_PANE_ID` or run inside a Mabuchii pane)\n")
	}
	if taskID == "" && st != nil && paneID != "" {
		if rec, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			taskID = rec.StringProp("taskId")
		}
	}
	if taskID != "" {
		fmt.Fprintf(&b, "- **Task:** `%s`\n", taskID)
	}
	laneID := domain.Env("LANE_ID")
	if laneID == "" && st != nil && paneID != "" {
		if rec, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			laneID = strings.TrimSpace(rec.StringProp("laneId"))
		}
	}
	if laneID != "" {
		if st != nil {
			if lRec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: laneID}); err == nil {
				var meta []string
				if stVal := strings.TrimSpace(domain.LaneStatus(lRec)); stVal != "" {
					meta = append(meta, stVal)
				}
				if orch := strings.TrimSpace(lRec.StringProp("orchestratorPaneId")); orch != "" {
					meta = append(meta, "orchestrator="+orch)
				}
				if parent := strings.TrimSpace(lRec.StringProp("parentId")); parent != "" {
					meta = append(meta, "parent="+parent)
				}
				if len(meta) > 0 {
					fmt.Fprintf(&b, "- **Lane:** `%s` — %s (%s)\n", lRec.ID, lRec.Title(), strings.Join(meta, ", "))
				} else {
					fmt.Fprintf(&b, "- **Lane:** `%s` — %s\n", lRec.ID, lRec.Title())
				}
			} else {
				fmt.Fprintf(&b, "- **Lane:** `%s`\n", laneID)
			}
		} else {
			fmt.Fprintf(&b, "- **Lane:** `%s`\n", laneID)
		}
	}

	projRec, hasProj := resolvePrimeProject(ctx, st, paneID, taskID, projectID)
	if hasProj {
		icon := strings.TrimSpace(projRec.StringProp("icon"))
		if icon == "" {
			icon = "◈"
		}
		fmt.Fprintf(&b, "- **Project:** `%s` — %s %s\n", projRec.ID, icon, projRec.Title())
		if cwd := strings.TrimSpace(projRec.StringProp("cwd")); cwd != "" {
			fmt.Fprintf(&b, "- **Project Dir:** `%s`\n", cwd)
		}
	}

	if hasProj && st != nil {
		b.WriteString("\n## Current Project & Important Context\n")
		fmt.Fprintf(&b, "You are working in project **%s** (`%s`). **Fetch the project for important saved context before starting work:**\n", projRec.Title(), projRec.ID)
		fmt.Fprintf(&b, "- CLI: `mabu project context --id %s` (or `mabu project context`)\n", projRec.ID)
		fmt.Fprintf(&b, "- MCP: `project.context` with `{\"id\":\"%s\"}`\n", projRec.ID)
		if desc := strings.TrimSpace(projRec.StringProp("description")); desc != "" {
			fmt.Fprintf(&b, "- **About:** %s\n", desc)
		}
		if items := primeProjectContextSummary(ctx, st, projRec); len(items) > 0 {
			fmt.Fprintf(&b, "\n### Saved Context Items (%d)\n", len(items))
			for _, line := range items {
				fmt.Fprintf(&b, "- %s\n", line)
			}
		}
	}

	if st != nil && taskID != "" {
		if tree, err := st.TaskTree(ctx, taskID); err == nil && len(tree) > 0 {
			b.WriteString("\n## Active Task Tree\n")
			b.WriteString(store.FormatTaskTreePrompt(tree))
			b.WriteString("\n")
		}
		if pages, err := st.List(ctx, domain.Query{Kind: "page", Limit: 20}); err == nil {
			var linked []domain.Record
			for _, p := range pages {
				if !p.BoolProp("archived") && p.StringProp("taskId") == taskID {
					linked = append(linked, p)
				}
			}
			if len(linked) > 0 {
				b.WriteString("\n## Linked Custom Pages\n")
				for _, p := range linked {
					fmt.Fprintf(&b, "- `%s` — %s (%s)\n", p.ID, p.Title(), p.StringProp("pageKind"))
				}
			}
		}
	}

	if st != nil {
		if handoffRec, ok := store.ResolveHandoffForPane(ctx, st, paneID); ok {
			b.WriteString("\n")
			b.WriteString(domain.FormatHandoffBlock(handoffRec))
			b.WriteString("\n")
			_, _ = store.ConsumeHandoff(ctx, st, handoffRec.ID, paneID)
		}
	}

	b.WriteString(offLimits(ctx, st))
	b.WriteString(primeActiveRepoClaims(ctx, st, paneID, projRec))
	b.WriteString(primeCoordination(ctx, st, paneID, taskID, laneID, projRec))
	b.WriteString("\n## o-family Module Ownership & Reviewer `REVISE` Gate\n")
	b.WriteString("- **Do NOT put reusable `ofam.dev/*` library code in `mabuchii/internal/`:** Implement, test, and tag in the owning `~/proj/o-*` repo first, then bump `mabuchii/go.mod`.\n")
	b.WriteString("- **Module map:** `o-tui` (widgets, input modes/`mode:paste`, keymap) · `o-term` (VT/PTY mux, dirty coalescing) · `o-edit` (modal/paste edit buffers) · `o-agentkit` (harnesses, transcripts/`Exchange.Finals`, CLI hook generators/parsers) · `o-hostkit` (`termkeys`, audio/sysmon) · `o-gitkit` (git/worktrees) · `o-mdweb` (`webauth`/cookie/loopback auth, `webtls`, viewer) · `o-archtest` (generic Go AST arch/perf tests like `NoRegexCompileInFunctions`, `NoHotPathIOOrJSONInDraw`).\n")
	b.WriteString("- **Reviewers (mandatory blocking `REVISE`):** Audit every diff for reusable `o-*` capabilities leaking into `mabuchii/internal/` (plus Constitutional Laws, Single-System, 3-Bucket Rule, encapsulation). If found, emit `REVISE` immediately.\n")
	b.WriteString("\n## Quick Commands (CLI & MCP)\n")
	b.WriteString("- **Full playbook:** `mabu skill`\n")
	b.WriteString("- **Fetch project context:** `mabu project context`\n")
	b.WriteString("- **Save project context:** `mabu project add_context --title \"...\" --body \"...\"`\n")
	b.WriteString("- **Assign dir to project:** `mabu project add_dir --path <dir>`\n")
	b.WriteString("- **Assign anything to project/task:** `mabu project assign --kind <k> --id <id> --add <proj>` · `mabu task assign --kind <k> --id <id> --add <task>`\n")
	b.WriteString("- **Put it on a page:** a report, a comparison, a plan, a list to work through, or anything longer than about 10 lines that the owner will read again: `mabu page create --title \"Two or three words\" --slug <name> --summary \"the result in one line\" --body \"<Markdown>\"` (or `--kind blocks --blocks '[...]'`). It appears in the owner's tabs by itself, marked as new. Short answers stay in chat.\n")
	b.WriteString("- **Link files & browser-viewable refs:** write files (`.md`/`.mmd` docs, source files, dirs) and URLs as Markdown links, never as bare backticked filenames. In pages, decisions, answers, context, and comments: `[label](URL)` with the URL that `mabu web url <path>` prints, or an `https://...` URL. In a `.md` file on disk: a path relative to that file. Never `file://` or a bare absolute path: `mabu web` does not open them.\n")
	b.WriteString("- **Update that page, do not make a second one:** `mabu page update --id <name> --body \"...\"`\n")
	b.WriteString("- **Ask the owner to decide:** `mabu decision ask --title \"...\" --details \"what you ask, in what context, what each option means\" --choices \"A,B\" --recommended \"A\"`\n")
	b.WriteString("- **Log owner-asked Q&A (`my_question`):** whenever the owner asks an informational question, ALWAYS log it with their exact words as the title to **My Questions** (never counts toward unread badges): `mabu question ask --title \"<owner question>\" --question-kind my_question --direction from_user --answer \"<structured Markdown answer>\"` (or `mabu record create --kind question --title \"<owner question>\" --props '{\"questionKind\":\"my_question\",\"direction\":\"from_user\",\"status\":\"answered\",\"answer\":\"...\"}'`)\n")
	b.WriteString("- **Create task / subtask:** `mabu task create --title \"...\" --body \"...\"`; when you create or rename a task with a shortened title, put the owner's exact original words in `body`\n")
	b.WriteString("- **Complete task / subtask:** `mabu task complete --id <task-id>`\n")
	b.WriteString("- **Track lanes & panes (fill out `laneId`, `paneId`, `orchestratorPaneId`):** `mabu pane spawn --harness claude --lane-id <lane> --parent-id \"$MABUCHII_PANE_ID\"` · `mabu record set --kind lane --id <lane> --key paneId --value \"$MABUCHII_PANE_ID\"` · `mabu record set --kind lane --id <lane> --key orchestratorPaneId --value <orch-pane>`\n")
	b.WriteString("- **Relate records:** `mabu relation add --from-kind <k> --from-id <id> --edge <e> --to-kind <k> --to-id <id>`\n")
	b.WriteString("- **MCP tools:** `mabu mcp list` · `mabu mcp call <action> '<json>'`\n")
	return b.String()
}

func resolvePrimeProject(ctx context.Context, st *store.Store, paneID, taskID, projectID string) (domain.Record, bool) {
	if st == nil {
		return domain.Record{}, false
	}
	getProj := func(pid string) (domain.Record, bool) {
		pid = strings.TrimSpace(pid)
		if pid == "" {
			return domain.Record{}, false
		}
		if rec, err := st.Get(ctx, domain.Ref{Kind: "project", ID: pid}); err == nil && !rec.BoolProp("archived") {
			return rec, true
		}
		return domain.Record{}, false
	}
	if rec, ok := getProj(projectID); ok {
		return rec, true
	}
	fromRef := func(ref domain.Ref) (domain.Record, bool) {
		if ref.IsZero() {
			return domain.Record{}, false
		}
		if rec, err := st.Get(ctx, ref); err == nil {
			if p, ok := getProj(rec.StringProp("projectId")); ok {
				return p, true
			}
		}
		if rels, err := st.Related(ctx, ref, ""); err == nil {
			for _, rel := range rels {
				if rel.Edge != "in_project" && rel.Edge != "projectId" {
					continue
				}
				other := rel.To
				if other == ref {
					other = rel.From
				}
				if other.Kind == "project" {
					if p, ok := getProj(other.ID); ok {
						return p, true
					}
				}
			}
		}
		return domain.Record{}, false
	}
	if paneID != "" {
		if p, ok := fromRef(domain.Ref{Kind: "pane", ID: paneID}); ok {
			return p, true
		}
	}
	visited := map[string]bool{}
	for tid := strings.TrimSpace(taskID); tid != "" && !visited[tid]; {
		visited[tid] = true
		if p, ok := fromRef(domain.Ref{Kind: "task", ID: tid}); ok {
			return p, true
		}
		tk, err := st.Get(ctx, domain.Ref{Kind: "task", ID: tid})
		if err != nil {
			break
		}
		tid = strings.TrimSpace(tk.StringProp("parentId"))
	}
	if pid := st.SettingString(ctx, "project.active", ""); pid != "" {
		if p, ok := getProj(pid); ok {
			return p, true
		}
	}
	return domain.Record{}, false
}

func primeProjectContextSummary(ctx context.Context, st *store.Store, proj domain.Record) []string {
	rels, err := st.Related(ctx, proj.Ref(), "")
	if err != nil {
		return nil
	}
	seen := map[domain.Ref]bool{proj.Ref(): true}
	var lines []string
	for _, rel := range rels {
		if rel.Edge != "in_project" && rel.Edge != "projectId" {
			continue
		}
		other := rel.To
		if other == proj.Ref() {
			other = rel.From
		}
		if seen[other] {
			continue
		}
		seen[other] = true
		switch other.Kind {
		case "context", "dir", "document", "page", "link", "snippet", "command", "repo":
		default:
			continue
		}
		rec, gerr := st.Get(ctx, other)
		if gerr != nil || rec.BoolProp("archived") {
			continue
		}
		detail := strings.TrimSpace(rec.StringProp("path"))
		if detail == "" {
			detail = strings.TrimSpace(rec.StringProp("url"))
		}
		if detail != "" {
			lines = append(lines, fmt.Sprintf("`%s:%s` — %s (%s)", rec.Kind, rec.ID, rec.Title(), detail))
		} else {
			lines = append(lines, fmt.Sprintf("`%s:%s` — %s", rec.Kind, rec.ID, rec.Title()))
		}
		if len(lines) >= 12 {
			break
		}
	}
	return lines
}
