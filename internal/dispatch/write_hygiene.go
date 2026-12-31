package dispatch

import (
	"cmp"
	"context"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

func (d *Dispatcher) markdownWebBaseURL(ctx context.Context) string {
	if u := d.activeWebURL(); u != "" {
		return u
	}
	if d.store != nil {
		return strings.TrimSpace(d.store.SettingString(ctx, "web.url", ""))
	}
	return ""
}

func (d *Dispatcher) rewriteMarkdownLinks(ctx context.Context, text string) string {
	if strings.TrimSpace(text) == "" || d.store == nil {
		return text
	}
	if !d.store.SettingBool(ctx, "web.auto_rewrite_markdown_links", true) {
		return text
	}
	base := d.markdownWebBaseURL(ctx)
	if base == "" {
		return text
	}
	return domain.RewriteMarkdownWebLinks(text, base, nil)
}

func (d *Dispatcher) isMarkdownWriteProp(ctx context.Context, kind, key string) bool {
	switch key {
	case "body", "answer", "details", "notes":
		return true
	}
	if sc := d.schemaFor(ctx, kind); sc.Kind != "" {
		if ps, ok := sc.PropertySpec(key); ok && ps.Type == domain.PropMarkdown {
			return true
		}
	}
	return false
}

func (d *Dispatcher) rewriteMarkdownProps(ctx context.Context, kind string, props map[string]any) {
	if len(props) == 0 || d.store == nil {
		return
	}
	if !d.store.SettingBool(ctx, "web.auto_rewrite_markdown_links", true) {
		return
	}
	base := d.markdownWebBaseURL(ctx)
	if base == "" {
		return
	}
	for k, v := range props {
		s, ok := v.(string)
		if !ok || strings.TrimSpace(s) == "" {
			continue
		}
		if d.isMarkdownWriteProp(ctx, kind, k) {
			props[k] = domain.RewriteMarkdownWebLinks(s, base, nil)
		}
	}
}

// resolvePageCreateTarget resolves the target page ID for page.create. When an explicit
// slug is omitted, it derives a deterministic slug from title and matches an existing
// non-archived page by ID, slug, or case-insensitive title so repeated page.create calls
// update in place instead of creating duplicates.
func (d *Dispatcher) resolvePageCreateTarget(ctx context.Context, title, explicitSlug string) (targetID string, existing domain.Record, found bool) {
	explicitSlug = strings.TrimSpace(explicitSlug)
	if explicitSlug != "" {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "page", ID: explicitSlug}); err == nil {
			return explicitSlug, rec, true
		}
		return explicitSlug, domain.Record{}, false
	}

	derived := domain.PageSlug(title)
	if derived != "" {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "page", ID: derived}); err == nil {
			if !rec.BoolProp("archived") {
				return rec.ID, rec, true
			}
		}
	}

	trimmedTitle := strings.TrimSpace(title)
	if pages, err := d.store.List(ctx, domain.Query{Kind: "page", Limit: 500}); err == nil {
		for _, p := range pages {
			if p.BoolProp("archived") {
				continue
			}
			pSlug := strings.TrimSpace(p.StringProp("slug"))
			if (derived != "" && (strings.EqualFold(p.ID, derived) || strings.EqualFold(pSlug, derived))) ||
				(trimmedTitle != "" && strings.EqualFold(strings.TrimSpace(p.Title()), trimmedTitle)) {
				return p.ID, p, true
			}
		}
	}

	if derived != "" {
		if _, err := d.store.Get(ctx, domain.Ref{Kind: "page", ID: derived}); err != nil {
			return derived, domain.Record{}, false
		}
	}
	return "", domain.Record{}, false
}

func (d *Dispatcher) preservePageCheckboxes(ctx context.Context, existing domain.Record, props map[string]any, resetChecks bool) {
	if resetChecks || d.store == nil || !d.store.SettingBool(ctx, "pages.preserve_checked_boxes", true) {
		return
	}
	if incomingBody, ok := props["body"].(string); ok {
		props["body"] = domain.PreserveMarkdownCheckboxes(existing.StringProp("body"), incomingBody)
	}
	if incomingBlocks, ok := props["blocks"]; ok && incomingBlocks != nil {
		props["blocks"] = domain.PreserveBlockCheckboxes(existing.Props["blocks"], incomingBlocks)
	}
}

// taskTitlePreservePatch builds an atomic patch when updating a task's title so
// original longer or multi-line wording is never lost when body is empty.
func (d *Dispatcher) taskTitlePreservePatch(ctx context.Context, ref domain.Ref, newTitle string) (map[string]any, bool) {
	if d.store == nil || ref.Kind != "task" || ref.ID == "" {
		return nil, false
	}
	before, err := d.store.Get(ctx, ref)
	if err != nil {
		return nil, false
	}
	if strings.TrimSpace(before.StringProp("body")) != "" {
		return nil, false
	}
	oldTitle := strings.TrimSpace(before.StringProp("title"))
	trimmedNew := strings.TrimSpace(newTitle)
	if trimmedNew == "" {
		return nil, false
	}
	if domain.IsLongTaskTitle(trimmedNew) {
		return map[string]any{
			"title": domain.CompactTaskTitle(trimmedNew),
			"body":  trimmedNew,
		}, true
	}
	if oldTitle != "" && trimmedNew != oldTitle &&
		(strings.Contains(oldTitle, "\n") || len([]rune(oldTitle)) > len([]rune(trimmedNew))) {
		return map[string]any{
			"title": newTitle,
			"body":  oldTitle,
		}, true
	}
	return nil, false
}

func (d *Dispatcher) defaultSpawnLaneID(ctx context.Context, parentID string) string {
	if lid := d.currentStoreLaneID(ctx); lid != "" {
		return lid
	}
	callerID := cmp.Or(strings.TrimSpace(parentID), d.callerPaneID(ctx, nil))
	if callerID == "" || d.store == nil {
		return ""
	}
	if paneRec, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: callerID}); err == nil {
		return strings.TrimSpace(paneRec.StringProp("laneId"))
	}
	return ""
}
