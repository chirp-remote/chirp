// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

package signalling

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultCloudflareTTL is how long a credential from Cloudflare lasts when
	// none is set. Cloudflare's own example asks for a day; a session here
	// asks for one credential per end, so an hour is more than it needs.
	DefaultCloudflareTTL = time.Hour

	cloudflareAPI      = "https://rtc.live.cloudflare.com"
	maxCloudflareReply = 64 << 10
)

var defaultCloudflareClient = &http.Client{Timeout: 5 * time.Second}

// CloudflareTURN mints credentials with a Cloudflare Realtime TURN key
// (developers.cloudflare.com/realtime/turn/generate-credentials). The key's
// secret stays here: only the credentials it generates reach a client, and
// they stop working at their TTL.
type CloudflareTURN struct {
	// BaseURL is Cloudflare's API origin; tests point it elsewhere.
	BaseURL string
	// TTL is how long a credential lasts; zero means DefaultCloudflareTTL.
	TTL time.Duration
	// Client makes the request; nil means one with a short timeout.
	Client *http.Client

	keyID    string
	apiToken string
}

// NewCloudflareTURN checks a TURN key's ID and secret and returns a provider
// for it. ttl may be zero.
func NewCloudflareTURN(keyID, apiToken string, ttl time.Duration) (*CloudflareTURN, error) {
	if keyID == "" || apiToken == "" {
		return nil, errors.New("turn: a Cloudflare TURN key needs its ID and its secret")
	}
	if !isAlphanumeric(keyID) {
		return nil, errors.New("turn: a Cloudflare TURN key ID is letters and digits")
	}
	if ttl != 0 && ttl < time.Second {
		return nil, errors.New("turn: a Cloudflare TURN TTL must be zero or at least 1s")
	}
	return &CloudflareTURN{BaseURL: cloudflareAPI, TTL: ttl, keyID: keyID, apiToken: apiToken}, nil
}

func isAlphanumeric(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	})
}

func (c *CloudflareTURN) ttl() time.Duration {
	if c.TTL > 0 {
		return c.TTL
	}
	return DefaultCloudflareTTL
}

// Issue asks Cloudflare for one credential. Its errors say what went wrong
// without the key or anything Cloudflare sent back.
func (c *CloudflareTURN) Issue(ctx context.Context) (TURNCredential, error) {
	ttl := int(c.ttl().Seconds())
	resp, err := c.request(ctx, ttl)
	if err != nil {
		return TURNCredential{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return TURNCredential{}, fmt.Errorf("turn: Cloudflare answered %d", resp.StatusCode)
	}
	return readCloudflareCredential(resp.Body, ttl)
}

func (c *CloudflareTURN) request(ctx context.Context, ttl int) (*http.Response, error) {
	body, _ := json.Marshal(map[string]int{"ttl": ttl})
	url := c.BaseURL + "/v1/turn/keys/" + c.keyID + "/credentials/generate-ice-servers"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("turn: building the request to Cloudflare failed")
	}
	req.Header.Set("Authorization", "Bearer "+c.apiToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		// What a failed request reports is dropped: it is not needed to act on.
		return nil, errors.New("turn: Cloudflare could not be reached")
	}
	return resp, nil
}

func (c *CloudflareTURN) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return defaultCloudflareClient
}

type iceServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username"`
	Credential string   `json:"credential"`
}

// readCloudflareCredential picks the TURN entry, the one with a credential,
// out of Cloudflare's list of ICE servers.
func readCloudflareCredential(body io.Reader, ttl int) (TURNCredential, error) {
	var reply struct {
		IceServers []iceServer `json:"iceServers"`
	}
	if err := json.NewDecoder(io.LimitReader(body, maxCloudflareReply)).Decode(&reply); err != nil {
		return TURNCredential{}, errors.New("turn: Cloudflare's answer could not be read")
	}
	for _, s := range reply.IceServers {
		if cred, ok := s.turnCredential(ttl); ok {
			return cred, nil
		}
	}
	return TURNCredential{}, errors.New("turn: Cloudflare's answer holds no TURN credential")
}

func (s iceServer) turnCredential(ttl int) (TURNCredential, bool) {
	urls := turnURLsOf(s.URLs)
	if len(urls) == 0 || !s.hasLogin() {
		return TURNCredential{}, false
	}
	return TURNCredential{URLs: urls, Username: s.Username, Credential: s.Credential, ExpiresIn: ttl}, true
}

func (s iceServer) hasLogin() bool {
	return s.Username != "" && s.Credential != ""
}

func turnURLsOf(all []string) []string {
	var urls []string
	for _, u := range all {
		if strings.HasPrefix(u, "turn:") || strings.HasPrefix(u, "turns:") {
			urls = append(urls, u)
		}
	}
	return urls
}
