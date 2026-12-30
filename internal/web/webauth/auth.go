// Package webauth holds shared local Web UI authentication token helpers,
// URL matching for automatic authenticated browser handoff, and safe redirect helpers.
package webauth

import (
	"cmp"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	// TokenFileName is the 0600 file written beside the SQLite DB or daemon socket.
	TokenFileName = "web-auth.token"
	// DefaultPort is the default Bright local Web UI TCP port.
	DefaultPort = "7420"
)

// AuthTokenPath returns the 0600 token file path beside a file-backed DB or socket, or "".
func AuthTokenPath(dbOrSockPath string) string {
	p := strings.TrimSpace(dbOrSockPath)
	if p == "" || p == ":memory:" || strings.HasPrefix(p, "file:") {
		return ""
	}
	return filepath.Join(filepath.Dir(p), TokenFileName)
}

// ReadTokenFile reads a persisted auth token directly from path (returns "" if missing or too short).
func ReadTokenFile(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	tok := strings.TrimSpace(string(raw))
	if len(tok) < 32 {
		return ""
	}
	return tok
}

// ReadAuthToken reads the local Web API auth token from beside dbOrSockPath.
func ReadAuthToken(dbOrSockPath string) string {
	if p := AuthTokenPath(dbOrSockPath); p != "" {
		if raw, err := os.ReadFile(p); err == nil {
			return strings.TrimSpace(string(raw))
		}
	}
	return ""
}

// GenerateAuthToken returns a random 32-byte hex-encoded authentication token.
func GenerateAuthToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate web auth token: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// WriteTokenFile atomically writes token to path with mode 0600.
func WriteTokenFile(path, token string) error {
	if path == "" || token == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp-%d", path, os.Getpid())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(token + "\n")
	if err := cmp.Or(werr, f.Chmod(0o600), f.Close()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// RemoveTokenFileIfMatch removes path only when its contents still match token.
func RemoveTokenFileIfMatch(path, token string) {
	if path == "" || token == "" {
		return
	}
	if raw, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(raw)) == token {
		_ = os.Remove(path)
	}
}

// ConstantTimeEqual returns true when both non-empty strings match in constant time.
func ConstantTimeEqual(got, want string) bool {
	return want != "" && got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// WithAuthToken appends the local auth token as ?token=... for browser handoff.
func WithAuthToken(targetURL, token string) string {
	token = strings.TrimSpace(token)
	u, err := url.Parse(targetURL)
	if targetURL == "" || token == "" || err != nil {
		return targetURL
	}
	q := u.Query()
	q.Set("token", token)
	u.RawQuery = q.Encode()
	return u.String()
}

// IsLoopbackHost reports whether host (without port) is localhost or a loopback IP.
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	ip := net.ParseIP(h)
	return h == "localhost" || strings.HasSuffix(h, ".localhost") || (ip != nil && ip.IsLoopback())
}

// HostWithoutPort splits a host[:port] value into bare host and port.
func HostWithoutPort(hostport string) (host, port string) {
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		return h, p
	}
	return strings.Trim(hostport, "[]"), ""
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

// IsLocalWebURL reports whether targetURL points at the running local Bright Web server
// (same host/port as activeWebURL, or loopback on the active Web port / default port 7420).
func IsLocalWebURL(targetURL, activeWebURL string) bool {
	tu, err := url.Parse(strings.TrimSpace(targetURL))
	if err != nil || (tu.Scheme != "http" && tu.Scheme != "https") || tu.Host == "" {
		return false
	}
	tHost := tu.Hostname()
	tPort := effectivePort(tu)

	if strings.TrimSpace(activeWebURL) != "" {
		au, aerr := url.Parse(strings.TrimSpace(activeWebURL))
		if aerr == nil && au.Host != "" {
			aHost := au.Hostname()
			aPort := effectivePort(au)
			if strings.EqualFold(tu.Host, au.Host) {
				return true
			}
			if tPort == aPort {
				if IsLoopbackHost(tHost) && (IsLoopbackHost(aHost) || isWildcardHost(aHost)) {
					return true
				}
				if isWildcardHost(aHost) && isLocalInterfaceIP(tHost) {
					return true
				}
			}
			return false
		}
	}
	return IsLoopbackHost(tHost) && tPort == DefaultPort
}

// AuthenticateLocalURL appends ?token=<token> when targetURL targets the running
// local Bright Web server; external URLs are returned unchanged so tokens never leak.
func AuthenticateLocalURL(targetURL, activeWebURL, token string) string {
	token = strings.TrimSpace(token)
	if token == "" || !IsLocalWebURL(targetURL, activeWebURL) {
		return targetURL
	}
	return WithAuthToken(targetURL, token)
}

// SafeNextPath validates a post-login redirect target, ensuring it is a relative
// same-origin path (starting with "/" and not "//") and falling back to "/".
func SafeNextPath(raw string) string {
	next := strings.TrimSpace(raw)
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\r\n") {
		return "/"
	}
	if u, err := url.Parse(next); err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return next
}

func isWildcardHost(host string) bool {
	h := strings.Trim(strings.TrimSpace(host), "[]")
	if h == "" || h == "0.0.0.0" || h == "::" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsUnspecified()
}

func isLocalInterfaceIP(host string) bool {
	ip := net.ParseIP(strings.Trim(strings.TrimSpace(host), "[]"))
	if ip == nil {
		return false
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		var ifaceIP net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ifaceIP = v.IP
		case *net.IPAddr:
			ifaceIP = v.IP
		}
		if ifaceIP != nil && ifaceIP.Equal(ip) {
			return true
		}
	}
	return false
}
