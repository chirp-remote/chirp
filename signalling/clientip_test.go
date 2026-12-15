// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

package signalling

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestForwardedForBelievesOnlyTrustedHops(t *testing.T) {
	trusted, err := ParsePrefixes("10.0.0.0/8, 127.0.0.1, ::1")
	if err != nil {
		t.Fatal(err)
	}
	clientIP := ForwardedFor(trusted)

	cases := []struct {
		name   string
		remote string
		xff    []string
		want   string
	}{
		{"direct client ignores its own header", "203.0.113.7:5000", []string{"198.51.100.1"}, "203.0.113.7"},
		{"proxy forwards the client", "127.0.0.1:4000", []string{"203.0.113.7"}, "203.0.113.7"},
		{"forged hops left of the real one are ignored", "127.0.0.1:4000", []string{"1.2.3.4, 5.6.7.8, 203.0.113.7"}, "203.0.113.7"},
		{"a chain of trusted proxies is walked", "127.0.0.1:4000", []string{"203.0.113.7, 10.1.2.3"}, "203.0.113.7"},
		{"several headers are one list", "127.0.0.1:4000", []string{"1.2.3.4", "203.0.113.7"}, "203.0.113.7"},
		{"proxy without the header is the origin", "127.0.0.1:4000", nil, "127.0.0.1"},
		{"garbage stops at the hop that wrote it", "127.0.0.1:4000", []string{"203.0.113.7, nonsense"}, "127.0.0.1"},
		{"all hops trusted gives the leftmost trusted", "127.0.0.1:4000", []string{"10.9.9.9"}, "10.9.9.9"},
		{"IPv6 proxy", "[::1]:4000", []string{"2001:db8::5"}, "2001:db8::5"},
		{"IPv4-mapped addresses are unmapped", "[::ffff:127.0.0.1]:4000", []string{"::ffff:203.0.113.7"}, "203.0.113.7"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = c.remote
			for _, h := range c.xff {
				r.Header.Add("X-Forwarded-For", h)
			}
			if got := clientIP(r); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestForwardedForWithNothingTrustedIsTheConnection(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:4000"
	r.Header.Set("X-Forwarded-For", "203.0.113.7")
	if got := ForwardedFor(nil)(r); got != "127.0.0.1" {
		t.Fatalf("got %q, want the connection's address", got)
	}
}

func TestForwardedForTrustsAUnixSocket(t *testing.T) {
	// net/http reports a Unix socket's client as "@" or "", never an IP.
	for _, remote := range []string{"@", ""} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-For", "1.2.3.4, 203.0.113.7")
		if got := ForwardedFor(nil)(r); got != "203.0.113.7" {
			t.Errorf("remote %q: got %q, want the proxy's last hop", remote, got)
		}
		r.Header.Del("X-Forwarded-For")
		if got := ForwardedFor(nil)(r); got != remote {
			t.Errorf("remote %q without the header: got %q, want one shared origin", remote, got)
		}
	}
}

func TestParsePrefixesRejectsGarbage(t *testing.T) {
	for _, s := range []string{"10.0.0.0/33", "not-an-ip", "10.0.0.0/8,,x"} {
		if _, err := ParsePrefixes(s); err == nil {
			t.Errorf("ParsePrefixes(%q) accepted it", s)
		}
	}
	got, err := ParsePrefixes(" ")
	if err != nil || len(got) != 0 {
		t.Fatalf("an empty list: got %v, %v", got, err)
	}
}

func FuzzParsePrefixes(f *testing.F) {
	for _, s := range []string{
		"127.0.0.1, 10.0.0.0/8, ::1/128",
		"",
		" ",
		"not-an-ip",
		"10.0.0.0/33",
		"::ffff:127.0.0.1",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		prefixes, err := ParsePrefixes(s)
		if err != nil {
			return
		}
		for _, p := range prefixes {
			if !p.IsValid() || p != p.Masked() {
				t.Fatalf("ParsePrefixes(%q) returned non-canonical prefix %v", s, p)
			}
		}
	})
}

func FuzzForwardedFor(f *testing.F) {
	f.Add("127.0.0.1:4000", "203.0.113.7")
	f.Add("127.0.0.1:4000", "1.2.3.4, 5.6.7.8, 127.0.0.1")
	f.Add("127.0.0.1:4000", "203.0.113.7, nonsense")
	f.Add("198.51.100.7:1234", "203.0.113.7")
	f.Add("[::ffff:127.0.0.1]:4000", "::ffff:203.0.113.7")
	f.Add("@", "203.0.113.7")

	trusted := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	clientIP := ForwardedFor(trusted)
	f.Fuzz(func(t *testing.T, remoteAddr, xff string) {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remoteAddr
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		_ = clientIP(r)

		untrusted := httptest.NewRequest("GET", "/", nil)
		untrusted.RemoteAddr = "198.51.100.7:1234"
		if xff != "" {
			untrusted.Header.Set("X-Forwarded-For", xff)
		}
		if got := clientIP(untrusted); got != "198.51.100.7" {
			t.Fatalf("untrusted client with XFF %q returned %q, want 198.51.100.7", xff, got)
		}
	})
}

func TestClientIPFromHeaderBelievesItOnlyFromATrustedPeer(t *testing.T) {
	trusted, err := ParsePrefixes("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	clientIP := ClientIPFromHeader(trusted, "CF-Connecting-IP")

	cases := []struct {
		name   string
		remote string
		header string
		xff    string
		want   string
	}{
		{"trusted peer vouches for the header", "127.0.0.1:4000", "203.0.113.7", "", "203.0.113.7"},
		{"a forged header from an untrusted peer is ignored", "198.51.100.9:4000", "203.0.113.7", "", "198.51.100.9"},
		{"X-Forwarded-For is not read in its place", "127.0.0.1:4000", "", "203.0.113.7", "127.0.0.1"},
		{"the header wins over X-Forwarded-For", "127.0.0.1:4000", "203.0.113.7", "192.0.2.1", "203.0.113.7"},
		{"a missing header leaves the peer as origin", "127.0.0.1:4000", "", "", "127.0.0.1"},
		{"garbage leaves the peer as origin", "127.0.0.1:4000", "nonsense", "", "127.0.0.1"},
		{"a list is not one address", "127.0.0.1:4000", "1.2.3.4, 203.0.113.7", "", "127.0.0.1"},
		{"IPv6", "127.0.0.1:4000", "2001:db8::5", "", "2001:db8::5"},
		{"IPv4-mapped is unmapped", "127.0.0.1:4000", "::ffff:203.0.113.7", "", "203.0.113.7"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = c.remote
			if c.header != "" {
				r.Header.Set("CF-Connecting-IP", c.header)
			}
			if c.xff != "" {
				r.Header.Set("X-Forwarded-For", c.xff)
			}
			if got := clientIP(r); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestClientIPFromHeaderTrustsAUnixSocket(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "@"
	r.Header.Set("CF-Connecting-IP", "203.0.113.7")
	if got := ClientIPFromHeader(nil, "CF-Connecting-IP")(r); got != "203.0.113.7" {
		t.Fatalf("got %q", got)
	}
}
