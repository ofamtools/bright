package signals

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"bright/internal/domain"
	"bright/internal/store"
)

var (
	rePRURL     = regexp.MustCompile(`https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/(\d+)`)
	reHTTPURL   = regexp.MustCompile(`https?://[^\s<>"'\)\]]+`)
	reLocalSvc  = regexp.MustCompile(`(?i)(?:listening\s+on|serving\s+(?:on|at)|running\s+at|server\s+(?:started|running|listening)\s+(?:on|at)|local:\s*)\s*(https?://(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\]):(\d+)[^\s<>"'\)\]]*|(?::|localhost:|127\.0\.0\.1:)(\d{2,5}))`)
	reDocPath   = regexp.MustCompile(`(?:~/|/Users/[^\s'"\)\]]+|docs/[^\s'"\)\]]+)\.(?:md|json|html|pdf|png|svg)`)
	reCodeFence = regexp.MustCompile("(?s)```([a-zA-Z0-9_+-]*)\n(.*?)\n```")
	reAgentAsk  = regexp.MustCompile(`(?i)(?:should i|would you like|which (?:option|approach)|do you want|please confirm|approve\?|allow\?|\[y/n\]|\(y/n\))`)
)

// Extractor inspects live PTY or turn output off-thread and automatically captures
// GitHub PRs, URLs, documents/artifacts, code snippets, and agent questions into
// the universal store — wired directly to the source pane and task.
// Strictly encapsulated: zero exported fields.
type Extractor struct {
	mu    sync.Mutex
	store *store.Store
	seen  map[string]struct{}
}

// NewExtractor creates a strictly encapsulated signal Extractor backed by Store.
func NewExtractor(st *store.Store) *Extractor {
	return &Extractor{
		store: st,
		seen:  make(map[string]struct{}),
	}
}

// Scan parses text from a pane/turn and persists any newly discovered PRs, links,
// documents, code snippets, and agent questions, returning the count of new items captured.
func (e *Extractor) Scan(ctx context.Context, paneID, taskID, text string) int {
	if e.store == nil || strings.TrimSpace(text) == "" {
		return 0
	}
	captured := 0

	// 1. GitHub PR URLs
	for _, m := range rePRURL.FindAllStringSubmatch(text, -1) {
		url, repo, numStr := m[0], m[1], m[2]
		if !e.markOnce("pr:" + url) {
			continue
		}
		num, _ := strconv.Atoi(numStr)
		id := fmt.Sprintf("pr-%s", numStr)
		rec, err := e.store.Upsert(ctx, "pr", id, map[string]any{
			"title":  fmt.Sprintf("PR #%s (%s)", numStr, repo),
			"repo":   repo,
			"number": num,
			"status": "open",
			"checks": "pending",
			"url":    url,
			"paneId": paneID,
			"taskId": taskID,
		})
		if err == nil {
			e.wire(ctx, rec.Ref(), paneID, taskID)
			captured++
		}
	}

	// 2. General HTTP/HTTPS Links (excluding PR URLs and local service URLs)
	localSvcURLs := map[string]bool{}
	for _, m := range reLocalSvc.FindAllStringSubmatch(text, -1) {
		u := strings.TrimRight(strings.TrimSpace(m[1]), ".,;:)")
		if u != "" {
			localSvcURLs[u] = true
		}
	}
	for _, rawURL := range reHTTPURL.FindAllString(text, -1) {
		url := strings.TrimRight(rawURL, ".,;:)")
		if rePRURL.MatchString(url) || localSvcURLs[url] {
			continue
		}
		if !e.markOnce("link:" + url) {
			continue
		}
		rec, err := e.store.Upsert(ctx, "link", shortID("lnk", url), map[string]any{
			"title":  url,
			"url":    url,
			"topic":  "captured",
			"status": "saved",
			"paneId": paneID,
			"taskId": taskID,
		})
		if err == nil {
			e.wire(ctx, rec.Ref(), paneID, taskID)
			captured++
		}
	}

	// 3. Documents / Artifacts (.md, .json, .html, .pdf, .png, .svg)
	for _, p := range reDocPath.FindAllString(text, -1) {
		clean := strings.TrimRight(p, ".,;:)")
		if !e.markOnce("doc:" + clean) {
			continue
		}
		ext := strings.TrimPrefix(filepath.Ext(clean), ".")
		rec, err := e.store.Upsert(ctx, "document", shortID("doc", clean), map[string]any{
			"title":  filepath.Base(clean),
			"path":   clean,
			"format": ext,
			"status": "captured",
			"paneId": paneID,
			"taskId": taskID,
		})
		if err == nil {
			e.wire(ctx, rec.Ref(), paneID, taskID)
			captured++
		}
	}

	// 4. Fenced Code Snippets
	for _, m := range reCodeFence.FindAllStringSubmatch(text, -1) {
		lang := strings.TrimSpace(m[1])
		code := strings.TrimSpace(m[2])
		if len(code) < 8 {
			continue
		}
		if !e.markOnce("snip:" + code) {
			continue
		}
		firstLine := code
		if nl := strings.IndexByte(firstLine, '\n'); nl > 0 {
			firstLine = firstLine[:nl]
		}
		if len(firstLine) > 60 {
			firstLine = firstLine[:60] + "…"
		}
		if lang == "" {
			lang = "text"
		}
		rec, err := e.store.Upsert(ctx, "snippet", shortID("snp", code), map[string]any{
			"title":    fmt.Sprintf("[%s] %s", lang, firstLine),
			"language": lang,
			"code":     code,
			"paneId":   paneID,
			"taskId":   taskID,
		})
		if err == nil {
			e.wire(ctx, rec.Ref(), paneID, taskID)
			captured++
		}
	}

	// 5. Agent Questions / Needs Input prompts (grouped when multiple arrive together)
	var foundQuestions []string
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) < 6 || len(trimmed) > 220 {
			continue
		}
		if !reAgentAsk.MatchString(trimmed) {
			continue
		}
		if !e.markOnce("q:" + paneID + ":" + trimmed) {
			continue
		}
		foundQuestions = append(foundQuestions, trimmed)
	}
	groupID := ""
	groupTitle := ""
	if len(foundQuestions) > 1 {
		groupID = shortID("grp", paneID+strings.Join(foundQuestions, "\n"))
		groupTitle = fmt.Sprintf("Agent questions (%d)", len(foundQuestions))
	}
	for idx, trimmed := range foundQuestions {
		props := map[string]any{
			"title":     trimmed,
			"direction": "from_agent",
			"status":    "open",
			"paneId":    paneID,
			"taskId":    taskID,
		}
		if groupID != "" {
			props["groupId"] = groupID
			props["groupTitle"] = groupTitle
			props["groupOrder"] = idx + 1
		}
		rec, err := e.store.Upsert(ctx, "question", shortID("qst", paneID+trimmed), props)
		if err == nil {
			e.wire(ctx, rec.Ref(), paneID, taskID)
			captured++
		}
	}

	// 6. Running Local Services / Web Servers (so Focus & Pane summaries always know what servers are running!)
	for _, m := range reLocalSvc.FindAllStringSubmatch(text, -1) {
		rawURL := strings.TrimSpace(m[1])
		portStr := m[2]
		if portStr == "" {
			portStr = m[3]
		}
		port, _ := strconv.Atoi(portStr)
		if port <= 0 {
			continue
		}
		url := rawURL
		if !strings.HasPrefix(strings.ToLower(url), "http://") && !strings.HasPrefix(strings.ToLower(url), "https://") {
			url = fmt.Sprintf("http://localhost:%d", port)
		}
		url = strings.TrimRight(url, ".,;:)")
		if !e.markOnce("svc:" + paneID + ":" + url) {
			continue
		}
		rec, err := e.store.Upsert(ctx, "service", shortID("svc", paneID+":"+url), map[string]any{
			"title":  fmt.Sprintf("Service :%d", port),
			"url":    url,
			"port":   port,
			"status": "running",
			"paneId": paneID,
			"taskId": taskID,
		})
		if err == nil {
			if paneID != "" {
				_, _ = e.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "runs_service", rec.Ref(), nil)
			}
			e.wire(ctx, rec.Ref(), paneID, taskID)
			captured++
		}
	}

	return captured
}

func (e *Extractor) wire(ctx context.Context, ref domain.Ref, paneID, taskID string) {
	if paneID != "" {
		_, _ = e.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "captured", ref, nil)
	}
	if taskID != "" {
		_, _ = e.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "has_artifact", ref, nil)
	}
	// Inherit projects from the source pane and/or task onto captured signals.
	seenProj := map[string]bool{}
	inheritFrom := func(src domain.Ref) {
		if src.IsZero() {
			return
		}
		if rec, err := e.store.Get(ctx, src); err == nil {
			if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" && !seenProj[pid] {
				seenProj[pid] = true
				_, _ = e.store.Relate(ctx, ref, "in_project", domain.Ref{Kind: "project", ID: pid}, nil)
			}
		}
		if rels, err := e.store.Related(ctx, src, ""); err == nil {
			for _, rel := range rels {
				if rel.Edge != "in_project" && rel.Edge != "projectId" {
					continue
				}
				other := rel.To
				if other == src {
					other = rel.From
				}
				if other.Kind == "project" && !seenProj[other.ID] {
					seenProj[other.ID] = true
					_, _ = e.store.Relate(ctx, ref, "in_project", other, nil)
				}
			}
		}
	}
	inheritFrom(domain.Ref{Kind: "pane", ID: paneID})
	inheritFrom(domain.Ref{Kind: "task", ID: taskID})
}

func (e *Extractor) markOnce(key string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.seen[key]; exists {
		return false
	}
	e.seen[key] = struct{}{}
	return true
}

func shortID(prefix, key string) string {
	sum := sha1.Sum([]byte(key))
	return prefix + "-" + hex.EncodeToString(sum[:4])
}
