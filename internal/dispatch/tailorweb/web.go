// Package tailorweb implements tailored link.* and slack_message.* catalog actions.
package tailorweb

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
)

// ActionIDs returns every catalog action ID handled by tailorweb.
func ActionIDs() []string {
	return []string{"link.archive_broken", "link.ask_agent", "link.save_text", "slack_message.open_slack"}
}

// Run executes one tailored link.* or slack_message.* action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "link.archive_broken":
		return runLinkArchiveBroken(ctx, env, args)
	case "link.ask_agent":
		return runLinkAskAgent(ctx, env, args)
	case "link.save_text":
		return runLinkSaveText(ctx, env, args)
	case "slack_message.open_slack":
		return runSlackOpen(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown web tailor action %q", actionID)
	}
}

func checkLinkReachable(ctx context.Context, rawURL string, timeout time.Duration) (ok bool, reason string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return false, "empty url"
	}
	if !strings.Contains(rawURL, "://") {
		if _, err := os.Stat(domain.ResolveCwd(rawURL)); err != nil {
			return false, err.Error()
		}
		return true, ""
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return false, "invalid url"
	}
	if u.Scheme == "file" {
		if _, err := os.Stat(u.Path); err != nil {
			return false, err.Error()
		}
		return true, ""
	}
	if u.Scheme != "http" && u.Scheme != "https" || domain.Env("NO_EXEC") == "1" {
		return true, ""
	}
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return false, err.Error()
	}
	if resp, err := client.Do(req); err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode < 400 {
			return true, ""
		}
		if resp.StatusCode != http.StatusMethodNotAllowed && resp.StatusCode != http.StatusForbidden {
			return false, fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return false, err.Error()
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return false, fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return true, ""
}

func runLinkArchiveBroken(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	dryRun := tailorkit.BoolArg(args, "dryRun", false)
	timeout := time.Duration(max(1, tailorkit.IntArg(args, "timeoutSeconds", 5))) * time.Second
	var targets []domain.Record
	if id := tailorkit.StrArg(args, "id"); id != "" {
		rec, err := env.Store.Get(ctx, domain.Ref{Kind: "link", ID: id})
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		targets = []domain.Record{rec}
	} else {
		list, err := env.Store.List(ctx, domain.Query{Kind: "link", Limit: 1000})
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		for _, rec := range list {
			if !rec.BoolProp("archived") {
				targets = append(targets, rec)
			}
		}
	}
	var refs []domain.Ref
	var broken []map[string]any
	for _, rec := range targets {
		if ok, reason := checkLinkReachable(ctx, rec.StringProp("url"), timeout); !ok {
			refs = append(refs, rec.Ref())
			broken = append(broken, map[string]any{"id": rec.ID, "url": rec.StringProp("url"), "reason": reason})
		}
	}
	if len(refs) > 0 && !dryRun {
		if _, err := env.Store.ArchiveBatch(ctx, refs); err != nil {
			return tailorkit.Outcome{}, err
		}
	}
	verb := "Archived"
	if dryRun {
		verb = "Found"
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%s %d broken link(s) out of %d checked", verb, len(broken), len(targets)),
		Done:    map[string]any{"checked": len(targets), "brokenCount": len(broken), "broken": broken, "dryRun": dryRun},
	}, nil
}

func runLinkAskAgent(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("link.ask_agent", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	question, err := tailorkit.ReqArg("link.ask_agent", args, "question")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "link", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	prompt := fmt.Sprintf("Regarding link %q (%s):\n", rec.Title(), rec.StringProp("url"))
	if sum := strings.TrimSpace(rec.StringProp("summary")); sum != "" {
		prompt += "Summary: " + sum + "\n"
	}
	prompt += "\nQuestion:\n" + question
	if paneID := tailorkit.StrArg(args, "paneId"); paneID != "" {
		res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": prompt})
		return tailorkit.Outcome{Message: fmt.Sprintf("Asked pane %s about %s", paneID, rec.Title()), Done: res.Done, Warnings: res.Warnings}, err
	}
	spawnArgs := map[string]any{"title": "Ask · " + rec.Title(), "prompt": prompt}
	if tid := strings.TrimSpace(rec.StringProp("taskId")); tid != "" {
		spawnArgs["taskId"] = tid
	}
	if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
		spawnArgs["projectId"] = pid
	}
	tailorkit.PassLaunchChoice(spawnArgs, args)
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if paneRec, ok := res.Done.(domain.Record); ok && paneRec.ID != "" {
		_, _ = env.Store.Relate(ctx, paneRec.Ref(), "references", rec.Ref(), nil)
	}
	return tailorkit.Outcome{Message: fmt.Sprintf("Spawned agent to answer about %s", rec.Title()), Done: res.Done, UIEffect: "focus_agents", Warnings: res.Warnings}, nil
}

var (
	scriptStyleRe = regexp.MustCompile(`(?is)<(script|style|noscript)[^>]*>.*?</(script|style|noscript)>`)
	htmlTagRe     = regexp.MustCompile(`(?s)<[^>]+>`)
)

func htmlToPlainText(raw string) string {
	cleaned := html.UnescapeString(htmlTagRe.ReplaceAllString(scriptStyleRe.ReplaceAllString(raw, " "), "\n"))
	var lines []string
	for _, line := range strings.Split(cleaned, "\n") {
		if trimmed := strings.Join(strings.Fields(line), " "); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return strings.Join(lines, "\n")
}

func runLinkSaveText(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("link.save_text", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "link", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rawURL := strings.TrimSpace(rec.StringProp("url"))
	if rawURL == "" {
		return tailorkit.Outcome{}, errors.New("link has empty url")
	}
	var text string
	switch {
	case !strings.Contains(rawURL, "://"):
		b, rerr := os.ReadFile(domain.ResolveCwd(rawURL))
		if rerr != nil {
			return tailorkit.Outcome{}, rerr
		}
		text = string(b)
	case domain.Env("NO_EXEC") == "1":
		text = cmp.Or(rec.StringProp("summary"), rawURL)
	default:
		client := &http.Client{Timeout: 12 * time.Second}
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if rerr != nil {
			return tailorkit.Outcome{}, rerr
		}
		resp, derr := client.Do(req)
		if derr != nil {
			return tailorkit.Outcome{}, derr
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode >= 400 {
			return tailorkit.Outcome{}, fmt.Errorf("fetch %s: HTTP %d", rawURL, resp.StatusCode)
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(ct, "html") || strings.Contains(strings.ToLower(string(b[:min(256, len(b))])), "<html") {
			text = htmlToPlainText(string(b))
		} else {
			text = strings.TrimSpace(string(b))
		}
	}
	title := cmp.Or(tailorkit.StrArg(args, "title"), rec.Title(), rawURL)
	doc, err := env.Store.Create(ctx, "document", "", map[string]any{
		"title": title, "docType": "notes", "url": rawURL,
		"body": fmt.Sprintf("Source: %s\n\n%s", rawURL, text),
	})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Store.Relate(ctx, doc.Ref(), "derived_from", rec.Ref(), nil)
	if env.InheritProjs != nil {
		env.InheritProjs(ctx, doc, nil, rec.Ref())
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Saved %d bytes from %s -> %s", len(text), rec.Title(), doc.Ref()),
		Done:    map[string]any{"linkId": id, "document": doc, "bytes": len(text)},
	}, nil
}

func runSlackOpen(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("slack_message.open_slack", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "slack_message", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	target := strings.TrimSpace(rec.StringProp("url"))
	if target == "" {
		if ch := strings.TrimPrefix(strings.TrimSpace(rec.StringProp("channel")), "#"); ch != "" {
			target = "slack://channel?id=" + url.QueryEscape(ch)
		}
	}
	if target == "" {
		return tailorkit.Outcome{}, fmt.Errorf("slack message %q has no url or channel", rec.Title())
	}
	if env.OpenExternal != nil {
		env.OpenExternal(target)
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Opened Slack message %s -> %s", rec.Title(), target),
		Done:    map[string]any{"slackMessageId": id, "url": target},
	}, nil
}
