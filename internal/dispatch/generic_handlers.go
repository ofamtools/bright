package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// boolPropSpec defines a declarative boolean property toggle or set action routed through rules.
type boolPropSpec struct {
	kind       string // empty => args["kind"]
	idArg      string // default "id"
	prop       string
	explicit   string // optional bool arg name overriding toggle
	on, off    string // the words for what was done; with them a window shows it before it is saved
	fixedSet   bool   // if true, uses boolArg(args, explicit, defaultVal) instead of toggling
	defaultVal bool
	msg        func(rec domain.Record, next bool) string
	missingErr string
}

// patchPropSpec defines a declarative static/arg-mapped property mutation routed through patchWithRules.
type patchPropSpec struct {
	kind    string
	static  map[string]any
	argProp map[string]string // propName -> argName
	msg     func(rec domain.Record) string
}

// openCopySpec defines a declarative record property opener (OS/URL) or clipboard copier.
type openCopySpec struct {
	kind       string
	prop       string
	copyClip   bool
	requireVal bool
	doneIsRec  bool
	msg        func(rec domain.Record, val string) string
}

// linkPropSpec defines a declarative property-set + edge-relate action routed through rules.
type linkPropSpec struct {
	kind          string
	targetKind    string
	targetArg     string
	prop          string
	edge          string
	fromTarget    bool // true: Relate(target, edge, rec); false: Relate(rec, edge, target)
	fallbackFirst bool // if targetArg empty, pick first record of targetKind
	returnRel     bool
	missingErr    string
	msg           func(rec domain.Record, targetID string) string
}

// listActionSpec defines a declarative store.List action.
type listActionSpec struct {
	kind            string // empty => args["kind"]
	sortBy          string
	filterArg       string // optional filter keys, separated by spaces (arg name == filter key)
	searchArg       bool
	tagArg          bool
	limitArg        bool
	defaultLimit    int
	includeArchived bool
	nounLabel       string // e.g. "task(s)"
}

// pickPropSpec defines a declarative picker-or-set action (empty value => UIEffect picker).
type pickPropSpec struct {
	kind      string // empty => setting
	fixedID   string // e.g. "ui.theme" or "mux.layout"
	prop      string
	valArg    string
	pickMsg   string
	withRules bool
	uiOnSet   bool
	doneIsVal bool
	msg       func(rec domain.Record, val string) string
}

var boolPropSpecs = map[string]boolPropSpec{
	"record.toggle_star": {
		prop: "starred", explicit: "starred", on: "Starred", off: "Unstarred", missingErr: "kind and id are required",
		msg: func(r domain.Record, v bool) string { return fmt.Sprintf("%s starred=%v", r.Ref(), v) },
	},
	"record.toggle_pin": {
		prop: "pinned", explicit: "pinned", on: "Pinned", off: "Unpinned", missingErr: "kind and id are required",
		msg: func(r domain.Record, v bool) string { return fmt.Sprintf("%s pinned=%v", r.Ref(), v) },
	},
	"record.toggle_mark": {
		prop: "marked", explicit: "marked", on: "Marked", off: "Unmarked", missingErr: "kind and id are required",
		msg: func(r domain.Record, v bool) string { return fmt.Sprintf("%s marked=%v", r.Ref(), v) },
	},
	"unread.toggle": {
		prop: "unread", explicit: "unread", on: "Unread", off: "Read", missingErr: "kind and id are required",
		msg: func(r domain.Record, v bool) string { return fmt.Sprintf("%s unread=%v", r.Ref(), v) },
	},
	"enabled.toggle": {
		prop: "enabled", explicit: "enabled", on: "Enabled", off: "Disabled", missingErr: "kind and id are required",
		msg: func(r domain.Record, v bool) string { return fmt.Sprintf("%s enabled=%v", r.Ref(), v) },
	},
	"turn.toggle_read": {
		kind: "turn", prop: "unread", explicit: "unread", on: "Unread", off: "Read",
		msg: func(r domain.Record, v bool) string { return fmt.Sprintf("Turn %s unread=%v", r.ID, v) },
	},
	"turn.toggle_star": {
		kind: "turn", prop: "starred", explicit: "starred", on: "Starred", off: "Unstarred",
		msg: func(r domain.Record, v bool) string { return fmt.Sprintf("Turn %s starred=%v", r.ID, v) },
	},
	"rule.toggle": {
		kind: "rule", prop: "enabled", explicit: "enabled", on: "Turned on", off: "Turned off", missingErr: "id is required",
		msg: func(r domain.Record, v bool) string { return fmt.Sprintf("Rule %s enabled=%v", r.Title(), v) },
	},
	"ui.minor_mode.toggle": {
		kind: "mode", idArg: "mode", prop: "enabled",
		msg: func(r domain.Record, v bool) string { return fmt.Sprintf("Minor mode %s enabled=%v", r.ID, v) },
	},
	"comment.mark_read": {
		kind: "comment", prop: "unread", explicit: "unread", on: "Unread", off: "Read", fixedSet: true, defaultVal: false, missingErr: "comment.mark_read requires --id",
		msg: func(r domain.Record, v bool) string {
			if v {
				return fmt.Sprintf("Marked comment %s unread", r.ID)
			}
			return fmt.Sprintf("Marked comment %s read", r.ID)
		},
	},
}

var patchPropSpecs = map[string]patchPropSpec{
	"slack.reply": {
		kind: "slack_message", static: map[string]any{"status": "replied", "unread": false}, argProp: map[string]string{"lastReply": "text"},
		msg: func(r domain.Record) string { return fmt.Sprintf("Replied to %s (%s)", r.ID, r.StringProp("channel")) },
	},
	"slack.resolve": {
		kind: "slack_message", static: map[string]any{"status": "resolved", "unread": false},
		msg: func(r domain.Record) string { return fmt.Sprintf("Resolved %s", r.ID) },
	},
	"question.dismiss": {
		kind: "question", static: map[string]any{"status": "dismissed", "unread": false},
		msg: func(r domain.Record) string { return "Dismissed " + r.ID },
	},
	"decision.reopen": {
		kind: "decision", static: map[string]any{"status": "open"},
		msg: func(r domain.Record) string { return "Opened " + r.ID + " again" },
	},
}

var openCopySpecs = map[string]openCopySpec{
	"pr.open":   {kind: "pr", prop: "url", msg: func(_ domain.Record, u string) string { return "Opened PR: " + u }},
	"link.open": {kind: "link", prop: "url", msg: func(_ domain.Record, u string) string { return "Opened URL: " + u }},
	"video.play": {kind: "video", prop: "path", doneIsRec: true, msg: func(r domain.Record, p string) string {
		return fmt.Sprintf("Playing %s (%s)", p, r.StringProp("duration"))
	}},
	"document.open": {kind: "document", prop: "path", doneIsRec: true, msg: func(_ domain.Record, p string) string { return "Opened doc: " + p }},
	"service.open":  {kind: "service", prop: "url", requireVal: true, doneIsRec: true, msg: func(_ domain.Record, u string) string { return "Opened " + u }},
	"snippet.copy":  {kind: "snippet", prop: "code", copyClip: true, doneIsRec: true, msg: func(r domain.Record, _ string) string { return "Copied snippet " + r.Title() }},
	"url.open":      {prop: "url", requireVal: true, msg: func(_ domain.Record, u string) string { return "Opened URL: " + u }},
	"url.copy":      {prop: "url", copyClip: true, requireVal: true, msg: func(_ domain.Record, u string) string { return "Copied URL: " + u }},
}

var linkPropSpecs = map[string]linkPropSpec{
	"attachment.link_task": {
		kind: "attachment", targetKind: "task", targetArg: "taskId", prop: "taskId", edge: "has_attachment", fromTarget: true,
		missingErr: "id and taskId are required",
		msg:        func(r domain.Record, tid string) string { return fmt.Sprintf("Linked %s to task:%s", r.Title(), tid) },
	},
	"attachment.link_pane": {
		kind: "attachment", targetKind: "pane", targetArg: "paneId", prop: "paneId", edge: "has_attachment", fromTarget: true,
		missingErr: "id and paneId are required",
		msg:        func(r domain.Record, pid string) string { return fmt.Sprintf("Linked %s to pane:%s", r.Title(), pid) },
	},
	"link.attach_task": {
		kind: "link", targetKind: "task", targetArg: "taskId", prop: "taskId", edge: "references", fromTarget: true, fallbackFirst: true, returnRel: true,
		missingErr: "taskId is required",
		msg:        func(r domain.Record, tid string) string { return fmt.Sprintf("Attached %s -> task:%s", r.ID, tid) },
	},
}

var listActionSpecs = map[string]listActionSpec{
	"record.list":    {searchArg: true, tagArg: true, limitArg: true, includeArchived: true, nounLabel: "record(s)"},
	"task.list":      {kind: "task", filterArg: "status", tagArg: true, includeArchived: true, nounLabel: "task(s)"},
	"project.list":   {kind: "project", sortBy: "title", filterArg: "status", includeArchived: true, nounLabel: "project(s)"},
	"tag.list":       {kind: "tag", sortBy: "id", nounLabel: "tag(s)"},
	"pipeline.list":  {kind: "pipeline", nounLabel: "pipeline(s)"},
	"service.list":   {kind: "service", nounLabel: "service(s)"},
	"query.list":     {kind: "query", filterArg: "targetKind", nounLabel: "saved query record(s)"},
	"picker.list":    {kind: "picker", sortBy: "title", filterArg: "targetKind pickerKind", nounLabel: "picker(s)"},
	"dictation.list": {kind: domain.DictationKind, searchArg: true, limitArg: true, defaultLimit: 30, nounLabel: "saved dictation(s)"},
}

var pickPropSpecs = map[string]pickPropSpec{
	"task.pick_priority": {
		kind: "task", prop: "priority", valArg: "priority", pickMsg: "Open priority picker", withRules: true,
		msg: func(r domain.Record, v string) string { return fmt.Sprintf("%s -> %s", r.Title(), v) },
	},
	"ui.theme.pick": {
		kind: "setting", fixedID: "ui.theme", prop: "value", valArg: "theme", pickMsg: "Open theme picker", doneIsVal: true,
		msg: func(_ domain.Record, v string) string { return "Theme -> " + v },
	},
	"pane.pick_layout": {
		kind: "setting", fixedID: "mux.layout", prop: "value", valArg: "layout", pickMsg: "Open layout picker", uiOnSet: true,
		msg: func(_ domain.Record, v string) string { return "Mux layout -> " + v },
	},
}

var uiPassthroughActions = map[string]string{
	"today.open_page":           "UI action: today.open_page",
	"today.open_modal":          "UI action: today.open_modal",
	"app.upgrade":               "UI action: app.upgrade",
	"pane.pick":                 "Open picker: pane.pick",
	"pipeline.pick":             "Open picker: pipeline.pick",
	"ui.sandbox.open":           "Open Binding Sandbox",
	"task.fold":                 "",
	"task.open_list":            "",
	"task.leave_list":           "",
	"checklist_item.fold":       "",
	"project.open_review":       "",
	"checklist.new_modal":       "",
	"task.hub_compose":          "",
	"task.hub_pick_target":      "",
	"task.hub_cycle_view":       "",
	"task.hub_cycle_today_view": "",
	"task.hub_cycle_tab":        "",
	"task.hub_toggle_split":     "",
	"task.hub_toggle_dock":      "",
	"task.hub_cycle_lane_scope": "",
	"task.hub_cycle_tag":        "",
	"task.hub_custom_view":      "",
	"task.hub_filter_threads":   "",
	"task.hub_filter_artifacts": "",
	"task.hub_page":             "",
}

func (d *Dispatcher) dispatchGenericAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	if msg, ok := uiPassthroughActions[actionID]; ok {
		if msg == "" {
			spec, _ := d.catalog.Get(actionID)
			msg = spec.Title
		}
		return Result{ActionID: actionID, Message: msg, UIEffect: actionID, Meta: args}, true, nil
	}
	if spec, ok := boolPropSpecs[actionID]; ok {
		res, err := d.execBoolPropAction(ctx, actionID, spec, args)
		return res, true, err
	}
	if spec, ok := patchPropSpecs[actionID]; ok {
		res, err := d.execPatchPropAction(ctx, actionID, spec, args)
		return res, true, err
	}
	if spec, ok := openCopySpecs[actionID]; ok {
		res, err := d.execOpenCopyAction(ctx, actionID, spec, args)
		return res, true, err
	}
	if spec, ok := linkPropSpecs[actionID]; ok {
		res, err := d.execLinkPropAction(ctx, actionID, spec, args)
		return res, true, err
	}
	if spec, ok := listActionSpecs[actionID]; ok {
		res, err := d.execListAction(ctx, actionID, spec, args)
		return res, true, err
	}
	if spec, ok := pickPropSpecs[actionID]; ok {
		res, err := d.execPickPropAction(ctx, actionID, spec, args)
		return res, true, err
	}
	return Result{}, false, nil
}

func (d *Dispatcher) execBoolPropAction(ctx context.Context, actionID string, spec boolPropSpec, args map[string]any) (Result, error) {
	kind := cmp.Or(spec.kind, strArg(args, "kind"))
	id := strArg(args, cmp.Or(spec.idArg, "id"))
	ref := domain.Ref{Kind: kind, ID: id}
	if ref.IsZero() {
		return Result{}, errors.New(cmp.Or(spec.missingErr, "id is required"))
	}
	var next bool
	if spec.fixedSet {
		next = boolArg(args, spec.explicit, spec.defaultVal)
	} else {
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		next = !rec.BoolProp(spec.prop)
		if spec.explicit != "" {
			if raw, has := args[spec.explicit]; has && raw != nil && raw != "" {
				next = boolArg(args, spec.explicit, next)
			}
		}
	}
	updated, err := d.setPropertyWithRules(ctx, ref, spec.prop, next)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: spec.msg(updated, next), Done: updated}, nil
}

func (d *Dispatcher) execPatchPropAction(ctx context.Context, actionID string, spec patchPropSpec, args map[string]any) (Result, error) {
	ref := domain.Ref{Kind: spec.kind, ID: strArg(args, "id")}
	patch := maps.Clone(spec.static)
	if patch == nil {
		patch = map[string]any{}
	}
	for prop, arg := range spec.argProp {
		patch[prop] = strArg(args, arg)
	}
	rec, err := d.patchWithRules(ctx, ref, patch)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: spec.msg(rec), Done: rec}, nil
}

func (d *Dispatcher) execOpenCopyAction(ctx context.Context, actionID string, spec openCopySpec, args map[string]any) (Result, error) {
	kind := cmp.Or(spec.kind, strArg(args, "kind"))
	id := strArg(args, "id")
	var rec domain.Record
	val := strArg(args, spec.prop)
	if id != "" {
		var err error
		rec, err = d.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
		if err != nil {
			return Result{}, err
		}
		if strings.TrimSpace(val) == "" {
			val = rec.StringProp(spec.prop)
		}
	} else if strings.TrimSpace(val) == "" {
		return Result{}, fmt.Errorf("id or %s is required", spec.prop)
	}
	if spec.requireVal && strings.TrimSpace(val) == "" {
		return Result{}, fmt.Errorf("%s %s has no %s", kind, cmp.Or(rec.Title(), id), strings.ToUpper(spec.prop))
	}
	if spec.copyClip {
		copyClipboardAsync(val)
	} else if val != "" {
		openExternalAsync(d.authLocalWebURL(val))
	}
	var done any = val
	if spec.doneIsRec {
		done = rec
	}
	return Result{ActionID: actionID, Message: spec.msg(rec, val), Done: done}, nil
}

func (d *Dispatcher) execLinkPropAction(ctx context.Context, actionID string, spec linkPropSpec, args map[string]any) (Result, error) {
	id := strArg(args, "id")
	targetID := strArg(args, spec.targetArg)
	if targetID == "" && spec.fallbackFirst {
		if list, _ := d.store.List(ctx, domain.Query{Kind: spec.targetKind, Limit: 1}); len(list) > 0 {
			targetID = list[0].ID
		}
	}
	if id == "" || targetID == "" {
		return Result{}, errors.New(spec.missingErr)
	}
	ref := domain.Ref{Kind: spec.kind, ID: id}
	rec, err := d.setPropertyWithRules(ctx, ref, spec.prop, targetID)
	if err != nil {
		return Result{}, err
	}
	targetRef := domain.Ref{Kind: spec.targetKind, ID: targetID}
	from, to := ref, targetRef
	if spec.fromTarget {
		from, to = targetRef, ref
	}
	rel, err := d.store.Relate(ctx, from, spec.edge, to, nil)
	if err != nil {
		return Result{}, err
	}
	if rec.ID == "" {
		rec = domain.Record{Kind: spec.kind, ID: id}
	}
	var done any = rec
	if spec.returnRel {
		done = rel
	}
	return Result{ActionID: actionID, Message: spec.msg(rec, targetID), Done: done}, nil
}

func (d *Dispatcher) execListAction(ctx context.Context, actionID string, spec listActionSpec, args map[string]any) (Result, error) {
	q := domain.Query{Kind: cmp.Or(spec.kind, strArg(args, "kind")), SortBy: spec.sortBy, Filters: map[string]string{}}
	for _, key := range strings.Fields(spec.filterArg) {
		if v := strings.TrimSpace(strArg(args, key)); v != "" {
			q.Filters[key] = v
		}
	}
	if spec.searchArg {
		q.Search = strArg(args, "search")
	}
	if spec.tagArg {
		q.Tag = strArg(args, "tag")
	}
	if spec.limitArg {
		q.Limit = cmp.Or(intArg(args, "limit"), spec.defaultLimit)
	}
	if spec.includeArchived {
		q.IncludeArchived = boolArg(args, "includeArchived", false)
	}
	recs, err := d.store.List(ctx, q)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("%d %s", len(recs), spec.nounLabel), Data: recs}, nil
}

func (d *Dispatcher) execPickPropAction(ctx context.Context, actionID string, spec pickPropSpec, args map[string]any) (Result, error) {
	id := cmp.Or(spec.fixedID, strArg(args, "id"))
	val := strArg(args, spec.valArg)
	if id == "" || val == "" {
		return Result{ActionID: actionID, Message: spec.pickMsg, UIEffect: actionID, Meta: args}, nil
	}
	ref := domain.Ref{Kind: spec.kind, ID: id}
	var (
		rec domain.Record
		err error
	)
	if spec.withRules {
		rec, err = d.setPropertyWithRules(ctx, ref, spec.prop, val)
	} else {
		rec, err = d.store.SetProperty(ctx, ref, spec.prop, val)
	}
	if err != nil {
		return Result{}, err
	}
	res := Result{ActionID: actionID, Message: spec.msg(rec, val)}
	if spec.uiOnSet {
		res.UIEffect = actionID
		res.Meta = map[string]any{spec.valArg: val}
	} else if spec.doneIsVal {
		res.Done = val
	} else {
		res.Done = rec
	}
	return res, nil
}

// copyNonEmptyArgs copies every non-empty string argument named in keys from src into dst.
func copyNonEmptyArgs(dst, src map[string]any, keys ...string) {
	for _, k := range keys {
		if v := strings.TrimSpace(strArg(src, k)); v != "" {
			dst[k] = v
		}
	}
}

// nextCycleValue returns the element following cur in order (wrapping to order[0]).
func nextCycleValue(order []string, cur string) string {
	if len(order) == 0 {
		return ""
	}
	if i := slices.Index(order, cur); i >= 0 {
		return order[(i+1)%len(order)]
	}
	return order[0]
}

// otherEnd returns the endpoint of rel opposite to self.
func otherEnd(rel domain.Relation, self domain.Ref) domain.Ref {
	if rel.To == self {
		return rel.From
	}
	return rel.To
}

// normalizeUniqueStrings trims, normalizes via fn (optional), and deduplicates strings
// case-insensitively when foldCase is true.
func normalizeUniqueStrings(in []string, fn func(string) string, foldCase bool) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if fn != nil {
			s = fn(s)
		}
		if s == "" {
			continue
		}
		key := s
		if foldCase {
			key = strings.ToLower(s)
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, s)
		}
	}
	return out
}
