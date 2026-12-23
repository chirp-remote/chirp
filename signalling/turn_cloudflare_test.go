// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

package signalling

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/barahn/chirp/session"
)

const (
	testCFKeyID = "2b9c5ee75e3a45f034f2a9d688661035"
	testCFToken = "key-secret-that-must-never-be-logged"
)

const cfIceServers = `{"iceServers":[
 {"urls":["stun:stun.cloudflare.example:3478"]},
 {"urls":["turn:turn.cloudflare.example:3478?transport=udp","turns:turn.cloudflare.example:443?transport=tcp","https://not-turn.example"],
  "username":"user-%d","credential":"pass-%d"}]}`

// fakeCloudflare answers the credential endpoint as Cloudflare documents it.
func fakeCloudflare(t *testing.T, status int, calls *atomic.Int32, ttls *[]int) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		wantPath := "/v1/turn/keys/" + testCFKeyID + "/credentials/generate-ice-servers"
		if r.Method != http.MethodPost || r.URL.Path != wantPath {
			t.Errorf("request %s %s, want POST %s", r.Method, r.URL.Path, wantPath)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testCFToken {
			t.Errorf("Authorization = %q", got)
		}
		var body struct{ TTL int }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("body: %v", err)
		}
		*ttls = append(*ttls, body.TTL)
		w.WriteHeader(status)
		if status == http.StatusCreated {
			_, _ = fmt.Fprintf(w, cfIceServers, n, n)
		} else {
			_, _ = w.Write([]byte(`{"error":"` + testCFToken + `"}`))
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func newCF(t *testing.T, url string, ttl time.Duration) *CloudflareTURN {
	t.Helper()
	c, err := NewCloudflareTURN(testCFKeyID, testCFToken, ttl)
	if err != nil {
		t.Fatal(err)
	}
	c.BaseURL = url
	return c
}

func TestCloudflareTURNAsksForShortLivedCredentials(t *testing.T) {
	var calls atomic.Int32
	var ttls []int
	ts := fakeCloudflare(t, http.StatusCreated, &calls, &ttls)
	c := newCF(t, ts.URL, 10*time.Minute)

	cred, err := c.Issue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ttls[0] != 600 || cred.ExpiresIn != 600 {
		t.Errorf("ttl asked %d, expires_in %d, want 600", ttls[0], cred.ExpiresIn)
	}
	if cred.Username == "" || cred.Credential == "" {
		t.Fatalf("no credential in %+v", cred)
	}
	if got := strings.Join(cred.URLs, " "); got != "turn:turn.cloudflare.example:3478?transport=udp turns:turn.cloudflare.example:443?transport=tcp" {
		t.Errorf("urls = %q: only the TURN URLs of the entry with a credential belong", got)
	}
}

func TestCloudflareTURNDefaultsToAShortTTL(t *testing.T) {
	var calls atomic.Int32
	var ttls []int
	ts := fakeCloudflare(t, http.StatusCreated, &calls, &ttls)
	if _, err := newCF(t, ts.URL, 0).Issue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := int(DefaultCloudflareTTL.Seconds()); ttls[0] != want || DefaultCloudflareTTL > time.Hour {
		t.Errorf("ttl asked %d, want %d, no more than an hour", ttls[0], want)
	}
}

func TestCloudflareTURNNeverLeaksItsKey(t *testing.T) {
	var calls atomic.Int32
	var ttls []int
	ts := fakeCloudflare(t, http.StatusForbidden, &calls, &ttls)
	_, err := newCF(t, ts.URL, 0).Issue(context.Background())
	if err == nil {
		t.Fatal("a refusal was taken for a credential")
	}
	if strings.Contains(err.Error(), testCFToken) {
		t.Errorf("the error carries the key: %v", err)
	}
}

func TestCloudflareTURNRefusesWhatIsNotACredential(t *testing.T) {
	for name, body := range map[string]string{
		"no turn entry": `{"iceServers":[{"urls":["stun:a:3478"]}]}`,
		"not json":      `<html>`,
		"empty":         `{}`,
	} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, body)
		}))
		_, err := newCF(t, ts.URL, 0).Issue(context.Background())
		ts.Close()
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCloudflareTURNChecksItsSettings(t *testing.T) {
	for _, c := range [][2]string{{"", "t"}, {"k", ""}, {"../x", "t"}, {"a/b", "t"}, {"k k", "t"}} {
		if _, err := NewCloudflareTURN(c[0], c[1], 0); err == nil {
			t.Errorf("NewCloudflareTURN(%q, %q) accepted", c[0], c[1])
		}
	}
	for _, ttl := range []time.Duration{-time.Second, 500 * time.Millisecond} {
		if _, err := NewCloudflareTURN(testCFKeyID, testCFToken, ttl); err == nil {
			t.Errorf("NewCloudflareTURN with ttl=%v accepted", ttl)
		}
	}
}

func TestCloudflareTURNReusesDefaultHTTPClient(t *testing.T) {
	a, err := NewCloudflareTURN(testCFKeyID, testCFToken, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewCloudflareTURN(testCFKeyID, testCFToken, 0)
	if err != nil {
		t.Fatal(err)
	}
	if a.httpClient() != b.httpClient() {
		t.Error("default HTTP client is not reused across calls")
	}
}

// The server hands out Cloudflare's credentials the way it hands out
// coturn's: two per owner, within the per-registration allowance.
func TestTheServerHandsOutCloudflareCredentials(t *testing.T) {
	var calls atomic.Int32
	var ttls []int
	cf := fakeCloudflare(t, http.StatusCreated, &calls, &ttls)
	ts := newCloudflareServer(t, cf.URL)

	p := register(t, ts, "Ana")
	creds, st := askTURN(t, ts, p.PeerID)
	if st != http.StatusOK {
		t.Fatalf("status = %d, want 200", st)
	}
	if creds.Owner.Username == "" || creds.Owner.Username == creds.Controller.Username {
		t.Errorf("owner and controller credentials: %+v", creds)
	}
	if calls.Load() != 2 {
		t.Errorf("%d credentials asked for, want one for each end", calls.Load())
	}
	for i := 0; i < DefaultTURNPerHour/2-1; i++ {
		askTURN(t, ts, p.PeerID)
	}
	if _, st := askTURN(t, ts, p.PeerID); st != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429 past the allowance", st)
	}
}

// When Cloudflare gives nothing the owner is told so, and neither the answer
// nor the log holds the key.
func TestCloudflareDownIsA502WithoutTheKey(t *testing.T) {
	var calls atomic.Int32
	var ttls []int
	cf := fakeCloudflare(t, http.StatusForbidden, &calls, &ttls)
	ts := newCloudflareServer(t, cf.URL)

	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(io.Discard) })

	q := register(t, ts, "Bea")
	resp, err := http.Post(ts.URL+"/api/peers/"+q.PeerID+"/turn", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", resp.StatusCode)
	}
	if strings.Contains(string(body)+logged.String(), testCFToken) {
		t.Error("the key reached a response or the log")
	}
}

func newCloudflareServer(t *testing.T, cloudflareURL string) *httptest.Server {
	t.Helper()
	sm := session.NewSessionManager(10 * time.Minute)
	srv := NewServer(sm)
	srv.TURN = &TURN{Provider: newCF(t, cloudflareURL, 0)}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { ts.Close(); _ = srv.Hub().Close(); sm.Close() })
	return ts
}
