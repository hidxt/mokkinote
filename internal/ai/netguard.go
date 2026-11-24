package ai

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// SSRFBlockedError identifies a target or redirect disallowed by the outbound policy.
type SSRFBlockedError struct{}

func (*SSRFBlockedError) Error() string { return "AI upstream target blocked" }

var ErrSSRFBlocked = &SSRFBlockedError{}

var blockedNetworks = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("168.63.129.16/32"), // Azure platform virtual IP
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), // NAT64
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"), // Teredo
	netip.MustParsePrefix("2002::/16"), // 6to4
}

func allowedIP(ip netip.Addr, allowLoopback bool) bool {
	ip = ip.Unmap()
	if ip.Zone() != "" {
		return false
	}
	if ip.IsLoopback() {
		return allowLoopback
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	// Public IPv6 unicast allocations are in 2000::/3.
	if ip.Is6() && ip.As16()[0]&0xe0 != 0x20 {
		return false
	}
	for _, prefix := range blockedNetworks {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func localhostName(host string) bool {
	return strings.EqualFold(strings.TrimSuffix(host, "."), "localhost")
}

func validateTarget(target *url.URL, allowLoopback bool) error {
	if target == nil || target.Opaque != "" || target.User != nil || target.Hostname() == "" {
		return ErrSSRFBlocked
	}
	host := target.Hostname()
	ip, ipErr := netip.ParseAddr(host)
	local := localhostName(host) || (ipErr == nil && ip.Unmap().IsLoopback())
	if target.Scheme != "https" && !(target.Scheme == "http" && allowLoopback && local) {
		return ErrSSRFBlocked
	}
	if (!allowLoopback && local) || (ipErr == nil && !allowedIP(ip, allowLoopback)) {
		return ErrSSRFBlocked
	}
	return nil
}

type guardedTransport struct {
	*http.Transport
	allowLoopback bool
}

func (t guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := validateTarget(req.URL, t.allowLoopback); err != nil {
		return nil, err
	}
	resp, err := t.Transport.RoundTrip(req)
	if err == nil && resp.StatusCode >= 300 && resp.StatusCode < 400 {
		_ = resp.Body.Close()
		return nil, ErrSSRFBlocked
	}
	return resp, err
}

// NewSafeHTTPClient connects directly to validated IPs, retaining the original
// hostname for HTTP and TLS. The loopback exception is for local tests.
func NewSafeHTTPClient(timeout time.Duration, allowLoopbackForTest bool) *http.Client {
	return newSafeHTTPClient(timeout, allowLoopbackForTest, net.DefaultResolver.LookupNetIP)
}

func newSafeHTTPClient(timeout time.Duration, allowLoopbackForTest bool, lookup func(context.Context, string, string) ([]netip.Addr, error)) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, ErrSSRFBlocked
			}
			ips, err := lookup(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, ErrSSRFBlocked
			}
			for _, ip := range ips {
				if !allowedIP(ip, allowLoopbackForTest) || (localhostName(host) && !ip.Unmap().IsLoopback()) {
					return nil, ErrSSRFBlocked
				}
			}
			for _, ip := range ips {
				conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if dialErr == nil {
					return conn, nil
				}
				err = dialErr
			}
			return nil, err
		},
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    10 * time.Second,
		IdleConnTimeout:        90 * time.Second,
		MaxIdleConns:           32,
		MaxResponseHeaderBytes: 1 << 20,
	}
	return &http.Client{
		Timeout:       timeout,
		Transport:     guardedTransport{transport, allowLoopbackForTest},
		CheckRedirect: func(*http.Request, []*http.Request) error { return ErrSSRFBlocked },
	}
}
