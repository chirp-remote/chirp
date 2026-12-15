// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/barahn/chirp/node"
	"github.com/barahn/chirp/session"
)

func TestPrivateModeHasNoNodeIdentity(t *testing.T) {
	m, err := relayMode("private", "")
	if err != nil {
		t.Fatal(err)
	}
	if m.public || m.identity != nil {
		t.Fatalf("private mode = %+v", m)
	}
	ts := httptest.NewServer(routes(http.NotFoundHandler(), "", m.identity))
	defer ts.Close()
	resp, err := http.Get(ts.URL + node.Path)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("%s in private mode = %s, want 404", node.Path, resp.Status)
	}
}

func TestPublicModeNeedsAKeyFile(t *testing.T) {
	if _, err := relayMode("public", ""); err == nil {
		t.Fatal("public mode started without -node-key")
	}
}

func TestPublicModeServesTheNodeIdentityFromItsKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "node.key")
	m, err := relayMode("public", path)
	if err != nil {
		t.Fatal(err)
	}
	if !m.public || m.identity == nil {
		t.Fatalf("public mode = %+v", m)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("no key was created: %v", err)
	}

	ts := httptest.NewServer(routes(http.NotFoundHandler(), "", m.identity))
	defer ts.Close()
	resp, err := http.Get(ts.URL + node.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var id node.Identity
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&id) != nil || id.Key == "" {
		t.Fatalf("%s = %s, identity %+v", node.Path, resp.Status, id)
	}
}

func TestUnknownModeIsRefused(t *testing.T) {
	if _, err := relayMode("cluster", ""); err == nil {
		t.Fatal("an unknown mode was accepted")
	}
}

// A public node is the front a downloaded Chirp reaches by default: it says
// how an owner can be reached over Nostr and relays no session, so a code
// typed there has no path that skips the PAKE.
func TestPublicModeServesOnlyTheLookup(t *testing.T) {
	m, err := relayMode("public", filepath.Join(t.TempDir(), "node.key"))
	if err != nil {
		t.Fatal(err)
	}
	sm := session.NewSessionManager(0)
	defer sm.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	ts := httptest.NewServer(routes(newRelay(sm, relaySettings{mode: m}, ln).Handler(), "", m.identity))
	defer ts.Close()

	post := func(path, body string) int {
		t.Helper()
		resp, err := http.Post(ts.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if st := post("/api/redeem", `{"code":"482913","name":"Bia"}`); st != http.StatusNotFound {
		t.Errorf("redeem on a public node = %d, want 404", st)
	}
	if st := post("/api/links/x/sessions", `{"name":"Bia"}`); st != http.StatusNotFound {
		t.Errorf("a link's session on a public node = %d, want 404", st)
	}
	resp, err := http.Post(ts.URL+"/api/peers", "application/json", strings.NewReader(`{"name":"Ana"}`))
	if err != nil {
		t.Fatal(err)
	}
	var owner struct{ PeerID, Code string }
	err = json.NewDecoder(resp.Body).Decode(&owner)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("register = %s, %v", resp.Status, err)
	}
	contact := `{"key":"` + strings.Repeat("7e", 32) + `","relays":["wss://relay.example.org"]}`
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/peers/"+owner.PeerID+"/contact", strings.NewReader(contact))
	if resp, err = http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if st := post("/api/lookup", `{"code":"`+owner.Code+`"}`); st == http.StatusNotFound {
		t.Errorf("lookup on a public node = %d, want it served", st)
	}
	resp, err = http.Get(ts.URL + "/ws?role=controller&session=x")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("controller socket on a public node = %d, want 404", resp.StatusCode)
	}
}
