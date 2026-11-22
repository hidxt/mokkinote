package config

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const AppVersion = "0.1.0-m1"

// Config holds runtime configuration for the MokkiNote server and CLI tools.
type Config struct {
	Addr           string
	DataDir        string
	DBPath         string
	ManifestPath   string
	MasterKeyFile  string
	MasterKeyEnv   string
	SetupToken     string
	TrustedProxies []netip.Prefix
	HTTPS          bool
	InstanceOrigin string
	DefaultTZ      string
}

// LoadFromEnv loads configuration from MOKKINOTE_* environment variables with safe defaults.
func LoadFromEnv() (*Config, error) {
	dataDir := strings.TrimSpace(os.Getenv("MOKKINOTE_DATA_DIR"))
	if dataDir == "" {
		dataDir = "./data"
	}
	absDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}

	dbPath := strings.TrimSpace(os.Getenv("MOKKINOTE_DB_PATH"))
	if dbPath == "" {
		dbPath = filepath.Join(absDataDir, "mokkinote.db")
	}
	absDBPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, fmt.Errorf("resolve db path: %w", err)
	}

	manifestPath := strings.TrimSpace(os.Getenv("MOKKINOTE_MANIFEST_PATH"))
	if manifestPath == "" {
		// Default outside DataDir to satisfy S1 physical key/data separation.
		manifestPath = filepath.Join(filepath.Dir(absDataDir), "keys", "key-manifest.json")
	}
	absManifestPath, err := filepath.Abs(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("resolve manifest path: %w", err)
	}

	addr := strings.TrimSpace(os.Getenv("MOKKINOTE_ADDR"))
	if addr == "" {
		addr = "127.0.0.1:8080"
	}

	proxies, err := ParseTrustedProxies(os.Getenv("MOKKINOTE_TRUSTED_PROXIES"))
	if err != nil {
		return nil, err
	}

	defaultTZ := strings.TrimSpace(os.Getenv("MOKKINOTE_TIMEZONE"))
	if defaultTZ == "" {
		defaultTZ = "Asia/Shanghai"
	}
	if err := ValidateTimezone(defaultTZ); err != nil {
		return nil, err
	}

	httpsEnabled := strings.EqualFold(strings.TrimSpace(os.Getenv("MOKKINOTE_HTTPS")), "true") ||
		strings.TrimSpace(os.Getenv("MOKKINOTE_HTTPS")) == "1"

	return &Config{
		Addr:           addr,
		DataDir:        absDataDir,
		DBPath:         absDBPath,
		ManifestPath:   absManifestPath,
		MasterKeyFile:  strings.TrimSpace(os.Getenv("MOKKINOTE_MASTER_KEY_FILE")),
		MasterKeyEnv:   strings.TrimSpace(os.Getenv("MOKKINOTE_MASTER_KEY")),
		SetupToken:     strings.TrimSpace(os.Getenv("MOKKINOTE_SETUP_TOKEN")),
		TrustedProxies: proxies,
		HTTPS:          httpsEnabled,
		InstanceOrigin: strings.TrimRight(strings.TrimSpace(os.Getenv("MOKKINOTE_INSTANCE_ORIGIN")), "/"),
		DefaultTZ:      defaultTZ,
	}, nil
}

// ParseTrustedProxies parses a comma-separated list of IPs or CIDRs.
func ParseTrustedProxies(raw string) ([]netip.Prefix, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	out := make([]netip.Prefix, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.Contains(p, "/") {
			pref, err := netip.ParsePrefix(p)
			if err != nil {
				return nil, fmt.Errorf("invalid trusted proxy CIDR %q: %w", p, err)
			}
			out = append(out, pref.Masked())
		} else {
			addr, err := netip.ParseAddr(p)
			if err != nil {
				return nil, fmt.Errorf("invalid trusted proxy IP %q: %w", p, err)
			}
			addr = addr.Unmap()
			out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
		}
	}
	return out, nil
}

// ValidateTimezone ensures tz is a valid explicit IANA timezone (rejects "Local").
func ValidateTimezone(tz string) error {
	tz = strings.TrimSpace(tz)
	if tz == "" || tz == "Local" || len(tz) > 128 {
		return fmt.Errorf("invalid timezone %q", tz)
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("unknown IANA timezone %q: %w", tz, err)
	}
	return nil
}

// IsTrustedProxy reports whether remoteIP belongs to the configured TRUSTED_PROXIES allowlist.
func (c *Config) IsTrustedProxy(remoteIP netip.Addr) bool {
	if !remoteIP.IsValid() || len(c.TrustedProxies) == 0 {
		return false
	}
	remoteIP = remoteIP.Unmap()
	for _, pref := range c.TrustedProxies {
		if pref.Contains(remoteIP) {
			return true
		}
	}
	return false
}

// ResolveClientIP resolves the authoritative client IP per SECURITY.md M2:
// ignores X-Forwarded-For / X-Real-IP unless RemoteAddr is explicitly in TRUSTED_PROXIES.
func (c *Config) ResolveClientIP(r *http.Request) string {
	remoteAddr := parseRemoteIP(r.RemoteAddr)
	if !remoteAddr.IsValid() {
		return "unknown"
	}
	if !c.IsTrustedProxy(remoteAddr) {
		return remoteAddr.String()
	}
	// Walk X-Forwarded-For right-to-left and pick the first non-trusted hop.
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		hops := strings.Split(xff, ",")
		for i := len(hops) - 1; i >= 0; i-- {
			hopStr := strings.TrimSpace(hops[i])
			addr, err := netip.ParseAddr(hopStr)
			if err != nil {
				continue
			}
			addr = addr.Unmap()
			if !c.IsTrustedProxy(addr) {
				return addr.String()
			}
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		if addr, err := netip.ParseAddr(xri); err == nil {
			return addr.Unmap().String()
		}
	}
	return remoteAddr.String()
}

// IsSecureRequest reports whether the request arrived over HTTPS (TLS or trusted proxy X-Forwarded-Proto).
func (c *Config) IsSecureRequest(r *http.Request) bool {
	if c.HTTPS || r.TLS != nil {
		return true
	}
	remoteAddr := parseRemoteIP(r.RemoteAddr)
	if c.IsTrustedProxy(remoteAddr) {
		proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
		if strings.EqualFold(proto, "https") {
			return true
		}
	}
	return false
}

// IsSecureOrLoopback enforces SECURITY.md M4: RecoveryKey plaintext may only be sent over
// HTTPS or direct loopback (127.0.0.1 / ::1).
func (c *Config) IsSecureOrLoopback(r *http.Request) bool {
	if c.IsSecureRequest(r) {
		return true
	}
	remoteAddr := parseRemoteIP(r.RemoteAddr)
	if !remoteAddr.IsValid() {
		return false
	}
	// If behind a proxy, verify resolved client IP is also loopback.
	if c.IsTrustedProxy(remoteAddr) {
		resolved, err := netip.ParseAddr(c.ResolveClientIP(r))
		return err == nil && resolved.Unmap().IsLoopback()
	}
	return remoteAddr.Unmap().IsLoopback()
}

func parseRemoteIP(remoteAddr string) netip.Addr {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}
