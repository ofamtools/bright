// Package github reads the owner's pull requests from GitHub. It only reads. It takes the token
// of a login from gh for the one call and keeps it nowhere: not in a record, a log, an error or
// a command line.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/watch"
)

const endpoint = "https://api.github.com/graphql"

// Source is GitHub as the watcher reads it.
type Source struct {
	url    string
	client *http.Client
	token  func(ctx context.Context, login string) (string, error)
	logins func() ([]string, error)
}

// New is GitHub with the logins and tokens of gh.
func New() *Source {
	return &Source{url: endpoint, client: &http.Client{Timeout: 40 * time.Second}, token: ghToken, logins: ghLogins}
}

// NewWith is a Source for tests: another address, and logins and tokens that are made up.
func NewWith(url string, logins func() ([]string, error), token func(context.Context, string) (string, error)) *Source {
	return &Source{url: url, client: &http.Client{Timeout: 10 * time.Second}, token: token, logins: logins}
}

func (s *Source) Name() string { return domain.PullsSource }

func (s *Source) Accounts(context.Context) ([]string, error) { return s.logins() }

// mayRun is false in tests, which never start gh or reach GitHub unless they say so.
func mayRun() bool {
	switch strings.TrimSpace(os.Getenv("BRIGHT_NO_EXEC")) {
	case "1":
		return false
	case "0":
		return true
	}
	return !testing.Testing()
}

// ghLogins reads the logins from gh's own file, without a call to GitHub.
func ghLogins() ([]string, error) {
	if !mayRun() {
		return nil, errors.New("Bright may not run gh here")
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("gh is not installed, so nothing is read")
	}
	dir := os.Getenv("GH_CONFIG_DIR")
	if dir == "" {
		if dir = os.Getenv("XDG_CONFIG_HOME"); dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			dir = filepath.Join(home, ".config")
		}
		dir = filepath.Join(dir, "gh")
	}
	data, err := os.ReadFile(filepath.Join(dir, "hosts.yml"))
	if err != nil {
		return nil, errors.New("gh is not logged in (gh auth login)")
	}
	if out := HostLogins(string(data)); len(out) > 0 {
		return out, nil
	}
	return nil, errors.New("gh is not logged in to github.com (gh auth login)")
}

// HostLogins are the logins of github.com in the text of gh's hosts file, the active one first.
func HostLogins(hosts string) []string {
	var out []string
	active, inHost, inUsers := "", false, false
	for _, line := range strings.Split(hosts, "\n") {
		trim := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		switch {
		case trim == "" || strings.HasPrefix(trim, "#"):
		case indent == 0:
			inHost, inUsers = trim == "github.com:", false
		case !inHost:
		case trim == "users:":
			inUsers = true
		case strings.HasPrefix(trim, "user:"):
			active, inUsers = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trim, "user:")), `"'`), false
		case inUsers && indent >= 8 && strings.HasSuffix(trim, ":") && !strings.Contains(strings.TrimSuffix(trim, ":"), ":"):
			out = append(out, strings.TrimSuffix(trim, ":"))
		case inUsers && indent < 8:
			inUsers = false
		}
	}
	if active != "" {
		rest := []string{active}
		for _, name := range out {
			if name != active {
				rest = append(rest, name)
			}
		}
		out = rest
	}
	return out
}

// ghToken asks gh for the token of one login. The login is an argument; the token comes back on
// a pipe and is never an argument. The active login of gh stays as it is.
func ghToken(ctx context.Context, login string) (string, error) {
	if !mayRun() {
		return "", errors.New("Bright may not run gh here")
	}
	bin, err := exec.LookPath("gh")
	if err != nil {
		return "", errors.New("gh is not installed, so nothing is read")
	}
	if strings.HasPrefix(login, "-") || strings.ContainsAny(login, " \t\n") {
		return "", errors.New("that is no login")
	}
	out, err := exec.CommandContext(ctx, bin, "auth", "token", "--hostname", "github.com", "--user", login).Output()
	if token := strings.TrimSpace(string(out)); err == nil && token != "" {
		return token, nil
	}
	return "", fmt.Errorf("gh is not logged in as %s (gh auth login)", login)
}

// Read reads the open pull requests of one login: its own, and those that ask it for a review or
// that it reviewed. Then it asks what became of those that were open and are not among them.
func (s *Source) Read(ctx context.Context, login string, open []string) (watch.Result, error) {
	token, err := s.token(ctx, login)
	if err != nil {
		return watch.Result{}, err
	}
	var res watch.Result
	var data listData
	if err := s.call(ctx, token, listQuery, nil, &data, &res); err != nil {
		return res, err
	}
	me := data.Viewer.Login
	seen := map[string]bool{}
	add := func(nodes []pull, mine bool) {
		for _, p := range nodes {
			if p.URL == "" || seen[p.URL] {
				continue
			}
			if it, ok := p.item(me, mine); ok {
				seen[p.URL] = true
				res.Items = append(res.Items, it)
			}
		}
	}
	add(data.Mine.Nodes, true)
	add(data.Asked.Nodes, false)
	add(data.Reviewed.Nodes, false)
	var gone []string
	for _, url := range open {
		if !seen[url] {
			gone = append(gone, url)
		}
	}
	if len(gone) == 0 {
		return res, nil
	}
	if len(gone) > 40 {
		gone = gone[:40] // the rest at the next reads
	}
	q, vars := strings.Builder{}, map[string]any{}
	q.WriteString("query(")
	for i := range gone {
		fmt.Fprintf(&q, "$u%d: URI! ", i)
	}
	q.WriteString(") { rateLimit { cost remaining limit }")
	for i, url := range gone {
		fmt.Fprintf(&q, " r%d: resource(url: $u%d) { ... on PullRequest { url state isDraft updatedAt } }", i, i)
		vars[fmt.Sprintf("u%d", i)] = url
	}
	q.WriteString(" }")
	var after map[string]json.RawMessage
	if err := s.call(ctx, token, q.String(), vars, &after, &res); err != nil {
		return res, nil // the list is good; what is gone is asked again next time
	}
	for i, url := range gone {
		var p struct {
			URL, State string
			UpdatedAt  string
		}
		if json.Unmarshal(after[fmt.Sprintf("r%d", i)], &p) != nil || p.URL == "" {
			continue
		}
		it := watch.Item{Kind: "pr", KeyProp: "url", Key: url, Props: map[string]any{"reviewAsked": "", "changedAt": p.UpdatedAt}}
		switch p.State {
		case "MERGED":
			it.Gone, it.Props["status"] = true, "merged"
		case "CLOSED":
			it.Gone, it.Props["status"] = true, "closed"
		default: // still open, but nothing asks you any more
			it.Gone = true
			it.Props["myReviewAt"], it.Props["pushedAt"] = "", ""
		}
		res.Items = append(res.Items, it)
	}
	return res, nil
}

// call sends one question to GitHub. The token is only in the header of this request.
func (s *Source) call(ctx context.Context, token, query string, vars map[string]any, into any, res *watch.Result) error {
	body, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return errors.New("could not ask GitHub")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "bright")
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("GitHub did not answer in time")
		}
		return errors.New("GitHub could not be reached: no network, or it is down")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return watch.Refusal("GitHub does not take this login any more (gh auth login)")
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return errors.New("over GitHub's limit of calls: it reads again when the limit is back")
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("GitHub answered with an error (%d)", resp.StatusCode)
	}
	var out struct {
		Data   json.RawMessage
		Errors []struct{ Type, Message string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return errors.New("GitHub's answer could not be read")
	}
	for _, e := range out.Errors {
		if e.Type == "RATE_LIMITED" {
			return errors.New("over GitHub's limit of calls: it reads again when the limit is back")
		}
	}
	if len(out.Data) == 0 || string(out.Data) == "null" {
		msg := "GitHub answered with an error"
		if len(out.Errors) > 0 {
			msg += ": " + domain.OthersText(out.Errors[0].Message)
		}
		return errors.New(msg)
	}
	var rate struct {
		RateLimit struct{ Cost, Remaining, Limit int }
	}
	if json.Unmarshal(out.Data, &rate) == nil {
		res.Used += max(1, rate.RateLimit.Cost)
		res.Left, res.Max = rate.RateLimit.Remaining, rate.RateLimit.Limit
	}
	return json.Unmarshal(out.Data, into)
}
