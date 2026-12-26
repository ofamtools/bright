package daemon

import (
	"context"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/watch"
	"bright/internal/watch/github"
)

// startSourceWatch reads the owner's pull requests in the background: once for all windows.
func (s *Server) startSourceWatch() *watch.Watcher {
	w := watch.New(s.store, github.New(), s.pullOptions)
	w.Start()
	return w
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

// unseenSlower is how much less often it reads while no window of Bright is open: every 20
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
