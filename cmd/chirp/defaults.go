// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

package main

import (
	"strings"

	"github.com/barahn/chirp/internal/front"
)

// The default network: what a downloaded Chirp uses when it is given no
// server. The server's own address is not here but in package front, which
// keeps it out of the binary as text. There is no TURN in the defaults: a TURN
// credential baked into every binary would work for anyone who unpacks one,
// so the server hands out one per session (docs/stun-turn.md, Credentials).
const (
	defaultICE   = "stun:stun.cloudflare.com:3478"
	defaultNostr = "wss://relay.damus.io,wss://nos.lol"
)

// withDefaults fills in the default network for what was not given, and only
// when no server was: someone who runs their own server chose not to depend on
// the default network, and a STUN server or a Nostr relay tells its operator
// that a session exists and from which addresses.
//
// The default server only looks codes up, so its codes are used over Nostr and
// the PAKE that binds the two ends: a six-digit code with no secret part is
// refused there (client.ErrIncompleteCode) rather than sent down a path
// without one.
func withDefaults(relay, ice, nostr string) (string, string, string) {
	if strings.TrimSpace(relay) != "" {
		return relay, ice, nostr
	}
	if strings.TrimSpace(ice) == "" {
		ice = defaultICE
	}
	if strings.TrimSpace(nostr) == "" {
		nostr = defaultNostr
	}
	return front.URL(), ice, nostr
}
