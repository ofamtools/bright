// Package webtls provides local LAN IPv4 discovery and self-signed ECDSA P-256
// TLS certificate generation for optional Bright local HTTPS.
package webtls

import (
	"cmp"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	certFileName = "web-tls.crt"
	keyFileName  = "web-tls.key"
)

// LocalLANIPv4s returns non-loopback, non-link-local IPv4 addresses on active
// network interfaces, ordered with private RFC1918 LAN addresses first.
func LocalLANIPv4s() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var ips []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			v4 := ip.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() || v4.IsLinkLocalMulticast() || v4.IsUnspecified() {
				continue
			}
			s := v4.String()
			if !seen[s] {
				seen[s] = true
				ips = append(ips, s)
			}
		}
	}
	slices.SortFunc(ips, func(a, b string) int {
		if pa, pb := lanRank(a), lanRank(b); pa != pb {
			return cmp.Compare(pa, pb)
		}
		return cmp.Compare(a, b)
	})
	return ips
}

func lanRank(ipStr string) int {
	ip := net.ParseIP(ipStr).To4()
	if ip == nil {
		return 9
	}
	switch {
	case ip[0] == 192 && ip[1] == 168:
		return 0
	case ip[0] == 10:
		return 1
	case ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31:
		return 2
	case ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127: // Tailscale / CGNAT
		return 3
	default:
		return 4
	}
}

// IsWildcardAddr reports whether addr binds all interfaces (0.0.0.0, ::, or empty host).
func IsWildcardAddr(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		host = strings.Trim(strings.TrimSpace(addr), "[]")
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsUnspecified()
}

// LoopbackURL rewrites a wildcard listen URL (e.g. http://0.0.0.0:7420) to 127.0.0.1:<port>.
func LoopbackURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return rawURL
	}
	if !IsWildcardAddr(u.Host) {
		return rawURL
	}
	port := u.Port()
	if port != "" {
		u.Host = net.JoinHostPort("127.0.0.1", port)
	} else {
		u.Host = "127.0.0.1"
	}
	return u.String()
}

// LANURL builds a reachable LAN URL (e.g. http://192.168.1.42:7420) from a wildcard
// or non-loopback listen URL. Returns "" when no LAN IPv4 is available.
func LANURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	host := u.Hostname()
	port := u.Port()
	if !IsWildcardAddr(u.Host) {
		ip := net.ParseIP(host)
		if ip == nil || ip.IsLoopback() {
			return ""
		}
		return u.String()
	}
	ips := LocalLANIPv4s()
	if len(ips) == 0 {
		return ""
	}
	if port != "" {
		u.Host = net.JoinHostPort(ips[0], port)
	} else {
		u.Host = ips[0]
	}
	return u.String()
}

// EnsureSelfSignedCert ensures web-tls.crt and web-tls.key exist in dataDir with
// mode 0600 and valid SANs for localhost, 127.0.0.1, ::1, and current LAN IPv4s.
func EnsureSelfSignedCert(dataDir string) (certPath, keyPath string, err error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", "", fmt.Errorf("tls cert data directory is empty")
	}
	certPath = filepath.Join(dataDir, certFileName)
	keyPath = filepath.Join(dataDir, keyFileName)
	lanIPs := LocalLANIPv4s()
	if existingCertValid(certPath, keyPath, lanIPs) {
		return certPath, keyPath, nil
	}
	certPEM, keyPEM, err := generateSelfSignedPEM(lanIPs)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", "", fmt.Errorf("create tls dir: %w", err)
	}
	if err := writeSecretFile(certPath, certPEM); err != nil {
		return "", "", fmt.Errorf("write tls cert: %w", err)
	}
	if err := writeSecretFile(keyPath, keyPEM); err != nil {
		return "", "", fmt.Errorf("write tls key: %w", err)
	}
	return certPath, keyPath, nil
}

// LoadTLSConfig returns a TLS 1.2+ server config backed by the self-signed cert in dataDir
// (or an ephemeral in-memory self-signed cert when dataDir is empty).
func LoadTLSConfig(dataDir string) (*tls.Config, error) {
	var cert tls.Certificate
	var err error
	if strings.TrimSpace(dataDir) == "" {
		certPEM, keyPEM, gerr := generateSelfSignedPEM(LocalLANIPv4s())
		if gerr != nil {
			return nil, gerr
		}
		cert, err = tls.X509KeyPair(certPEM, keyPEM)
	} else {
		certPath, keyPath, eerr := EnsureSelfSignedCert(dataDir)
		if eerr != nil {
			return nil, eerr
		}
		cert, err = tls.LoadX509KeyPair(certPath, keyPath)
	}
	if err != nil {
		return nil, fmt.Errorf("load tls keypair: %w", err)
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}, nil
}

func existingCertValid(certPath, keyPath string, lanIPs []string) bool {
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil || len(pair.Certificate) == 0 {
		return false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return false
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || now.Add(7*24*time.Hour).After(leaf.NotAfter) {
		return false
	}
	if !slices.Contains(leaf.DNSNames, "localhost") {
		return false
	}
	hasIP := func(target net.IP) bool {
		for _, ip := range leaf.IPAddresses {
			if ip.Equal(target) {
				return true
			}
		}
		return false
	}
	if !hasIP(net.ParseIP("127.0.0.1")) || !hasIP(net.ParseIP("::1")) {
		return false
	}
	for _, s := range lanIPs {
		if ip := net.ParseIP(s); ip != nil && !hasIP(ip) {
			return false
		}
	}
	return true
}

func generateSelfSignedPEM(lanIPs []string) (certPEM, keyPEM []byte, err error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate ecdsa key: %w", err)
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, nil, fmt.Errorf("generate cert serial: %w", err)
	}
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	for _, s := range lanIPs {
		if ip := net.ParseIP(s); ip != nil {
			ips = append(ips, ip)
		}
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "Mabuchii Local Web UI",
			Organization: []string{"Mabuchii Local"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, nil, fmt.Errorf("create self-signed cert: %w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal ec key: %w", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM, nil
}

func writeSecretFile(path string, data []byte) error {
	tmp := fmt.Sprintf("%s.tmp-%d", path, os.Getpid())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if err := cmp.Or(werr, f.Chmod(0o600), f.Close()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
