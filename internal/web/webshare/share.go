// Package webshare manages ephemeral on-demand HTTPS file-transfer share sessions
// (preferring cloudflared quick tunnels, with tailscale funnel or LAN fallback)
// protected by a short-lived transfer password and an automatic TTL shutdown timer.
package webshare

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ofamtools/o-mdweb/webauth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

const (
	// DefaultTTLMinutes is the fallback lifetime when web.share_ttl_min is unset.
	DefaultTTLMinutes = 30
	// InstallHint is shown when cloudflared is not installed on PATH.
	InstallHint = "Install cloudflared for a zero-config public HTTPS tunnel: brew install cloudflared"
)

var (
	tryCloudflareRE   = regexp.MustCompile(`https://[a-zA-Z0-9-]+\.trycloudflare\.com`)
	tailscaleFunnelRE = regexp.MustCompile(`https://[a-zA-Z0-9.-]+\.ts\.net(?::\d+)?`)
)

// StartOptions configures a new ephemeral share session.
type StartOptions struct {
	LocalURL string
	LANURL   string
	TTL      time.Duration
	Password string
	Provider string // "", "auto", "cloudflared", "tailscale", "lan"
	Store    *store.Store
}

// Status is the immutable snapshot of the active (or inactive) share session.
type Status struct {
	Active       bool      `json:"active"`
	Provider     string    `json:"provider,omitempty"`
	PublicURL    string    `json:"publicUrl,omitempty"`
	TunnelHost   string    `json:"tunnelHost,omitempty"`
	LocalURL     string    `json:"localUrl,omitempty"`
	LANURL       string    `json:"lanUrl,omitempty"`
	UploadURL    string    `json:"uploadUrl,omitempty"`
	Password     string    `json:"password,omitempty"`
	StartedAt    time.Time `json:"startedAt,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt,omitempty"`
	RemainingSec int       `json:"remainingSec,omitempty"`
	Hint         string    `json:"hint,omitempty"`
}

// Manager owns the lifecycle of at most one active ephemeral share session.
// Strictly encapsulated: zero exported fields.
type Manager struct {
	mu       sync.RWMutex
	active   bool
	provider string
	pubURL   string
	host     string
	localURL string
	lanURL   string
	password string
	hint     string
	started  time.Time
	expires  time.Time
	cancel   context.CancelFunc
	timer    *time.Timer
}

// NewManager creates an idle share tunnel manager.
func NewManager() *Manager { return &Manager{} }

// Start launches (or replaces) an ephemeral share session with a transfer password
// and automatic TTL expiration.
func (m *Manager) Start(ctx context.Context, opts StartOptions) (Status, error) {
	localURL := strings.TrimRight(strings.TrimSpace(opts.LocalURL), "/")
	if localURL == "" {
		return Status{}, errors.New("local web URL is empty")
	}
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = DefaultTTLMinutes * time.Minute
	}
	pw := strings.TrimSpace(opts.Password)
	if pw == "" {
		var err error
		pw, err = GenerateTransferPassword()
		if err != nil {
			return Status{}, err
		}
	}

	m.Stop()

	runCtx, cancel := context.WithCancel(context.Background())
	provider := strings.ToLower(strings.TrimSpace(opts.Provider))
	if provider == "" {
		provider = "auto"
	}

	var pubURL, tunnelHost, usedProvider, hint string
	switch provider {
	case "lan":
		usedProvider = "lan"
		pubURL = firstNonEmpty(strings.TrimRight(strings.TrimSpace(opts.LANURL), "/"), localURL)
	case "cloudflared", "auto":
		if bin, err := exec.LookPath("cloudflared"); err == nil && domain.Env("NO_EXEC") != "1" {
			u, err := startCloudflared(runCtx, ctx, opts.Store, bin, localURL)
			if err != nil {
				cancel()
				if provider == "cloudflared" {
					return Status{}, err
				}
				hint = fmt.Sprintf("cloudflared tunnel failed (%v); falling back to local/LAN access", err)
				usedProvider = "lan"
				pubURL = firstNonEmpty(strings.TrimRight(strings.TrimSpace(opts.LANURL), "/"), localURL)
				runCtx, cancel = context.WithCancel(context.Background())
			} else {
				usedProvider = "cloudflared"
				pubURL = u
				if parsed, perr := url.Parse(u); perr == nil {
					tunnelHost = strings.ToLower(parsed.Hostname())
				}
			}
		} else {
			usedProvider = "lan"
			pubURL = firstNonEmpty(strings.TrimRight(strings.TrimSpace(opts.LANURL), "/"), localURL)
			hint = InstallHint
		}
	case "tailscale":
		if bin, err := exec.LookPath("tailscale"); err == nil && domain.Env("NO_EXEC") != "1" {
			u, err := startTailscaleFunnel(runCtx, ctx, opts.Store, bin, localURL)
			if err != nil {
				cancel()
				return Status{}, err
			}
			usedProvider = "tailscale"
			pubURL = u
			if parsed, perr := url.Parse(u); perr == nil {
				tunnelHost = strings.ToLower(parsed.Hostname())
			}
		} else {
			cancel()
			return Status{}, errors.New("tailscale binary not found on PATH")
		}
	default:
		cancel()
		return Status{}, fmt.Errorf("unknown share provider %q (expected auto, cloudflared, tailscale, or lan)", opts.Provider)
	}

	now := time.Now().UTC()
	exp := now.Add(ttl)

	m.mu.Lock()
	m.active = true
	m.provider = usedProvider
	m.pubURL = pubURL
	m.host = tunnelHost
	m.localURL = localURL
	m.lanURL = strings.TrimRight(strings.TrimSpace(opts.LANURL), "/")
	m.password = pw
	m.hint = hint
	m.started = now
	m.expires = exp
	m.cancel = cancel
	m.timer = time.AfterFunc(ttl, func() { m.Stop() })
	st := m.statusLocked(now)
	m.mu.Unlock()

	return st, nil
}

// Stop terminates any running tunnel process and clears active share state.
func (m *Manager) Stop() Status {
	m.mu.Lock()
	cancel := m.cancel
	timer := m.timer
	m.active = false
	m.provider = ""
	m.pubURL = ""
	m.host = ""
	m.localURL = ""
	m.lanURL = ""
	m.password = ""
	m.hint = ""
	m.started = time.Time{}
	m.expires = time.Time{}
	m.cancel = nil
	m.timer = nil
	m.mu.Unlock()

	if timer != nil {
		timer.Stop()
	}
	if cancel != nil {
		cancel()
	}
	return Status{Active: false}
}

// Status returns the current share session state.
func (m *Manager) Status() Status {
	m.mu.RLock()
	st := m.statusLocked(time.Now().UTC())
	m.mu.RUnlock()
	return st
}

func (m *Manager) statusLocked(now time.Time) Status {
	if !m.active {
		return Status{Active: false}
	}
	rem := int(m.expires.Sub(now).Seconds())
	if rem < 0 {
		rem = 0
	}
	uploadBase := firstNonEmpty(m.pubURL, m.lanURL, m.localURL)
	uploadURL := ""
	if uploadBase != "" {
		uploadURL = strings.TrimRight(uploadBase, "/") + "/upload"
	}
	return Status{
		Active:       true,
		Provider:     m.provider,
		PublicURL:    m.pubURL,
		TunnelHost:   m.host,
		LocalURL:     m.localURL,
		LANURL:       m.lanURL,
		UploadURL:    uploadURL,
		Password:     m.password,
		StartedAt:    m.started,
		ExpiresAt:    m.expires,
		RemainingSec: rem,
		Hint:         m.hint,
	}
}

// MatchesPassword reports whether got equals the active session's transfer password.
func (m *Manager) MatchesPassword(got string) bool {
	m.mu.RLock()
	active, pw := m.active, m.password
	m.mu.RUnlock()
	return active && webauth.ConstantTimeEqual(got, pw)
}

// MatchesHost reports whether host (with or without port) matches the active tunnel hostname.
func (m *Manager) MatchesHost(hostport string) bool {
	m.mu.RLock()
	active, want := m.active, m.host
	m.mu.RUnlock()
	if !active || want == "" {
		return false
	}
	h, _ := webauth.HostWithoutPort(hostport)
	return strings.EqualFold(strings.TrimSpace(h), want)
}

// GenerateTransferPassword generates an easy-to-type 12-character code (xxxx-xxxx-xxxx)
// using an unambiguous alphabet (~60 bits of entropy).
func GenerateTransferPassword() (string, error) {
	const alphabet = "23456789abcdefghjkmnpqrstuvwxyz" // 31 unambiguous chars
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate transfer password: %w", err)
	}
	var out [14]byte
	idx := 0
	for i, b := range buf {
		if i == 4 || i == 8 {
			out[idx] = '-'
			idx++
		}
		out[idx] = alphabet[int(b)%len(alphabet)]
		idx++
	}
	return string(out[:]), nil
}

func mayStart(ctx context.Context, st *store.Store, binary string, args []string) error {
	if st == nil {
		return nil
	}
	return st.MayStart(ctx, domain.ProgramStart{Binary: binary, Args: args})
}

func startCloudflared(runCtx, waitCtx context.Context, st *store.Store, bin, localURL string) (string, error) {
	args := []string{"tunnel", "--url", localURL, "--no-autoupdate"}
	if strings.HasPrefix(strings.ToLower(localURL), "https://") {
		args = append(args, "--no-tls-verify")
	}
	if err := mayStart(waitCtx, st, bin, args); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(runCtx, bin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start cloudflared: %w", err)
	}
	urlCh := make(chan string, 1)
	scan := func(r io.Reader) {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if match := tryCloudflareRE.FindString(sc.Text()); match != "" {
				select {
				case urlCh <- match:
				default:
				}
			}
		}
	}
	go scan(stdout)
	go scan(stderr)
	doneCh := make(chan error, 1)
	go func() { doneCh <- cmd.Wait() }()

	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case u := <-urlCh:
		return u, nil
	case err := <-doneCh:
		return "", fmt.Errorf("cloudflared exited before publishing URL: %v", err)
	case <-waitCtx.Done():
		return "", waitCtx.Err()
	case <-timer.C:
		return "", errors.New("timed out waiting for cloudflared tunnel URL")
	}
}

func startTailscaleFunnel(runCtx, waitCtx context.Context, st *store.Store, bin, localURL string) (string, error) {
	args := []string{"funnel", localURL}
	if err := mayStart(waitCtx, st, bin, args); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(runCtx, bin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start tailscale funnel: %w", err)
	}
	urlCh := make(chan string, 1)
	scan := func(r io.Reader) {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if match := tailscaleFunnelRE.FindString(sc.Text()); match != "" {
				select {
				case urlCh <- match:
				default:
				}
			}
		}
	}
	go scan(stdout)
	go scan(stderr)
	doneCh := make(chan error, 1)
	go func() { doneCh <- cmd.Wait() }()

	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case u := <-urlCh:
		return u, nil
	case err := <-doneCh:
		return "", fmt.Errorf("tailscale funnel exited before publishing URL: %v", err)
	case <-waitCtx.Done():
		return "", waitCtx.Err()
	case <-timer.C:
		return "", errors.New("timed out waiting for tailscale funnel URL")
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
