// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/barahn/chirp/signalling"
)

func TestHealthzAndProbe(t *testing.T) {
	relay := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	ts := httptest.NewServer(routes(relay, "", nil))
	defer ts.Close()

	if err := probe(parseEndpoint(strings.TrimPrefix(ts.URL, "http://"))); err != nil {
		t.Fatalf("probe: %v", err)
	}
	resp, err := http.Get(ts.URL + "/api/peers")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTeapot {
		t.Fatalf("other paths should reach the relay, got %s", resp.Status)
	}
}

func TestProbeFailsWithNothingListening(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	addr := strings.TrimPrefix(ts.URL, "http://")
	ts.Close()
	if err := probe(parseEndpoint(addr)); err == nil {
		t.Fatal("probe succeeded against a closed port")
	}
}

func TestUnixSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.sock")
	addr := "unix:" + path

	// A socket left behind by an earlier relay is replaced.
	stale, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = stale.Close()

	ln, err := listen(parseEndpoint(addr), 0o660)
	if err != nil {
		t.Fatalf("listen over a stale socket: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o660 {
		t.Fatalf("socket mode %v, want 0660", fi.Mode().Perm())
	}

	srv := &http.Server{Handler: routes(http.NotFoundHandler(), "", nil)}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	if err := probe(parseEndpoint(addr)); err != nil {
		t.Fatalf("probe over the socket: %v", err)
	}
}

func TestListenRefusesToReplaceAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.sock")
	if err := os.WriteFile(path, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := listen(parseEndpoint("unix:"+path), 0o660); err == nil {
		t.Fatal("listen replaced a regular file")
	}
	if b, _ := os.ReadFile(path); string(b) != "keep me" {
		t.Fatal("the file was touched")
	}
}

func TestProbeDialsLocalhostForAWildcardAddress(t *testing.T) {
	for addr, want := range map[string]string{
		":8080":          "localhost:8080",
		"0.0.0.0:8080":   "localhost:8080",
		"[::]:8080":      "localhost:8080",
		"10.0.0.5:8080":  "10.0.0.5:8080",
		"localhost:8080": "localhost:8080",
	} {
		got, err := loopbackTarget(parseEndpoint(addr))
		if err != nil || got != want {
			t.Errorf("loopbackTarget(%q) = %q, %v; want %q", addr, got, err, want)
		}
	}
}

func TestSocketModeMustBeAnOctalPermission(t *testing.T) {
	if perm, err := socketFileMode("0640"); err != nil || perm != 0o640 {
		t.Fatalf("socketFileMode(0640) = %v, %v", perm, err)
	}
	for _, bad := range []string{"", "rw-r-----", "0999", "1777"} {
		if _, err := socketFileMode(bad); err == nil {
			t.Errorf("socketFileMode(%q) accepted", bad)
		}
	}
}

func TestClientIPHeaderAcceptsOnlyKnownHeaders(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""}, {"X-Forwarded-For", ""}, {"cf-connecting-ip", "Cf-Connecting-Ip"}, {" CF-Connecting-IP ", "Cf-Connecting-Ip"}, {"True-Client-IP", "True-Client-Ip"},
	} {
		if got, err := clientIPHeader(c.in); err != nil || got != c.want {
			t.Errorf("clientIPHeader(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	if _, err := clientIPHeader("Host"); err == nil {
		t.Error("an arbitrary header was accepted")
	}
}

func TestClientIPHeaderIsBelievedOnlyFromATrustedPeer(t *testing.T) {
	trusted, err := signalling.ParsePrefixes("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	read := clientIPReader(relaySettings{trusted: trusted, clientIPHeader: "Cf-Connecting-Ip"})
	for remote, want := range map[string]string{"127.0.0.1:1": "203.0.113.7", "198.51.100.9:1": "198.51.100.9"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		r.Header.Set("CF-Connecting-IP", "203.0.113.7")
		if got := read(r); got != want {
			t.Errorf("from %s: got %q, want %q", remote, got, want)
		}
	}
}
