package config

import (
	"crypto/tls"
	"net/http/httptest"
	"testing"
)

func TestResolveClientIP_AntiXFFSpoofing(t *testing.T) {
	// Default: no trusted proxies -> X-Forwarded-For MUST be ignored (M2).
	cfg := &Config{}
	req := httptest.NewRequest("POST", "http://example.com/api/v1/auth/login", nil)
	req.RemoteAddr = "203.0.113.10:54321"
	req.Header.Set("X-Forwarded-For", "1.2.3.4, 5.6.7.8")
	req.Header.Set("X-Real-IP", "9.9.9.9")

	if got := cfg.ResolveClientIP(req); got != "203.0.113.10" {
		t.Fatalf("expected direct remote IP 203.0.113.10, got %q", got)
	}

	// With trusted proxy CIDR, walk XFF right-to-left skipping trusted hops.
	proxies, err := ParseTrustedProxies("10.0.0.0/8, 127.0.0.1")
	if err != nil {
		t.Fatalf("ParseTrustedProxies: %v", err)
	}
	cfg.TrustedProxies = proxies
	req2 := httptest.NewRequest("POST", "http://example.com/api/v1/auth/login", nil)
	req2.RemoteAddr = "10.0.1.5:44321"
	req2.Header.Set("X-Forwarded-For", "198.51.100.7, 198.51.100.99, 10.0.0.2")
	if got := cfg.ResolveClientIP(req2); got != "198.51.100.99" {
		t.Fatalf("expected first untrusted hop 198.51.100.99, got %q", got)
	}
}

func TestIsSecureOrLoopback_M4(t *testing.T) {
	cfg := &Config{}

	// Loopback HTTP allowed.
	rLocal := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/bootstrap/init", nil)
	rLocal.RemoteAddr = "127.0.0.1:50000"
	if !cfg.IsSecureOrLoopback(rLocal) {
		t.Fatal("expected loopback HTTP to be allowed")
	}

	// Non-loopback plaintext HTTP rejected.
	rRemoteHTTP := httptest.NewRequest("POST", "http://192.168.1.50:8080/api/v1/bootstrap/init", nil)
	rRemoteHTTP.RemoteAddr = "192.168.1.10:50000"
	rRemoteHTTP.Header.Set("X-Forwarded-Proto", "https") // untrusted proxy spoof!
	if cfg.IsSecureOrLoopback(rRemoteHTTP) {
		t.Fatal("expected non-loopback HTTP with spoofed X-Forwarded-Proto to be rejected")
	}

	// Direct TLS allowed.
	rTLS := httptest.NewRequest("POST", "https://notes.example.com/api/v1/bootstrap/init", nil)
	rTLS.RemoteAddr = "198.51.100.20:50000"
	rTLS.TLS = &tls.ConnectionState{}
	if !cfg.IsSecureOrLoopback(rTLS) {
		t.Fatal("expected direct TLS request to be allowed")
	}

	// Trusted proxy with X-Forwarded-Proto: https allowed.
	proxies, _ := ParseTrustedProxies("10.0.0.1")
	cfg.TrustedProxies = proxies
	rProxyHTTPS := httptest.NewRequest("POST", "http://notes.example.com/api/v1/bootstrap/init", nil)
	rProxyHTTPS.RemoteAddr = "10.0.0.1:50000"
	rProxyHTTPS.Header.Set("X-Forwarded-Proto", "https")
	rProxyHTTPS.Header.Set("X-Forwarded-For", "198.51.100.20")
	if !cfg.IsSecureOrLoopback(rProxyHTTPS) {
		t.Fatal("expected trusted proxy X-Forwarded-Proto: https to be allowed")
	}
}

func TestValidateTimezone(t *testing.T) {
	if err := ValidateTimezone("Asia/Shanghai"); err != nil {
		t.Fatalf("expected Asia/Shanghai valid: %v", err)
	}
	if err := ValidateTimezone("UTC"); err != nil {
		t.Fatalf("expected UTC valid: %v", err)
	}
	if err := ValidateTimezone("Local"); err == nil {
		t.Fatal("expected Local to be rejected")
	}
	if err := ValidateTimezone("Mars/Olympus"); err == nil {
		t.Fatal("expected invalid timezone to be rejected")
	}
}
