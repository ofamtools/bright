// Package sharecmd implements the `bright web token` and `bright web share` CLI subcommands.
package sharecmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/web"
)

// TokenOptions configures `bright web token`.
type TokenOptions struct {
	CopyClip bool
	JSONOut  bool
}

// ShareOptions configures `bright web share`.
type ShareOptions struct {
	TTLMinutes int
	Password   string
	Provider   string
	CopyClip   bool
	Detach     bool
	Stop       bool
	Status     bool
	JSONOut    bool
}

// RunToken prints (and optionally copies) the active Web auth token and URLs.
func RunToken(dbPath, sockPath string, opts TokenOptions, stdout io.Writer) error {
	dc, err := daemon.EnsureRunning(dbPath, sockPath)
	if err != nil {
		return fmt.Errorf("connect bright daemon: %w", err)
	}
	defer dc.Detach()
	st, err := dc.Status()
	if err != nil {
		return err
	}
	tok := cmp.Or(web.ReadAuthToken(st.DBPath), web.ReadAuthToken(dbPath), web.ReadAuthToken(st.SocketPath), web.ReadAuthToken(sockPath))
	if tok == "" {
		return errors.New("no active web auth token found (is Bright Web UI running?)")
	}
	copied := false
	if opts.CopyClip {
		if err := dispatch.CopyClipboardSync(tok); err != nil {
			return fmt.Errorf("copy token to clipboard: %w", err)
		}
		copied = true
	}
	uploadURL := ""
	if base := cmp.Or(st.WebLANURL, st.WebURL); base != "" {
		uploadURL = strings.TrimRight(base, "/") + "/upload"
	}
	if opts.JSONOut {
		b, _ := json.MarshalIndent(map[string]any{
			"token": tok, "webUrl": st.WebURL, "lanUrl": st.WebLANURL,
			"uploadUrl": uploadURL, "tlsEnabled": st.WebTLSEnabled,
			"shareUrl": st.WebShareURL, "copied": copied,
		}, "", "  ")
		_, err = fmt.Fprintln(stdout, string(b))
		return err
	}
	_, _ = fmt.Fprintf(stdout, "Web URL:    %s\n", st.WebURL)
	if st.WebLANURL != "" {
		_, _ = fmt.Fprintf(stdout, "LAN URL:    %s\n", st.WebLANURL)
	}
	if uploadURL != "" {
		_, _ = fmt.Fprintf(stdout, "Upload URL: %s\n", uploadURL)
	}
	if st.WebShareURL != "" {
		_, _ = fmt.Fprintf(stdout, "Share URL:  %s/upload\n", strings.TrimRight(st.WebShareURL, "/"))
	}
	_, _ = fmt.Fprintf(stdout, "Auth Token: %s\n", tok)
	if copied {
		_, _ = fmt.Fprintln(stdout, "Copied token to clipboard.")
	}
	return nil
}

// RunShare starts, inspects, or stops an ephemeral HTTPS share tunnel session.
func RunShare(ctx context.Context, dbPath, sockPath string, opts ShareOptions, stdout io.Writer) error {
	dc, err := daemon.EnsureRunning(dbPath, sockPath)
	if err != nil {
		return fmt.Errorf("connect bright daemon: %w", err)
	}
	defer dc.Detach()
	if opts.Stop {
		st, err := dc.StopWebShare()
		if err != nil {
			return err
		}
		if opts.JSONOut {
			b, _ := json.MarshalIndent(st, "", "  ")
			_, err = fmt.Fprintln(stdout, string(b))
			return err
		}
		_, err = fmt.Fprintln(stdout, "Stopped ephemeral web share tunnel.")
		return err
	}
	if opts.Status {
		st, err := dc.WebShareStatus()
		if err != nil {
			return err
		}
		if opts.JSONOut {
			b, _ := json.MarshalIndent(st, "", "  ")
			_, err = fmt.Fprintln(stdout, string(b))
			return err
		}
		if !st.Active {
			_, err = fmt.Fprintln(stdout, "No active web share tunnel.")
			return err
		}
		_, err = fmt.Fprintf(stdout, "Active (%s) · %s · Password: %s · Expires in %ds\n", st.Provider, st.UploadURL, st.Password, st.RemainingSec)
		return err
	}

	st, err := dc.StartWebShare(opts.TTLMinutes, opts.Password, opts.Provider)
	if err != nil {
		return err
	}
	copied := false
	if opts.CopyClip {
		if err := dispatch.CopyClipboardSync(fmt.Sprintf("%s\nPassword: %s", st.UploadURL, st.Password)); err != nil {
			return fmt.Errorf("copy share info: %w", err)
		}
		copied = true
	}
	if opts.JSONOut {
		b, _ := json.MarshalIndent(st, "", "  ")
		_, err = fmt.Fprintln(stdout, string(b))
		return err
	}
	_, _ = fmt.Fprintf(stdout, "Share Provider: %s\nUpload Shelf:   %s\nPassword:       %s\nExpires At:     %s (%dm)\n",
		st.Provider, st.UploadURL, st.Password, st.ExpiresAt.Local().Format(time.Kitchen), max(1, st.RemainingSec/60))
	if st.Hint != "" {
		_, _ = fmt.Fprintf(stdout, "Hint:           %s\n", st.Hint)
	}
	if copied {
		_, _ = fmt.Fprintln(stdout, "Copied upload URL and password to clipboard.")
	}
	if opts.Detach {
		_, _ = fmt.Fprintln(stdout, "Running in daemon; stop anytime with `bright web share --stop`.")
		return nil
	}
	_, _ = fmt.Fprintln(stdout, "Press Ctrl-C to stop sharing early (auto-expires at TTL).")
	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	wait := time.NewTimer(time.Until(st.ExpiresAt))
	defer wait.Stop()
	select {
	case <-sigCtx.Done():
		_, _ = dc.StopWebShare()
		_, _ = fmt.Fprintln(stdout, "\nStopped web share tunnel.")
	case <-wait.C:
		_, _ = fmt.Fprintln(stdout, "\nWeb share tunnel expired.")
	}
	return nil
}
