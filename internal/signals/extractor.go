package signals

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/review"
	"ofam.dev/mabuchii/internal/store"
)

const (
	// SettingCoalesceContinuations controls whether rapid continuation edits from the
	// same pane (e.g. typing a URL or file path) update the recent artifact in place.
	SettingCoalesceContinuations = "signals.coalesce_continuations"

	// SettingPinPromptArtifacts controls whether artifacts captured from user-submitted
	// prompts are automatically starred, pinned, and attached to active projects so they
	// float to the top and remain immediately reusable.
	SettingPinPromptArtifacts = "signals.pin_prompt_artifacts"

	defaultCoalesceWindow = 15 * time.Second
	maxRecentPerPaneKind  = 32
)

type scanOptions struct {
	fromUserPrompt bool
	fromHook       bool
	promote        bool
	typing         Typing
	window         time.Duration
}

// CapturedItem describes one signal record created or updated in place during a scan.
type CapturedItem struct {
	Ref       domain.Ref `json:"ref"`
	Kind      string     `json:"kind"`
	ID        string     `json:"id"`
	Value     string     `json:"value"`
	UpdateID  string     `json:"updateId,omitempty"`
	Coalesced bool       `json:"coalesced,omitempty"`
	Source    string     `json:"source,omitempty"`
}

// ScanReport summarizes newly created and coalesced/updated artifacts from one ScanDetailed call.
type ScanReport struct {
	Created int            `json:"created"`
	Updated int            `json:"updated"`
	Items   []CapturedItem `json:"items,omitempty"`
}

// recentCapture is a pure value snapshot of a recently captured artifact for one (pane, kind).
type recentCapture struct {
	Kind      string
	ID        string
	Value     string
	SeenKey   string
	UpdatedAt time.Time
	Whole     bool // a hook gave it, so it is no beginning of something longer
	Older     bool // the record was there before it was typed here
	Typed     bool // it stood in an input box, so more of it can follow
}

// Extractor inspects live PTY, turn, or structured hook output off-thread and
// automatically captures GitHub PRs, URLs, files/documents, code snippets,
// services, commands, and questions into the universal store — wired directly
// to the source pane, task, and inherited projects.
// Strictly encapsulated: zero exported fields.
type Extractor struct {
	mu             sync.Mutex
	store          *store.Store
	seen           map[string]struct{}
	recent         map[string][]recentCapture // key: paneID + "\x00" + kind
	lastHook       map[string]time.Time       // key: paneID
	subagents      *subagentTracker           // live ephemeral subagents (hook + transcript)
	coalesceWindow time.Duration
	nowFn          func() time.Time
	hookPanes      paneLocks // one hook event of a pane at a time
	turnWrites     paneLocks // held while a pane's turn is read and written
}

// NewExtractor creates a strictly encapsulated signal Extractor backed by Store.
func NewExtractor(st *store.Store) *Extractor {
	return &Extractor{
		store:          st,
		seen:           make(map[string]struct{}),
		recent:         make(map[string][]recentCapture),
		lastHook:       make(map[string]time.Time),
		subagents:      newSubagentTracker(),
		coalesceWindow: defaultCoalesceWindow,
		nowFn:          time.Now,
	}
}

// SetNowFunc overrides the wall clock used for continuation coalescing windows (for deterministic tests).
func (e *Extractor) SetNowFunc(fn func() time.Time) {
	e.mu.Lock()
	if fn == nil {
		e.nowFn = time.Now
	} else {
		e.nowFn = fn
	}
	e.mu.Unlock()
}

// SetCoalesceWindow overrides the rapid-continuation coalescing duration.
func (e *Extractor) SetCoalesceWindow(d time.Duration) {
	e.mu.Lock()
	if d > 0 {
		e.coalesceWindow = d
	}
	e.mu.Unlock()
}

func (e *Extractor) now() time.Time {
	e.mu.Lock()
	fn := e.nowFn
	e.mu.Unlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

func (e *Extractor) window() time.Duration {
	e.mu.Lock()
	d := e.coalesceWindow
	e.mu.Unlock()
	if d <= 0 {
		return defaultCoalesceWindow
	}
	return d
}

// boolSetting reads a boolean setting from the store, returning fallback if missing.
func (e *Extractor) boolSetting(ctx context.Context, id string, fallback bool) bool {
	if e.store == nil {
		return fallback
	}
	rec, err := e.store.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return fallback
	}
	val, ok := rec.Prop("value")
	if !ok || val == nil {
		return fallback
	}
	switch b := val.(type) {
	case bool:
		return b
	case string:
		s := strings.ToLower(strings.TrimSpace(b))
		if s == "" {
			return fallback
		}
		return s != "false" && s != "0" && s != "no" && s != "off"
	default:
		return fallback
	}
}

// coalesceEnabled reads `setting:signals.coalesce_continuations` (default true).
func (e *Extractor) coalesceEnabled(ctx context.Context) bool {
	return e.boolSetting(ctx, SettingCoalesceContinuations, true)
}

// pinPromptArtifactsEnabled reads `setting:signals.pin_prompt_artifacts` (default true).
func (e *Extractor) pinPromptArtifactsEnabled(ctx context.Context) bool {
	return e.boolSetting(ctx, SettingPinPromptArtifacts, true)
}

// captureCodeFilesEnabled reads `setting:signals.capture_code_files` (default false).
func (e *Extractor) captureCodeFilesEnabled(ctx context.Context) bool {
	return e.boolSetting(ctx, domain.CodeFileCaptureSetting, false)
}

// separateCodeFilesEnabled reads `setting:signals.separate_code_files` (default true).
func (e *Extractor) separateCodeFilesEnabled(ctx context.Context) bool {
	return e.boolSetting(ctx, domain.CodeFileSeparateNounSetting, true)
}

// fileKindForPath classifies a captured file path as code_file, document, or skipped ("", "")
// when it is a source code/build file and `signals.capture_code_files` is disabled.
func (e *Extractor) fileKindForPath(ctx context.Context, path, format string) (kind, idPrefix string) {
	if domain.IsCodeFilePath(path) || domain.IsCodeFormat(format) {
		if !e.captureCodeFilesEnabled(ctx) {
			return "", ""
		}
		if e.separateCodeFilesEnabled(ctx) {
			return domain.CodeFileKind, "code"
		}
		return "document", "doc"
	}
	return "document", "doc"
}

// Scan parses text from a pane/turn and persists any newly discovered PRs, links,
// documents/files, code snippets, questions, and services, coalescing rapid typing
// continuations in place and returning the count of newly created records.
func (e *Extractor) Scan(ctx context.Context, paneID, taskID, text string) int {
	return e.ScanDetailed(ctx, paneID, taskID, text).Created
}

// ScanDetailed parses text from a pane/turn, persists newly discovered signals,
// coalesces rapid continuations from the same pane in place (unless disabled via
// setting `signals.coalesce_continuations`), and returns a detailed report.
func (e *Extractor) ScanDetailed(ctx context.Context, paneID, taskID, text string) ScanReport {
	return e.scan(ctx, paneID, taskID, text, scanOptions{})
}

func (e *Extractor) scan(ctx context.Context, paneID, taskID, text string, opts scanOptions) ScanReport {
	var report ScanReport
	if e.store == nil || strings.TrimSpace(text) == "" {
		return report
	}
	paneID = strings.TrimSpace(paneID)
	taskID = strings.TrimSpace(taskID)
	if opts.fromUserPrompt && taskID == "" && paneID != "" {
		taskID = e.resolvePaneTaskID(ctx, paneID)
	}
	shellPane := e.isShellPane(ctx, paneID)
	coalesce := e.coalesceEnabled(ctx)
	opts.window = e.windowOf(ctx)

	applyPromptProps := func(props map[string]any) {
		if !opts.fromUserPrompt {
			return
		}
		props["fromUserPrompt"] = true
		props["captureSource"] = "user_prompt"
		if opts.promote {
			props["starred"] = true
			props["pinned"] = true
		}
	}

	record := func(item CapturedItem, ok bool) {
		if !ok {
			return
		}
		report.Items = append(report.Items, item)
		if item.Coalesced {
			report.Updated++
		} else {
			report.Created++
		}
	}

	// Interactive shell screen scans only discover running local dev services:
	// arbitrary terminal output (ls, git status, logs, diffs) must never spawn
	// bogus documents, links, snippets, or questions.
	if !opts.fromUserPrompt && !opts.fromHook && shellPane {
		services := ExtractServices(text)
		svcSet := make(map[string]bool, len(services))
		for _, svc := range services {
			svcSet[svc.URL] = true
		}
		for _, svc := range services {
			props := map[string]any{
				"title":  fmt.Sprintf("Service :%d", svc.Port),
				"url":    svc.URL,
				"port":   svc.Port,
				"status": "running",
				"paneId": paneID,
				"taskId": taskID,
			}
			seenKey := "svc:" + paneID + ":" + svc.URL
			item, ok := e.persistSignalOpts(ctx, paneID, taskID, "service", shortID("svc", paneID+":"+svc.URL), svc.URL, seenKey, props, svcSet, coalesce, opts)
			if ok {
				if paneID != "" {
					_, _ = e.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "runs_service", item.Ref, nil)
				}
				record(item, true)
			}
		}
		return report
	}

	// 1. GitHub PR URLs
	prs := ExtractPRs(text)
	prSet := make(map[string]bool, len(prs))
	for _, pr := range prs {
		prSet[pr.URL] = true
	}
	for _, pr := range prs {
		id := fmt.Sprintf("pr-%d", pr.Number)
		props := map[string]any{
			"title":  fmt.Sprintf("PR #%d (%s)", pr.Number, pr.Repo),
			"repo":   pr.Repo,
			"number": pr.Number,
			"status": "open",
			"checks": "pending",
			"url":    pr.URL,
			"paneId": paneID,
			"taskId": taskID,
		}
		applyPromptProps(props)
		item, ok := e.persistSignalOpts(ctx, paneID, taskID, "pr", id, pr.URL, "pr:"+pr.URL, props, prSet, coalesce, opts)
		record(item, ok)
	}

	// 2. General HTTP/HTTPS Links (excluding PR URLs and local service URLs)
	links := ExtractLinks(text)
	linkSet := make(map[string]bool, len(links))
	for _, lnk := range links {
		linkSet[lnk.URL] = true
	}
	for _, lnk := range links {
		props := map[string]any{
			"title":  lnk.Title,
			"url":    lnk.URL,
			"topic":  "captured",
			"status": "saved",
			"paneId": paneID,
			"taskId": taskID,
		}
		applyPromptProps(props)
		item, ok := e.persistSignalOpts(ctx, paneID, taskID, "link", shortID("lnk", lnk.URL), lnk.URL, "link:"+lnk.URL, props, linkSet, coalesce, opts)
		record(item, ok)
	}

	// 3. Documents / Code Files (absolute, home, relative, file:// URIs, bare filenames)
	docs := ExtractDocuments(text)
	docSet := make(map[string]bool, len(docs))
	for _, d := range docs {
		docSet[d.Path] = true
	}
	for _, d := range docs {
		kind, idPrefix := e.fileKindForPath(ctx, d.Path, d.Format)
		if kind == "" {
			continue
		}
		props := map[string]any{
			"title":  d.Title,
			"path":   d.Path,
			"format": d.Format,
			"status": "captured",
			"paneId": paneID,
			"taskId": taskID,
		}
		if kind == domain.CodeFileKind {
			if lang := domain.CodeLanguage(d.Path, d.Format); lang != "" {
				props["language"] = lang
			}
		}
		if d.Location != "" {
			props["location"] = d.Location
		}
		applyPromptProps(props)
		item, ok := e.persistSignalOpts(ctx, paneID, taskID, kind, shortID(idPrefix, d.Path), d.Path, kind+":"+d.Path, props, docSet, coalesce, opts)
		record(item, ok)
	}

	// 4. Fenced Code Snippets
	snippets := ExtractSnippets(text)
	snipSet := make(map[string]bool, len(snippets))
	for _, sn := range snippets {
		snipSet[sn.Code] = true
	}
	for _, sn := range snippets {
		props := map[string]any{
			"title":    sn.Title,
			"language": sn.Language,
			"code":     sn.Code,
			"paneId":   paneID,
			"taskId":   taskID,
		}
		applyPromptProps(props)
		item, ok := e.persistSignalOpts(ctx, paneID, taskID, "snippet", shortID("snp", sn.Code), sn.Code, "snip:"+sn.Code, props, snipSet, coalesce, opts)
		record(item, ok)
	}

	// 5. Questions (agent-asked and owner-asked; grouped when multiple agent questions arrive together)
	// Skip when scanning user-submitted prompts or interactive shell panes so user questions and
	// shell command output never create open from_agent decision/question records.
	if !opts.fromUserPrompt && !shellPane && e.boolSetting(ctx, domain.ScreenQuestionsSetting, false) {
		questions := ExtractQuestions(text)
		qSet := make(map[string]bool, len(questions))
		agentNewCount := 0
		var agentGroupTexts []string
		for _, q := range questions {
			qSet[q.Text] = true
			if q.Direction == "from_agent" && !e.isSeen("q:"+paneID+":"+q.Text) {
				agentNewCount++
				agentGroupTexts = append(agentGroupTexts, q.Text)
			}
		}
		groupID := ""
		groupTitle := ""
		if agentNewCount > 1 {
			groupID = shortID("grp", paneID+strings.Join(agentGroupTexts, "\n"))
			groupTitle = fmt.Sprintf("Agent questions (%d)", agentNewCount)
		}
		agentIdx := 0
		for _, q := range questions {
			props := map[string]any{
				"title":     q.Text,
				"direction": q.Direction,
				"status":    "open",
				"paneId":    paneID,
				"taskId":    taskID,
			}
			if q.Direction == "from_agent" && groupID != "" {
				agentIdx++
				props["groupId"] = groupID
				props["groupTitle"] = groupTitle
				props["groupOrder"] = agentIdx
			}
			applyPromptProps(props)
			seenKey := "q:" + paneID + ":" + q.Text
			item, ok := e.persistSignalOpts(ctx, paneID, taskID, "question", shortID("qst", paneID+q.Text), q.Text, seenKey, props, qSet, coalesce, opts)
			record(item, ok)
		}
	}

	// 6. Running Local Services / Web Servers
	services := ExtractServices(text)
	svcSet := make(map[string]bool, len(services))
	for _, svc := range services {
		svcSet[svc.URL] = true
	}
	for _, svc := range services {
		props := map[string]any{
			"title":  fmt.Sprintf("Service :%d", svc.Port),
			"url":    svc.URL,
			"port":   svc.Port,
			"status": "running",
			"paneId": paneID,
			"taskId": taskID,
		}
		applyPromptProps(props)
		seenKey := "svc:" + paneID + ":" + svc.URL
		item, ok := e.persistSignalOpts(ctx, paneID, taskID, "service", shortID("svc", paneID+":"+svc.URL), svc.URL, seenKey, props, svcSet, coalesce, opts)
		if ok {
			if paneID != "" {
				_, _ = e.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "runs_service", item.Ref, nil)
			}
			record(item, true)
		}
	}

	return report
}

// persistSignal either skips an already-seen signal, updates a recent rapid continuation
// from the same pane in place, or creates a brand-new record wired to pane/task/project.
func (e *Extractor) persistSignal(
	ctx context.Context,
	paneID, taskID, kind, defaultID, value, seenKey string,
	props map[string]any,
	currentValues map[string]bool,
	coalesce bool,
) (CapturedItem, bool) {
	return e.persistSignalOpts(ctx, paneID, taskID, kind, defaultID, value, seenKey, props, currentValues, coalesce, scanOptions{})
}

func (e *Extractor) persistSignalOpts(
	ctx context.Context,
	paneID, taskID, kind, defaultID, value, seenKey string,
	props map[string]any,
	currentValues map[string]bool,
	coalesce bool,
	opts scanOptions,
) (CapturedItem, bool) {
	if coalesce && opts.typing.isHalf(value) {
		return CapturedItem{}, false
	}
	if !opts.fromUserPrompt && props["source"] != "hook" && e.isSeen(seenKey) {
		return CapturedItem{}, false
	}
	chk := review.CheckCapture(ctx, e.store, kind, props, e.resolveProjectIDs(ctx, paneID, taskID))
	if chk.Ignored {
		return CapturedItem{}, false
	}
	if chk.Duplicate && chk.Existing.ID != "" && (chk.Existing.ID != defaultID || props["source"] != "hook") {
		e.mu.Lock()
		e.seen[seenKey] = struct{}{}
		e.mu.Unlock()
		if opts.fromUserPrompt && opts.promote {
			rec, changed, err := e.promoteExistingArtifact(ctx, chk.Existing, paneID, taskID)
			return CapturedItem{Ref: rec.Ref(), Kind: rec.Kind, ID: rec.ID, Value: value, UpdateID: rec.ID, Coalesced: true, Source: "user_prompt"}, err == nil && changed
		}
		return CapturedItem{Ref: chk.Existing.Ref(), Kind: chk.Existing.Kind, ID: chk.Existing.ID, Value: value, UpdateID: chk.Existing.ID, Coalesced: true, Source: domain.FormatValue(props["captureSource"])}, e.wire(ctx, chk.Existing.Ref(), paneID, taskID)
	}
	review.StampCapture(kind, props, chk.ContentHash)
	now := e.now()
	win := opts.window
	if win <= 0 {
		win = e.window()
	}
	bucket := kind
	if kind == "document" || kind == domain.CodeFileKind {
		bucket = "file"
	}
	rk := paneID + "\x00" + bucket

	e.mu.Lock()
	if _, exists := e.seen[seenKey]; exists {
		if opts.fromUserPrompt {
			targetID := defaultID
			for _, rc := range e.recent[rk] {
				if rc.Value == value {
					targetID = rc.ID
					break
				}
			}
			e.mu.Unlock()
			if existing, found := e.lookupExistingArtifact(ctx, kind, targetID, value); found {
				if opts.promote {
					rec, changed, err := e.promoteExistingArtifact(ctx, existing, paneID, taskID)
					if err != nil || !changed {
						return CapturedItem{}, false
					}
					return CapturedItem{
						Ref:       rec.Ref(),
						Kind:      kind,
						ID:        rec.ID,
						Value:     value,
						UpdateID:  rec.ID,
						Coalesced: true,
						Source:    "user_prompt",
					}, true
				}
				if !e.wire(ctx, existing.Ref(), paneID, taskID) {
					return CapturedItem{}, false
				}
				return CapturedItem{
					Ref:       existing.Ref(),
					Kind:      kind,
					ID:        existing.ID,
					Value:     value,
					UpdateID:  existing.ID,
					Coalesced: true,
					Source:    "user_prompt",
				}, true
			}
			if !opts.promote {
				return CapturedItem{}, false
			}
			rec, err := e.store.Upsert(ctx, kind, targetID, props)
			if err != nil {
				return CapturedItem{}, false
			}
			e.wire(ctx, rec.Ref(), paneID, taskID)
			return CapturedItem{
				Ref:    rec.Ref(),
				Kind:   kind,
				ID:     rec.ID,
				Value:  value,
				Source: "user_prompt",
			}, true
		}

		// Allow structured hook enrichments to patch an existing record with richer fields,
		// while keeping ordinary PTY rescans strictly idempotent.
		if src, _ := props["source"].(string); src != "hook" {
			e.mu.Unlock()
			return CapturedItem{}, false
		}
		// Find the existing ID (may have been coalesced under a prior ID).
		targetID := defaultID
		for _, rc := range e.recent[rk] {
			if rc.Value == value {
				targetID = rc.ID
				break
			}
		}
		e.mu.Unlock()
		targetID = e.migratedCodeFileID(ctx, kind, targetID, value)
		rec, err := e.store.Upsert(ctx, kind, targetID, props)
		if err != nil {
			return CapturedItem{}, false
		}
		e.wire(ctx, rec.Ref(), paneID, taskID)
		return CapturedItem{
			Ref:       rec.Ref(),
			Kind:      kind,
			ID:        rec.ID,
			Value:     value,
			UpdateID:  rec.ID,
			Coalesced: true,
			Source:    "hook",
		}, true
	}

	// Check for a rapid continuation from the same pane & kind within the window.
	var matchIdx = -1
	var matched recentCapture
	if coalesce && paneID != "" {
		entries := pruneRecent(e.recent[rk], now, win)
		e.recent[rk] = entries
		for i := len(entries) - 1; i >= 0; i-- {
			cand := entries[i]
			// If the previous value is STILL present as a distinct token in the current scan,
			// it was not edited in place — treat the new value as a separate artifact.
			if cand.Whole || currentValues != nil && currentValues[cand.Value] {
				continue
			}
			if cand.continues(kind, value, opts.fromUserPrompt) {
				matchIdx = i
				matched = cand
				break
			}
		}
	}

	if matchIdx >= 0 {
		_, wasSeen := e.seen[matched.SeenKey]
		// Remove old seenKey when retracting so retyping the longer form updates cleanly again.
		if strings.HasPrefix(matched.Value, value) {
			delete(e.seen, matched.SeenKey)
		}
		e.seen[seenKey] = struct{}{}

		// For PRs, IDs are semantic (`pr-<number>`); if the PR number itself changed while typing
		// (e.g. `pull/1` -> `pull/123`), migrate cleanly to the new semantic ID.
		// Likewise if typing a path completed a code file extension (`~/proj/ex` -> `~/proj/ex.go`),
		// migrate cleanly from document to code_file without leaving a partial document behind.
		migrateKind := matched.Kind != "" && matched.Kind != kind
		migrateID := (kind == "pr" && matched.ID != defaultID) || migrateKind
		targetID := matched.ID
		if migrateID {
			targetID = defaultID
		}
		e.recent[rk][matchIdx] = recentCapture{
			Kind:      kind,
			ID:        targetID,
			Value:     value,
			SeenKey:   seenKey,
			UpdatedAt: now,
			Older:     matched.Older && !migrateID,
			Typed:     matched.Typed && !opts.fromUserPrompt,
		}
		e.mu.Unlock()

		if migrateID {
			rec, older, err := e.moveCapture(ctx, matched, domain.Ref{Kind: kind, ID: targetID}, props)
			if err != nil {
				e.takeBack(rk, value, seenKey, matched, wasSeen)
				return CapturedItem{}, false
			}
			if older {
				e.markOlder(rk, value)
			}
			e.wire(ctx, rec.Ref(), paneID, taskID)
			src, _ := props["source"].(string)
			return CapturedItem{
				Ref:       rec.Ref(),
				Kind:      kind,
				ID:        rec.ID,
				Value:     value,
				UpdateID:  matched.ID,
				Coalesced: true,
				Source:    src,
			}, true
		}

		// Update the existing record in place!
		ref := domain.Ref{Kind: kind, ID: targetID}
		rec, err := e.store.Patch(ctx, ref, props)
		if err != nil {
			rec, err = e.store.Upsert(ctx, kind, targetID, props)
			if err != nil {
				return CapturedItem{}, false
			}
		}
		e.wire(ctx, rec.Ref(), paneID, taskID)
		src, _ := props["source"].(string)
		return CapturedItem{
			Ref:       rec.Ref(),
			Kind:      kind,
			ID:        rec.ID,
			Value:     value,
			UpdateID:  targetID,
			Coalesced: true,
			Source:    src,
		}, true
	}

	// Brand-new signal.
	e.seen[seenKey] = struct{}{}
	if paneID != "" {
		entries := pruneRecent(e.recent[rk], now, win)
		entries = append(entries, recentCapture{
			Kind:      kind,
			ID:        defaultID,
			Value:     value,
			SeenKey:   seenKey,
			UpdatedAt: now,
			Whole:     !coalesce && props["source"] == "hook",
			Typed:     opts.typing.has(value),
		})
		if len(entries) > maxRecentPerPaneKind {
			entries = entries[len(entries)-maxRecentPerPaneKind:]
		}
		e.recent[rk] = entries
	}
	e.mu.Unlock()

	if opts.fromUserPrompt {
		if existing, found := e.lookupExistingArtifact(ctx, kind, defaultID, value); found {
			if existing.ID != defaultID && paneID != "" {
				e.updateRecentID(rk, value, existing.ID)
			}
			if opts.promote {
				rec, changed, err := e.promoteExistingArtifact(ctx, existing, paneID, taskID)
				if err != nil || !changed {
					return CapturedItem{}, false
				}
				return CapturedItem{
					Ref:       rec.Ref(),
					Kind:      kind,
					ID:        rec.ID,
					Value:     value,
					UpdateID:  rec.ID,
					Coalesced: true,
					Source:    "user_prompt",
				}, true
			}
			if !e.wire(ctx, existing.Ref(), paneID, taskID) {
				return CapturedItem{}, false
			}
			return CapturedItem{
				Ref:       existing.Ref(),
				Kind:      kind,
				ID:        existing.ID,
				Value:     value,
				UpdateID:  existing.ID,
				Coalesced: true,
				Source:    "user_prompt",
			}, true
		}
	}

	if id := e.migratedCodeFileID(ctx, kind, defaultID, value); id != defaultID {
		defaultID = id
		if paneID != "" {
			e.updateRecentID(rk, value, id)
		}
	}
	if paneID != "" && e.has(ctx, domain.Ref{Kind: kind, ID: defaultID}) {
		e.markOlder(rk, value)
	}
	rec, err := e.store.Upsert(ctx, kind, defaultID, props)
	if err != nil {
		return CapturedItem{}, false
	}
	e.wire(ctx, rec.Ref(), paneID, taskID)
	src, _ := props["source"].(string)
	if opts.fromUserPrompt && src == "" {
		src = "user_prompt"
	}
	return CapturedItem{
		Ref:    rec.Ref(),
		Kind:   kind,
		ID:     rec.ID,
		Value:  value,
		Source: src,
	}, true
}

func pruneRecent(entries []recentCapture, now time.Time, window time.Duration) []recentCapture {
	if len(entries) == 0 {
		return entries
	}
	dst := entries[:0]
	for _, rc := range entries {
		if age := now.Sub(rc.UpdatedAt); age <= window || rc.Typed && age <= typedWindow {
			dst = append(dst, rc)
		}
	}
	return dst
}

// isContinuation reports whether next is an incremental typing/streaming continuation
// (or minor backspace correction) of prev for the given artifact kind.
func isContinuation(kind, prev, next string) bool {
	if prev == "" || next == "" || prev == next {
		return false
	}
	switch kind {
	case "link", "service":
		p := stripURLScheme(prev)
		n := stripURLScheme(next)
		if len(p) >= 3 && strings.HasPrefix(n, p) {
			return true
		}
		if len(n) >= 3 && strings.HasPrefix(p, n) {
			return true
		}
		cp := commonPrefixLen(p, n)
		// Allow small backspace typo fix (<= 4 deleted tail chars) when sharing a meaningful prefix.
		return cp >= 6 && (len(p)-cp) <= 4 && cp > strings.IndexByte(p, '/')

	case "pr":
		// Same repo prefix (https://github.com/owner/repo/pull/) with extended/edited PR number.
		pIdx := strings.LastIndex(prev, "/pull/")
		nIdx := strings.LastIndex(next, "/pull/")
		if pIdx <= 0 || pIdx != nIdx || prev[:pIdx] != next[:nIdx] {
			return false
		}
		pNum := prev[pIdx+6:]
		nNum := next[nIdx+6:]
		return strings.HasPrefix(nNum, pNum) || strings.HasPrefix(pNum, nNum)

	case "document", domain.CodeFileKind:
		if len(prev) >= 3 && strings.HasPrefix(next, prev) {
			return true
		}
		if len(next) >= 3 && strings.HasPrefix(prev, next) {
			return true
		}
		cp := commonPrefixLen(prev, next)
		if cp < 5 || (len(prev)-cp) > 4 {
			return false
		}
		// Require common prefix to extend at least 3 chars into the basename so sibling
		// files like docs/a.md and docs/b.md never falsely coalesce.
		lastSlash := strings.LastIndexByte(prev, '/')
		if lastSlash >= 0 {
			return cp >= lastSlash+1+3
		}
		return cp >= 3

	case "question", "decision":
		if len(prev) >= 6 && strings.HasPrefix(next, prev) {
			return true
		}
		if len(next) >= 6 && strings.HasPrefix(prev, next) {
			return true
		}
		cp := commonPrefixLen(prev, next)
		return cp >= 10 && (len(prev)-cp) <= 4

	case "snippet":
		if len(prev) >= 8 && strings.HasPrefix(next, prev) {
			return true
		}
		if len(next) >= 8 && strings.HasPrefix(prev, next) {
			return true
		}
		return false

	default:
		return len(prev) >= 4 && strings.HasPrefix(next, prev)
	}
}

func stripURLScheme(u string) string {
	if strings.HasPrefix(u, "https://") {
		return u[8:]
	}
	if strings.HasPrefix(u, "http://") {
		return u[7:]
	}
	return u
}

func commonPrefixLen(a, b string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

func (e *Extractor) isShellPane(ctx context.Context, paneID string) bool {
	if e.store == nil || paneID == "" {
		return false
	}
	rec, err := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
	if err != nil {
		return false
	}
	return domain.IsShellHarness(rec.StringProp("harness"))
}

func (e *Extractor) isSeen(key string) bool {
	e.mu.Lock()
	_, exists := e.seen[key]
	e.mu.Unlock()
	return exists
}

func (e *Extractor) has(ctx context.Context, ref domain.Ref) bool {
	_, err := e.store.Get(ctx, ref)
	return err == nil
}

// migratedCodeFileID gives the id under which a code file is saved. A file that was a document
// before kept its document id, so that one is used as long as nothing is saved under id.
func (e *Extractor) migratedCodeFileID(ctx context.Context, kind, id, path string) string {
	if kind != domain.CodeFileKind || e.has(ctx, domain.Ref{Kind: kind, ID: id}) {
		return id
	}
	legacy, err := e.store.Get(ctx, domain.Ref{Kind: kind, ID: shortID("doc", path)})
	if err != nil || legacy.StringProp("path") != path {
		return id
	}
	return legacy.ID
}

// moveCapture gives a record that was typed further its new noun and id, with all that it has and
// all that is linked to it, in one write. A record that was there before the typing stays where it
// is, and so does one whose new place is taken: then the other one gets the values.
func (e *Extractor) moveCapture(ctx context.Context, from recentCapture, to domain.Ref, props map[string]any) (rec domain.Record, older bool, err error) {
	taken := e.has(ctx, to)
	if from.Older || taken {
		rec, err = e.store.Upsert(ctx, to.Kind, to.ID, props)
		return rec, taken, err
	}
	kind := from.Kind
	if kind == "" {
		kind = to.Kind
	}
	patch := maps.Clone(props)
	patch["kind"], patch["id"] = to.Kind, to.ID
	rec, err = e.store.Patch(ctx, domain.Ref{Kind: kind, ID: from.ID}, patch)
	if errors.Is(err, store.ErrNotFound) { // somebody deleted it while it was typed
		rec, err = e.store.Upsert(ctx, to.Kind, to.ID, props)
		return rec, false, err
	}
	if errors.Is(err, store.ErrAlreadyExists) { // another writer created to concurrently
		rec, err = e.store.Upsert(ctx, to.Kind, to.ID, props)
		return rec, true, err
	}
	return rec, false, err
}

// takeBack forgets a move that could not be saved, so that the next look tries it again.
func (e *Extractor) takeBack(rk, value, seenKey string, was recentCapture, wasSeen bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.seen, seenKey)
	if wasSeen {
		e.seen[was.SeenKey] = struct{}{}
	}
	for i, rc := range e.recent[rk] {
		if rc.Value == value {
			e.recent[rk][i] = was
		}
	}
}

func (e *Extractor) markOlder(rk, value string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, rc := range e.recent[rk] {
		if rc.Value == value {
			e.recent[rk][i].Older = true
		}
	}
}

func (e *Extractor) updateRecentID(rk, value, id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	entries := e.recent[rk]
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Value == value {
			entries[i].ID = id
			break
		}
	}
}

func shortID(prefix, key string) string {
	sum := sha1.Sum([]byte(key))
	return prefix + "-" + hex.EncodeToString(sum[:4])
}
