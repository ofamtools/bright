// Package github adapts ofam.dev/o-agentkit/github to Mabuchii's watch.Source and watch.Detailer.
package github

import (
	"context"
	"errors"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/watch"
	"ofam.dev/o-agentkit/ghcli"
	kitgh "ofam.dev/o-agentkit/github"
)

// Source is GitHub as the watcher reads it.
type Source struct {
	inner *kitgh.Source
}

// New is GitHub with the logins and tokens of gh. It reads nothing before AllowExec.
func New() *Source { return NewWithConfig(nil) }

// NewWithConfig is GitHub using gh settings read dynamically before each call. It reads nothing
// before AllowExec.
func NewWithConfig(cfg func(context.Context) ghcli.Config) *Source {
	inner := kitgh.NewWithConfig(cfg)
	inner.SetUserAgent("mabuchii")
	return &Source{inner: inner}
}

// NewWith is a Source for tests: another address, and logins and tokens that are made up.
func NewWith(url string, logins func() ([]string, error), token func(context.Context, string) (string, error)) *Source {
	inner := kitgh.NewWith(url, logins, token)
	inner.SetUserAgent("mabuchii")
	return &Source{inner: inner}
}

// HostLogins are the logins of github.com in the text of gh's hosts file, the active one first.
func HostLogins(hosts string) []string { return kitgh.HostLogins(hosts) }

// AllowExec lets this Source run gh and reach GitHub. Call it before the first read.
func (s *Source) AllowExec() { s.inner.AllowExec() }

func (s *Source) Name() string                                   { return domain.PullsSource }
func (s *Source) Accounts(ctx context.Context) ([]string, error) { return s.inner.Accounts(ctx) }

// Read reads the open pull requests of one login and translates the result into watch.Result.
func (s *Source) Read(ctx context.Context, login string, open []string) (watch.Result, error) {
	res, err := s.inner.Read(ctx, login, open)
	return toWatchResult(res), toWatchErr(err)
}

// Detail reads one pull request (or single commit) as JSON and translates the rate-limit result.
func (s *Source) Detail(ctx context.Context, login, address string) ([]byte, watch.Result, error) {
	body, res, err := s.inner.DetailJSON(ctx, login, address)
	return body, toWatchResult(res), toWatchErr(err)
}

func toWatchResult(r kitgh.Result) watch.Result {
	out := watch.Result{Used: r.Used, Left: r.Left, Max: r.Max}
	if len(r.Items) > 0 {
		out.Items = make([]watch.Item, len(r.Items))
		for i, it := range r.Items {
			out.Items[i] = watch.Item{
				Kind:    it.Kind,
				KeyProp: it.KeyProp,
				Key:     it.Key,
				Props:   it.Props,
				Gone:    it.Gone,
			}
		}
	}
	return out
}

func toWatchErr(err error) error {
	var ref kitgh.Refusal
	if errors.As(err, &ref) {
		return watch.Refusal(ref)
	}
	return err
}
