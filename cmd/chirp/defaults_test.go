// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/barahn/chirp/internal/front"
)

func TestWithDefaultsFillsInTheDefaultNetwork(t *testing.T) {
	relay, ice, nostr := withDefaults("", "", "")
	if relay != front.URL() || relay == "" {
		t.Errorf("relay = %q, want the default front %q", relay, front.URL())
	}
	if ice != defaultICE {
		t.Errorf("ice = %q, want %q", ice, defaultICE)
	}
	if nostr != defaultNostr {
		t.Errorf("nostr = %q, want %q: the default front only looks codes up, so a code needs Nostr and its PAKE", nostr, defaultNostr)
	}
	if !strings.HasPrefix(defaultICE, "stun:") || !strings.HasPrefix(defaultNostr, "wss://") {
		t.Errorf("malformed defaults %q, %q", defaultICE, defaultNostr)
	}
}

func TestWithDefaultsKeepsWhatWasGiven(t *testing.T) {
	relay, ice, nostr := withDefaults(" ", "stun:mine:3478", "wss://mine.example")
	expectDefaults(t, []string{relay, ice, nostr}, front.URL(), "stun:mine:3478", "wss://mine.example")
}

// Someone who runs their own server chose not to depend on the default
// network: nothing of it is added, and their relay keeps working as before.
func TestWithDefaultsLeavesAServerOfOnesOwnAlone(t *testing.T) {
	relay, ice, nostr := withDefaults("https://chirp.example.org", "", "")
	expectDefaults(t, []string{relay, ice, nostr}, "https://chirp.example.org", "", "")
	_, ice, nostr = withDefaults("https://chirp.example.org", "stun:mine:3478", "wss://mine.example")
	if ice != "stun:mine:3478" || nostr != "wss://mine.example" {
		t.Errorf("got %q, %q", ice, nostr)
	}
}

// A code with no secret part must not be accepted by the default network: the
// front only looks up, and a six-digit code has no PAKE to protect it.
func expectDefaults(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("relay, ice, nostr = %q, want %q", got, want)
	}
}

func TestTheDefaultNetworkSignalsOverNostr(t *testing.T) {
	_, _, list := withDefaults("", "", "")
	if nostrConfig(list) == nil {
		t.Fatal("the default network does not use Nostr")
	}
}

func TestBuiltChirpDoesNotHoldTheDefaultAddressAsText(t *testing.T) {
	if testing.Short() {
		t.Skip("builds cmd/chirp")
	}
	flags, err := exec.Command("go", "run", "../../internal/front/seal").Output()
	if err != nil {
		t.Fatalf("go run seal: %v", err)
	}
	for name, ldflags := range map[string]string{
		"a build with its own mask": "-s -w " + strings.TrimSpace(string(flags)),
		"a build without one":       "-s -w",
	} {
		t.Run(name, func(t *testing.T) {
			bin := buildChirp(t, ldflags)
			for _, text := range findIn(t, bin, front.Name, "api.usechirp", "https://api.") {
				t.Errorf("the binary holds %q", text)
			}
		})
	}
}

func buildChirp(t *testing.T, ldflags string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "chirp")
	if out, err := exec.Command("go", "build", "-trimpath", "-ldflags", ldflags, "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// findIn returns which of texts the file at path holds, by a byte search and,
// where the tool exists, by strings.
func findIn(t *testing.T, path string, texts ...string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	listing, _ := exec.Command("strings", path).Output()
	var found []string
	for _, text := range texts {
		if bytes.Contains(raw, []byte(text)) || bytes.Contains(listing, []byte(text)) {
			found = append(found, text)
		}
	}
	return found
}
