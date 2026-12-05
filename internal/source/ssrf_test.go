package source

import (
	"context"
	"errors"
	"net"
	"net/url"
	"testing"
)

func TestBlockedIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.255.255.254", "::1",
		"10.0.0.1", "10.255.255.255", "172.16.0.1", "172.31.255.255", "192.168.0.1",
		"169.254.169.254", "169.254.170.2", "100.100.100.200", "192.0.0.192",
		"100.64.0.1", "0.0.0.0", "255.255.255.255", "224.0.0.1", "239.1.1.1",
		"fd00:ec2::254", "fd12:3456::1", "fe80::1", "::", "ff02::1",
	}
	for _, text := range blocked {
		ip := net.ParseIP(text)
		if ip == nil {
			t.Fatalf("ParseIP(%q) failed", text)
		}
		if !blockedIP(ip) {
			t.Errorf("blockedIP(%s) = false, want true", text)
		}
	}

	public := []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:4700:4700::1111", "2001:4860:4860::8888"}
	for _, text := range public {
		ip := net.ParseIP(text)
		if ip == nil {
			t.Fatalf("ParseIP(%q) failed", text)
		}
		if blockedIP(ip) {
			t.Errorf("blockedIP(%s) = true, want false", text)
		}
	}
}

func TestParseTargetURL(t *testing.T) {
	valid := []string{"http://example.com/sub", "https://example.com:8443/sub?a=1", "HTTP://example.com/"}
	for _, raw := range valid {
		if _, err := parseTargetURL(raw); err != nil {
			t.Errorf("parseTargetURL(%q) = %v, want valid", raw, err)
		}
	}
	invalid := []string{"", "ftp://example.com/sub", "file:///etc/passwd", "https://", "javascript:alert(1)"}
	for _, raw := range invalid {
		if _, err := parseTargetURL(raw); err == nil {
			t.Errorf("parseTargetURL(%q) succeeded, want error", raw)
		}
	}
}

func TestRedactedURL(t *testing.T) {
	u, err := url.Parse("https://user:pass@example.com:8443/sub/path?token=secret#frag")
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	if got, want := redactedURL(u), "https://example.com:8443/sub/path"; got != want {
		t.Errorf("redactedURL = %q, want %q", got, want)
	}
}

func TestFetchBlocksPrivateTargets(t *testing.T) {
	targets := []string{
		"http://127.0.0.1:1/sub",
		"http://localhost:1/sub",
		"http://10.0.0.1/sub",
		"http://172.16.0.1/sub",
		"http://192.168.1.1/sub",
		"http://169.254.169.254/latest/meta-data",
		"http://100.100.100.200/latest/meta-data",
		"http://[::1]:1/sub",
		"http://[fd00:ec2::254]/latest/meta-data",
	}
	fetcher := NewFetcher(FetcherOptions{})
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			_, err := fetcher.Fetch(context.Background(), FetchRequest{URL: target})
			if err == nil {
				t.Fatalf("Fetch(%q) succeeded, want SSRF rejection", target)
			}
			var fetchErr *FetchError
			if !errors.As(err, &fetchErr) {
				t.Fatalf("error = %T %v, want *FetchError", err, err)
			}
			if fetchErr.Code != CodeSSRF {
				t.Errorf("code = %q, want %q (error: %v)", fetchErr.Code, CodeSSRF, err)
			}
		})
	}
}
