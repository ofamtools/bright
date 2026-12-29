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
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/watch"
	"ofam.dev/o-agentkit/ghcli"
)

const endpoint = "https://api.github.com/graphql"

// Source is GitHub as the watcher reads it.
type Source struct {
	url       string
	client    *http.Client
	config    func(context.Context) ghcli.Config
	token     func(ctx context.Context, login string) (string, error)
	logins    func(ctx context.Context) ([]string, error)
	allowExec bool // off until AllowExec, so that no test reaches the owner's gh by accident
}

// New is GitHub with the logins and tokens of gh. It reads nothing before AllowExec.
func New() *Source { return NewWithConfig(nil) }

// NewWithConfig is GitHub using gh settings read dynamically before each call. It reads nothing
// before AllowExec.
func NewWithConfig(cfg func(context.Context) ghcli.Config) *Source {
	s := &Source{client: &http.Client{Timeout: 40 * time.Second}, config: cfg}
	s.token, s.logins = s.ghToken, s.ghLogins
	return s
}

// NewWith is a Source for tests: another address, and logins and tokens that are made up.
func NewWith(url string, logins func() ([]string, error), token func(context.Context, string) (string, error)) *Source {
	var fn func(context.Context) ([]string, error)
	if logins != nil {
		fn = func(context.Context) ([]string, error) { return logins() }
	}
	return &Source{url: url, client: &http.Client{Timeout: 10 * time.Second}, token: token, logins: fn}
}

// AllowExec lets this Source run gh and reach GitHub. Call it before the first read.
func (s *Source) AllowExec() { s.allowExec = true }

func (s *Source) Name() string                                   { return domain.PullsSource }
func (s *Source) Accounts(ctx context.Context) ([]string, error) { return s.logins(ctx) }
func (s *Source) cfg(ctx context.Context) ghcli.Config {
	if s.config == nil {
		return ghcli.Config{}
	}
	return s.config(ctx)
}

func (s *Source) graphqlURL(ctx context.Context) string {
	if s.url != "" {
		return s.url
	}
	host := ghcli.Host(s.cfg(ctx))
	if host == "github.com" {
		return endpoint
	}
	return "https://" + host + "/api/graphql"
}

func (s *Source) restBaseURL(ctx context.Context) string {
	if s.url != "" {
		return strings.TrimSuffix(s.url, "/graphql")
	}
	host := ghcli.Host(s.cfg(ctx))
	if host == "github.com" {
		return "https://api.github.com"
	}
	return "https://" + host + "/api/v3"
}

// mayRun reports whether this Source may start gh or reach GitHub. BRIGHT_NO_EXEC=1 or 0 decides
// it before AllowExec does.
func (s *Source) mayRun() bool {
	switch strings.TrimSpace(os.Getenv("BRIGHT_NO_EXEC")) {
	case "1":
		return false
	case "0":
		return true
	}
	return s.allowExec
}

// ghLogins reads the logins from gh's own file, without a call to GitHub.
func (s *Source) ghLogins(ctx context.Context) ([]string, error) {
	if !s.mayRun() {
		return nil, errors.New("Bright may not run gh here")
	}
	cfg := s.cfg(ctx)
	if _, err := ghcli.ResolveBin(cfg); err != nil {
		return nil, errors.New("gh is not installed, so nothing is read")
	}
	dir, err := ghcli.ConfigDir(cfg)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "hosts.yml"))
	if err != nil {
		return nil, fmt.Errorf("gh is not logged in (no hosts.yml in %s; run gh auth login or set gh.config_dir)", dir)
	}
	host := ghcli.Host(cfg)
	if out := ghcli.HostLogins(string(data), host); len(out) > 0 {
		return out, nil
	}
	return nil, fmt.Errorf("gh is not logged in to %s (checked %s; run gh auth login or set gh.config_dir / gh.host)", host, dir)
}

// HostLogins are the logins of github.com in the text of gh's hosts file, the active one first.
func HostLogins(hosts string) []string {
	return ghcli.HostLogins(hosts, "github.com")
}

// ghToken asks gh for the token of one login. The login is an argument; the token comes back on
// a pipe and is never an argument. The active login of gh stays as it is.
func (s *Source) ghToken(ctx context.Context, login string) (string, error) {
	if !s.mayRun() {
		return "", errors.New("Bright may not run gh here")
	}
	cfg := s.cfg(ctx)
	if _, err := ghcli.ResolveBin(cfg); err != nil {
		return "", errors.New("gh is not installed, so nothing is read")
	}
	if strings.HasPrefix(login, "-") || strings.ContainsAny(login, " \t\n") {
		return "", errors.New("that is no login")
	}
	host := ghcli.Host(cfg)
	cmd, bin, err := ghcli.Command(ctx, cfg, "", "auth", "token", "--hostname", host, "--user", login)
	if err != nil {
		return "", errors.New("gh is not installed, so nothing is read")
	}
	out, err := cmd.Output()
	if token := strings.TrimSpace(string(out)); err == nil && token != "" {
		return token, nil
	}
	return "", fmt.Errorf("gh is not logged in as %s on %s (gh=%s, dir=%s; run gh auth login or set gh.bin / gh.cwd / gh.config_dir)", login, host, bin, cmd.Dir)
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.graphqlURL(ctx), bytes.NewReader(body))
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
