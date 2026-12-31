package daemon

import (
	"context"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/watch"
	"ofam.dev/mabuchii/internal/watch/github"
	"ofam.dev/o-agentkit/ghcli"
)

// startSourceWatch reads the owner's pull requests in the background: once for all windows.
func (s *Server) startSourceWatch() *watch.Watcher {
	w := watch.New(s.store, s.gitHub(), s.pullOptions)
	w.Start()
	return w
}

// AllowGitHub lets this Server run gh and read GitHub as the owner. Only the program itself says
// so, see Serve: a Server that a test starts reads nothing. Call it before Start.
func (s *Server) AllowGitHub() { s.readGitHub = true }

func (s *Server) gitHub() *github.Source {
	src := github.NewWithConfig(s.ghConfig)
	if s.readGitHub {
		src.AllowExec()
	}
	return src
}

// ghConfig reads the gh.* settings before each call, so changes take effect without a restart.
func (s *Server) ghConfig(ctx context.Context) ghcli.Config {
	value := func(id string) string {
		rec, err := s.store.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		if err != nil {
			return ""
		}
		return strings.TrimSpace(rec.StringProp("value"))
	}
	return ghcli.Config{
		Bin:       value(domain.GHBinSetting),
		Cwd:       value(domain.GHCwdSetting),
		ConfigDir: value(domain.GHConfigDirSetting),
		Host:      value(domain.GHHostSetting),
	}
}

func (s *Server) stopSourceWatch() {
	s.mu.Lock()
	w := s.sources
	s.sources = nil
	s.mu.Unlock()
	if w != nil {
		w.Stop()
	}
}

// unseenSlower is how much less often it reads while no window of Mabuchii is open: every 20
// minutes with the setting as it is made.
const unseenSlower = 4

// pullOptions reads the settings before each read, so that a changed setting needs no restart.
func (s *Server) pullOptions(ctx context.Context) watch.Options {
	value := func(id, fallback string) string {
		rec, err := s.store.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		if err != nil {
			return fallback
		}
		return rec.StringProp("value")
	}
	minutes, err := strconv.Atoi(strings.TrimSpace(value(domain.PullsReadEverySetting, "5")))
	if err != nil || minutes < 0 {
		minutes = 5
	}
	opts := watch.Options{On: value(domain.PullsPageSetting, "true") == "true", Every: time.Duration(minutes) * time.Minute}
	s.mu.RLock()
	windows := len(s.subs)
	s.mu.RUnlock()
	if windows == 0 {
		opts.Every *= unseenSlower
	}
	for _, name := range strings.Split(value(domain.PullsAccountsSetting, ""), ",") {
		if name = strings.TrimSpace(name); name != "" {
			opts.Accounts = append(opts.Accounts, name)
		}
	}
	if value(domain.PullsReposSetting, domain.PullsAllRepos) == domain.PullsKnownRepos {
		repos, _ := s.store.List(ctx, domain.Query{Kind: "repo"})
		opts.Keep = func(it watch.Item) bool {
			name, _ := it.Props["repo"].(string)
			for _, r := range repos {
				remote := strings.TrimSuffix(strings.ToLower(r.StringProp("remote")), ".git")
				if name != "" && (strings.HasSuffix(remote, "/"+strings.ToLower(name)) || strings.HasSuffix(remote, ":"+strings.ToLower(name))) {
					return true
				}
			}
			return false
		}
	}
	return opts
}
