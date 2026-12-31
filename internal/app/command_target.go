package app

import (
	"context"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// commandArgs is what choosing a command from a list fills in from the selected record: its
// ID and kind when the command is for that noun, or when it needs a record of any kind.
func commandArgs(sp catalog.ActionSpec, rec domain.Record, ok bool) map[string]any {
	return commandArgsWithComposition(sp, rec, ok, false)
}

func (u *uiState) commandArgsFor(sp catalog.ActionSpec, rec domain.Record, ok bool) map[string]any {
	composed := ok && !commandTakesNoun(sp, rec.Kind) && u.nounComposes(rec.Kind, sp.Noun)
	return commandArgsWithComposition(sp, rec, ok, composed)
}

// isBulkNoFocusIDAction reports actions that operate on a whole collection by
// default (accepting an optional explicit id only when passed programmatically),
// so neither keybindings nor the Command Palette should auto-inject the focused
// record's id.
func isBulkNoFocusIDAction(actionID string) bool {
	switch actionID {
	case "lane.archive_finished", "pane.stop_idle", "task.consolidate_whitespace", "checklist.consolidate_whitespace":
		return true
	default:
		return false
	}
}

func commandArgsWithComposition(sp catalog.ActionSpec, rec domain.Record, ok, composed bool) map[string]any {
	args := map[string]any{}
	if !ok || isBulkNoFocusIDAction(sp.ID) {
		return args
	}
	needsKind := false
	hasTargetPair := false
	for _, p := range sp.Params {
		needsKind = needsKind || p.Name == "kind" && p.Type == "ref" && p.Required
		if p.Name == "targetId" && p.Type == "ref" && p.TargetKindFrom == "targetKind" {
			hasTargetPair = true
		}
	}
	if hasTargetPair && rec.Kind != "" && rec.ID != "" {
		args["targetKind"] = rec.Kind
		args["targetId"] = rec.ID
	}
	direct := commandTakesNoun(sp, rec.Kind)
	if !direct && !composed && !needsKind {
		return args
	}
	for _, p := range sp.Params {
		if p.Name == "id" && p.Type == "ref" {
			if direct || needsKind || p.TargetKind == "" || p.TargetKind == rec.Kind || p.TargetKindFrom == "kind" {
				args[p.Name] = rec.ID
			}
		}
		if p.Name == "kind" && p.Type == "ref" {
			args[p.Name] = rec.Kind
		}
		if p.Name == "path" && (p.Type == "file" || p.Type == "dir" || p.Type == "path" || p.Type == "string") {
			if path := strings.TrimSpace(rec.StringProp("path")); path != "" {
				args[p.Name] = path
			}
		}
	}
	return args
}

func commandTakesNoun(sp catalog.ActionSpec, kind string) bool {
	return sp.Noun == kind || sp.Noun == "record" || sp.Noun == "relation" || sp.Noun == "slack" && kind == "slack_message"
}

// commandRecord is the record a command will act on and what it fills in from it: the
// selected record, or else its nearest parent that the command is for. A command that picks
// from a list never settles for a parent.
func (a *App) commandRecord(sp catalog.ActionSpec, rec domain.Record, ok bool) (domain.Record, map[string]any) {
	args := a.ui.commandArgsFor(sp, rec, ok)
	if !ok || len(args) > 0 || sp.Verb == "pick" {
		return rec, args
	}
	for _, parent := range a.parentsOf(rec) {
		if args := a.ui.commandArgsFor(sp, parent, true); len(args) > 0 {
			return parent, args
		}
	}
	return rec, args
}

// parentsOf lists the records a record belongs to, nearest first: what its reference
// properties point to, then what those point to.
func (a *App) parentsOf(rec domain.Record) []domain.Record {
	seen := map[domain.Ref]bool{rec.Ref(): true}
	queue := []domain.Record{rec}
	for i := 0; i < len(queue); i++ {
		for _, ref := range a.lib.parentRefs(queue[i]) {
			if ref.ID == "" || seen[ref] {
				continue
			}
			seen[ref] = true
			if parent, ok := a.recordByRef(ref); ok {
				queue = append(queue, parent)
			}
		}
	}
	return queue[1:]
}

func (l *library) parentRefs(rec domain.Record) []domain.Ref {
	var refs []domain.Ref
	for _, sc := range l.ui.nounSchemas() {
		if sc.Kind != rec.Kind {
			continue
		}
		for _, p := range sc.Properties {
			if p.Type == domain.PropRef && p.TargetKind != "" {
				refs = append(refs, domain.Ref{Kind: p.TargetKind, ID: strings.TrimSpace(rec.StringProp(p.Name))})
			}
		}
	}
	for _, project := range l.projectsForRecord(rec.Ref()) {
		refs = append(refs, project.Ref())
	}
	return refs
}

func (a *App) recordByRef(ref domain.Ref) (domain.Record, bool) {
	if rec, ok := a.lookupDot(ref); ok {
		return rec, true
	}
	rec, err := a.stored(context.Background(), ref)
	return rec, err == nil
}

// commandTarget is the record a command chosen from the open list will act on. When it
// first asks for something instead, asks names what. Both are empty for a command that
// acts on neither, such as one that changes the page.
func (a *App) commandTarget(sp catalog.ActionSpec) (target domain.Ref, asks string) {
	rec, ok := a.focusedRecord()
	if f := a.baseFacts(); f.OverlayKind == string(overlayActions) && f.DotFocused {
		rec, ok = a.dotActionTarget()
	}
	switch sp.ID {
	case "record.create":
		return domain.Ref{}, "noun"
	case "record.restore":
		// Restore always looks at the selected row, and offers a list unless it is archived.
		if rec, ok = a.focusedRecord(); !ok || !rec.BoolProp("archived") {
			return domain.Ref{}, "record"
		}
	case "record.paste":
		return domain.Ref{}, ""
	case "app.send":
		return domain.Ref{}, "keys"
	}
	rec, args := a.commandRecord(sp, rec, ok)
	if domain.FormatValue(args["id"]) != "" || domain.FormatValue(args["path"]) != "" {
		return rec.Ref(), ""
	}
	if sp.Mode == "minor.pipeline" && sp.DefaultKey != "" { // the keys of a pipeline act on its chosen run
		if run := a.pipelineChoice("run"); run != "" {
			return domain.Ref{Kind: "pipeline_run", ID: run}, ""
		}
	}
	for _, p := range sp.Params {
		if !p.Required {
			continue
		}
		if p.Name == "id" {
			return domain.Ref{}, strings.ReplaceAll(sp.Noun, "_", " ")
		}
		return domain.Ref{}, p.Name
	}
	return domain.Ref{}, ""
}

// drawCommandTarget says what the selected command will act on.
func (a *App) drawCommandTarget(x, y, w int, sp catalog.ActionSpec, pal render.Palette) {
	target, asks := a.commandTarget(sp)
	switch {
	case target.ID != "":
		kind := strings.ReplaceAll(target.Kind, "_", " ")
		a.screen.DrawTruncated(x, y, 8, "Acts on", pal.Muted, pal.Surface, 0)
		a.screen.DrawTruncated(x+8, y, max(w-len(kind)-10, 8), strings.Join(strings.Fields(a.labelForRef(target)), " "), pal.Emerald, pal.Surface, vt.AttrBold)
		a.screen.DrawTruncated(x+w-len(kind), y, len(kind), kind, pal.Muted, pal.Surface, 0)
	case asks != "":
		a.screen.DrawTruncated(x, y, w, "Asks for: "+asks, pal.Muted, pal.Surface, 0)
	}
}

// actionRecord is the record an action was given, or the selected one when it was given none.
func (a *App) actionRecord(actionID string, args map[string]any) (domain.Record, bool) {
	rec, ok := a.focusedRecord()
	id := domain.FormatValue(args["id"])
	if id == "" || ok && rec.ID == id {
		return rec, ok
	}
	noun, _, _ := strings.Cut(actionID, ".")
	return a.recordByRef(domain.Ref{Kind: noun, ID: id})
}
