package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/review"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/turntext"
)

func init() {
	for _, id := range []string{"pane.extract_context", "turn.extract_context", "turn.extract_pane_context"} {
		routedActions[id] = (*Dispatcher).dispatchContextExtract
	}
}

type contextCandidate struct {
	contextKind, title, url, path, body string
}

var (
	reShellCmdLine  = regexp.MustCompile(`^(?:\$|%|❯|›)\s+((?:git|go|mabu|npm|pnpm|yarn|bun|make|just|cargo|pytest|python3?|uv|docker|gh|curl|kubectl|brew|terraform|bazel|xcodebuild|swift|rustc)\s+\S.*)$`)
	reGitCommitOut  = regexp.MustCompile(`^\[[A-Za-z0-9._/\- ]+\s+([0-9a-f]{7,40})\]\s+(.+)$`)
	reGitCommitWord = regexp.MustCompile(`\bcommit\s+([0-9a-f]{7,40})\b`)
)

func (d *Dispatcher) dispatchContextExtract(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "pane.extract_context":
		paneID := cmp.Or(strArg(args, "id"), d.callerPaneID(ctx, args))
		if paneID == "" {
			return Result{}, errors.New("pane.extract_context: id is required")
		}
		return d.extractContextFromPane(ctx, actionID, paneID, "", boolArg(args, "includeScrollback", true), boolArg(args, "includeTurns", true))
	case "turn.extract_context":
		turnID := strArg(args, "id")
		if turnID == "" {
			return Result{}, errors.New("turn.extract_context: id is required")
		}
		return d.extractContextFromTurn(ctx, actionID, turnID)
	case "turn.extract_pane_context":
		turnID := strArg(args, "id")
		if turnID == "" {
			return Result{}, errors.New("turn.extract_pane_context: id is required")
		}
		tr, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: turnID})
		if err != nil {
			return Result{}, err
		}
		paneID := d.resolveTurnPaneID(ctx, tr)
		if paneID == "" {
			return Result{}, fmt.Errorf("turn %s has no linked pane", turnID)
		}
		return d.extractContextFromPane(ctx, actionID, paneID, turnID, boolArg(args, "includeScrollback", true), boolArg(args, "includeTurns", true))
	}
	return Result{}, fmt.Errorf("unknown context extract action %q", actionID)
}

func (d *Dispatcher) resolveTurnPaneID(ctx context.Context, tr domain.Record) string {
	if pid := strings.TrimSpace(tr.StringProp("paneId")); pid != "" {
		return pid
	}
	rels, err := d.store.Related(ctx, tr.Ref(), "")
	if err != nil {
		return ""
	}
	var fallback string
	for _, rel := range rels {
		other := rel.To
		if other == tr.Ref() {
			other = rel.From
		}
		if other.Kind != "pane" || other.ID == "" {
			continue
		}
		if rel.Edge == "from_turn" || rel.Edge == "produced_by" {
			return other.ID
		}
		if fallback == "" {
			fallback = other.ID
		}
	}
	return fallback
}

func (d *Dispatcher) paneScrollbackText(paneID string) string {
	if d.mux == nil || paneID == "" {
		return ""
	}
	if hs, ok := d.mux.(interface {
		SnapshotHistory(paneID string) (mux.PaneHistory, error)
	}); ok {
		if h, err := hs.SnapshotHistory(paneID); err == nil && len(h.Lines) > 0 {
			return strings.Join(h.Lines, "\n")
		}
	}
	if txt, err := d.mux.SnapshotText(paneID); err == nil {
		return txt
	}
	return ""
}

func (d *Dispatcher) extractContextFromPane(ctx context.Context, actionID, paneID, originTurnID string, includeScrollback, includeTurns bool) (Result, error) {
	pane, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
	if err != nil {
		return Result{}, err
	}
	var parts []string
	if includeScrollback {
		if raw := d.paneScrollbackText(paneID); strings.TrimSpace(raw) != "" {
			parts = append(parts, raw)
		}
	}
	if includeTurns {
		if turns, terr := d.store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": paneID}, Limit: 200}); terr == nil {
			for _, tr := range turns {
				parts = appendNonEmptyProps(parts, turntext.Whole(ctx, d.store, tr), "prompt", "response", "summary")
			}
		}
	}
	if len(parts) == 0 {
		parts = appendNonEmptyProps(parts, pane, "summary", "command")
	}

	taskID, laneID := strings.TrimSpace(pane.StringProp("taskId")), strings.TrimSpace(pane.StringProp("laneId"))
	parents := []domain.Ref{pane.Ref()}
	if originTurnID != "" {
		if tr, terr := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: originTurnID}); terr == nil {
			taskID = cmp.Or(taskID, strings.TrimSpace(tr.StringProp("taskId")))
			laneID = cmp.Or(laneID, strings.TrimSpace(tr.StringProp("laneId")))
			parents = append(parents, tr.Ref())
		}
	}
	parents = appendScopeRefs(parents, taskID, laneID)
	projIDs := d.resolveInheritedProjects(ctx, nil, parents...)
	return d.persistExtractedContext(ctx, actionID, pane.Ref(), pane.ID, originTurnID, laneID, taskID, projIDs, strings.Join(parts, "\n\n"))
}

func (d *Dispatcher) extractContextFromTurn(ctx context.Context, actionID, turnID string) (Result, error) {
	tr, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: turnID})
	if err != nil {
		return Result{}, err
	}
	whole := turntext.Whole(ctx, d.store, tr)
	parts := appendNonEmptyProps(nil, whole, "prompt", "response", "summary")
	paneID := d.resolveTurnPaneID(ctx, whole)
	taskID, laneID := strings.TrimSpace(whole.StringProp("taskId")), strings.TrimSpace(whole.StringProp("laneId"))
	parents := []domain.Ref{whole.Ref()}
	if paneID != "" {
		pRef := domain.Ref{Kind: "pane", ID: paneID}
		parents = append(parents, pRef)
		if pRec, perr := d.store.Get(ctx, pRef); perr == nil {
			taskID = cmp.Or(taskID, strings.TrimSpace(pRec.StringProp("taskId")))
			laneID = cmp.Or(laneID, strings.TrimSpace(pRec.StringProp("laneId")))
		}
	}
	parents = appendScopeRefs(parents, taskID, laneID)
	projIDs := d.resolveInheritedProjects(ctx, nil, parents...)
	return d.persistExtractedContext(ctx, actionID, whole.Ref(), paneID, whole.ID, laneID, taskID, projIDs, strings.Join(parts, "\n\n"))
}

func appendNonEmptyProps(dst []string, rec domain.Record, props ...string) []string {
	for _, p := range props {
		if s := strings.TrimSpace(rec.StringProp(p)); s != "" {
			dst = append(dst, s)
		}
	}
	return dst
}

func appendScopeRefs(parents []domain.Ref, taskID, laneID string) []domain.Ref {
	if taskID != "" {
		parents = append(parents, domain.Ref{Kind: "task", ID: taskID})
	}
	if laneID != "" {
		parents = append(parents, domain.Ref{Kind: "lane", ID: laneID})
	}
	return parents
}

func extractContextCandidates(raw string) []contextCandidate {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []contextCandidate
	seenURL, seenPath, seenBody := map[string]bool{}, map[string]bool{}, map[string]bool{}
	addURL := func(u, title string) {
		if nu := normalizeContextURL(u); nu != "" && !seenURL[nu] {
			seenURL[nu] = true
			out = append(out, contextCandidate{contextKind: "url", title: cmp.Or(strings.TrimSpace(title), u), url: strings.TrimSpace(u)})
		}
	}
	for _, pr := range signals.ExtractPRs(raw) {
		addURL(pr.URL, fmt.Sprintf("PR #%d (%s)", pr.Number, pr.Repo))
	}
	for _, svc := range signals.ExtractServices(raw) {
		addURL(svc.URL, fmt.Sprintf("Service :%d (%s)", svc.Port, svc.URL))
	}
	for _, lk := range signals.ExtractLinks(raw) {
		addURL(lk.URL, lk.Title)
	}
	for _, doc := range signals.ExtractDocuments(raw) {
		if np := normalizeContextPath(doc.Path); np != "" && !seenPath[np] {
			seenPath[np] = true
			body := ""
			if doc.Location != "" {
				body = doc.Path + ":" + doc.Location
			}
			out = append(out, contextCandidate{contextKind: "file", title: cmp.Or(doc.Title, filepath.Base(doc.Path)), path: doc.Path, body: body})
		}
	}
	for _, sn := range signals.ExtractSnippets(raw) {
		if key := "snippet:" + strings.TrimSpace(sn.Code); !seenBody[key] {
			seenBody[key] = true
			out = append(out, contextCandidate{contextKind: "snippet", title: sn.Title, body: sn.Code})
		}
	}
	cleaned := signals.CleanTerminalCapture(signals.WithoutChrome(signals.StripANSI(raw)), 0)
	for _, line := range strings.Split(cleaned, "\n") {
		t := strings.TrimSpace(line)
		if m := reShellCmdLine.FindStringSubmatch(t); len(m) == 2 {
			cmd := strings.TrimSpace(m[1])
			if len(cmd) >= 6 && len(cmd) <= 240 && !seenBody["cmd:"+cmd] {
				seenBody["cmd:"+cmd] = true
				out = append(out, contextCandidate{contextKind: "command", title: compactContextLabel(cmd, 60), body: cmd})
			}
		} else if m := reGitCommitOut.FindStringSubmatch(t); len(m) == 3 && !seenBody["ref:"+m[1]] {
			seenBody["ref:"+m[1]] = true
			out = append(out, contextCandidate{contextKind: "reference", title: fmt.Sprintf("Commit %s · %s", m[1][:min(len(m[1]), 8)], compactContextLabel(m[2], 44)), body: t})
		} else if m := reGitCommitWord.FindStringSubmatch(t); len(m) == 2 && !seenBody["ref:"+m[1]] {
			seenBody["ref:"+m[1]] = true
			out = append(out, contextCandidate{contextKind: "reference", title: "Commit " + m[1][:min(len(m[1]), 10)], body: t})
		}
	}
	return out
}

func (d *Dispatcher) persistExtractedContext(ctx context.Context, actionID string, sourceRef domain.Ref, paneID, turnID, laneID, taskID string, projIDs []string, raw string) (Result, error) {
	candidates := extractContextCandidates(raw)
	existing, _ := d.store.List(ctx, domain.Query{Kind: "context", Limit: 5000})
	byURL, byPath, byHash := indexExistingContext(existing, projIDs, taskID)

	var created, reused []domain.Record
	ignored := 0
	for _, c := range candidates {
		props := map[string]any{"title": c.title, "contextKind": c.contextKind, "status": "active", "sourceRef": sourceRef.String()}
		for _, kv := range [][2]string{{"url", c.url}, {"path", c.path}, {"body", c.body}, {"taskId", taskID}, {"paneId", paneID}, {"turnId", turnID}, {"laneId", laneID}} {
			if kv[1] != "" {
				props[kv[0]] = kv[1]
			}
		}
		if len(projIDs) > 0 {
			props["projectId"] = projIDs[0]
		}
		chk := review.CheckCapture(ctx, d.store, "context", props, projIDs)
		if chk.Ignored {
			ignored++
			continue
		}
		rec, dup := lookupExistingContext(byURL, byPath, byHash, c, chk)
		if dup {
			reused = append(reused, rec)
		} else {
			review.StampCapture("context", props, chk.ContentHash)
			var err error
			if rec, err = d.store.Create(ctx, "context", "", props); err != nil {
				return Result{}, err
			}
			created = append(created, rec)
			recordContextIndex(byURL, byPath, byHash, rec, c, chk.ContentHash)
		}
		d.wireExtractedContextRelations(ctx, rec.Ref(), sourceRef, paneID, turnID, laneID, taskID, projIDs)
	}

	msg := fmt.Sprintf("Extracted %d new context item(s) from %s", len(created), sourceRef)
	if len(reused) > 0 {
		msg += fmt.Sprintf(" (%d already saved)", len(reused))
	}
	return Result{
		ActionID: actionID,
		Message:  msg,
		Done: map[string]any{
			"sourceRef": sourceRef.String(), "paneId": paneID, "turnId": turnID,
			"createdCount": len(created), "reusedCount": len(reused), "ignoredCount": ignored,
			"totalCount": len(created) + len(reused), "created": created, "reused": reused,
		},
	}, nil
}

func lookupExistingContext(byURL, byPath, byHash map[string]domain.Record, c contextCandidate, chk review.CheckResult) (domain.Record, bool) {
	if nu := normalizeContextURL(c.url); nu != "" {
		if ex, ok := byURL[nu]; ok {
			return ex, true
		}
	}
	if np := normalizeContextPath(c.path); np != "" {
		if ex, ok := byPath[np]; ok {
			return ex, true
		}
	}
	if chk.ContentHash != "" {
		if ex, ok := byHash[chk.ContentHash]; ok {
			return ex, true
		}
	}
	if chk.Duplicate && chk.Existing.ID != "" {
		return chk.Existing, true
	}
	return domain.Record{}, false
}

func recordContextIndex(byURL, byPath, byHash map[string]domain.Record, rec domain.Record, c contextCandidate, hash string) {
	if nu := normalizeContextURL(c.url); nu != "" {
		byURL[nu] = rec
	}
	if np := normalizeContextPath(c.path); np != "" {
		byPath[np] = rec
	}
	if hash != "" {
		byHash[hash] = rec
	}
}

func (d *Dispatcher) wireExtractedContextRelations(ctx context.Context, ctxRef, sourceRef domain.Ref, paneID, turnID, laneID, taskID string, projIDs []string) {
	_, _ = d.store.Relate(ctx, ctxRef, "derived_from", sourceRef, nil)
	if paneID != "" {
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "captured", ctxRef, nil)
	}
	if turnID != "" && sourceRef != (domain.Ref{Kind: "turn", ID: turnID}) {
		_, _ = d.store.Relate(ctx, ctxRef, "derived_from", domain.Ref{Kind: "turn", ID: turnID}, nil)
	}
	if taskID != "" {
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, EdgeHasArtifact, ctxRef, nil)
	}
	if laneID != "" {
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "lane", ID: laneID}, EdgeHasArtifact, ctxRef, nil)
	}
	for _, pid := range projIDs {
		_, _ = d.store.Relate(ctx, ctxRef, EdgeInProject, domain.Ref{Kind: "project", ID: pid}, nil)
	}
}

func indexExistingContext(recs []domain.Record, projIDs []string, taskID string) (byURL, byPath, byHash map[string]domain.Record) {
	byURL, byPath, byHash = map[string]domain.Record{}, map[string]domain.Record{}, map[string]domain.Record{}
	for _, rec := range recs {
		if rec.BoolProp("archived") || !sameContextScope(rec, projIDs, taskID) {
			continue
		}
		if nu := normalizeContextURL(rec.StringProp("url")); nu != "" {
			byURL[nu] = rec
		}
		if np := normalizeContextPath(rec.StringProp("path")); np != "" {
			byPath[np] = rec
		}
		if h := strings.TrimSpace(rec.StringProp("contentHash")); h != "" {
			byHash[h] = rec
		}
	}
	return byURL, byPath, byHash
}

func sameContextScope(rec domain.Record, projIDs []string, taskID string) bool {
	recProj, recTask := strings.TrimSpace(rec.StringProp("projectId")), strings.TrimSpace(rec.StringProp("taskId"))
	if len(projIDs) > 0 {
		return slices.Contains(projIDs, recProj) || (recProj == "" && taskID != "" && recTask == taskID)
	}
	if taskID != "" {
		return recTask == taskID
	}
	return recProj == "" && recTask == ""
}

func normalizeContextURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimRight(raw, "/"))
	}
	u.Scheme, u.Host, u.Path = strings.ToLower(u.Scheme), strings.ToLower(u.Host), strings.TrimRight(u.Path, "/")
	return u.String()
}

func normalizeContextPath(raw string) string {
	if raw = strings.TrimSpace(raw); raw == "" {
		return ""
	}
	return filepath.Clean(domain.ResolveCwd(raw))
}

func compactContextLabel(s string, maxRunes int) string {
	flat := strings.Join(strings.Fields(s), " ")
	if r := []rune(flat); maxRunes > 0 && len(r) > maxRunes {
		return string(r[:maxRunes-1]) + "…"
	}
	return flat
}
