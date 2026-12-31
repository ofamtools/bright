package daemon

import (
	"context"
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
	return ghcli.Config{
		Bin:       s.store.SettingString(ctx, domain.GHBinSetting, ""),
		Cwd:       s.store.SettingString(ctx, domain.GHCwdSetting, ""),
		ConfigDir: s.store.SettingString(ctx, domain.GHConfigDirSetting, ""),
		Host:      s.store.SettingString(ctx, domain.GHHostSetting, ""),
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
	minutes := s.store.SettingInt(ctx, domain.PullsReadEverySetting, 5)
	if minutes < 0 {
		minutes = 5
	}
	opts := watch.Options{On: s.store.SettingBool(ctx, domain.PullsPageSetting, true), Every: time.Duration(minutes) * time.Minute}
	s.mu.RLock()
	windows := len(s.subs)
	s.mu.RUnlock()
	if windows == 0 {
		opts.Every *= unseenSlower
	}
	for _, name := range strings.Split(s.store.SettingString(ctx, domain.PullsAccountsSetting, ""), ",") {
		if name = strings.TrimSpace(name); name != "" {
			opts.Accounts = append(opts.Accounts, name)
		}
	}
	if s.store.SettingString(ctx, domain.PullsReposSetting, domain.PullsAllRepos) == domain.PullsKnownRepos {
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
