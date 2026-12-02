// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

package main

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func secretFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "turn.secret")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

const exampleTURNURLs = "turn:relay.example:3478?transport=udp,turn:relay.example:3478?transport=tcp"

func TestNoTURNSettingsLeaveTURNOff(t *testing.T) {
	turn, err := turnConfig("", "")
	if err != nil || turn != nil {
		t.Fatalf("turnConfig() = %v, %v; want TURN off", turn, err)
	}
}

func TestTURNReadsItsSecretAndURLs(t *testing.T) {
	turn, err := turnConfig(secretFile(t, "  the shared secret\n", 0o600), exampleTURNURLs)
	if err != nil {
		t.Fatal(err)
	}
	if turn.Secret != "the shared secret" {
		t.Errorf("secret = %q, want it trimmed", turn.Secret)
	}
	if strings.Join(turn.URLs, ",") != exampleTURNURLs {
		t.Errorf("urls = %v", turn.URLs)
	}
}

func TestTURNNeedsBothTheSecretAndTheURLs(t *testing.T) {
	if _, err := turnConfig(secretFile(t, "s", 0o600), ""); err == nil {
		t.Error("a secret without URLs was accepted")
	}
	if _, err := turnConfig("", exampleTURNURLs); err == nil {
		t.Error("URLs without a secret were accepted")
	}
}

func TestTURNRefusesABadSecretFile(t *testing.T) {
	if _, err := turnConfig(filepath.Join(t.TempDir(), "missing"), exampleTURNURLs); err == nil {
		t.Error("a missing secret file was accepted")
	}
	if _, err := turnConfig(secretFile(t, " \n", 0o600), exampleTURNURLs); err == nil {
		t.Error("an empty secret was accepted")
	}
	if runtime.GOOS != "windows" {
		if _, err := turnConfig(secretFile(t, "s", 0o640), exampleTURNURLs); err == nil {
			t.Error("a secret file others can read was accepted")
		}
	}
}

func TestTURNURLsMustBeTURN(t *testing.T) {
	for _, urls := range []string{"stun:relay.example:3478", "https://relay.example", "turn:relay.example:3478,", " "} {
		if _, err := turnConfig(secretFile(t, "s", 0o600), urls); err == nil {
			t.Errorf("urls %q were accepted", urls)
		}
	}
}

func noEnv(string) string { return "" }

func TestCloudflareTURNReadsItsKeyFromAFile(t *testing.T) {
	turn, err := cloudflareTURNConfig("2b9c5ee75e3a45f034f2a9d688661035", secretFile(t, " key secret\n", 0o600), 10*time.Minute, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if turn == nil || turn.Provider == nil || turn.Secret != "" {
		t.Fatalf("turn = %+v, want a provider and no shared secret", turn)
	}
}

func TestCloudflareTURNReadsItsKeyFromTheEnvironment(t *testing.T) {
	env := func(k string) string {
		if k == "CHIRP_RELAY_CLOUDFLARE_TURN_SECRET" {
			return " key secret "
		}
		return ""
	}
	turn, err := cloudflareTURNConfig("2b9c5ee75e3a45f034f2a9d688661035", "", 0, env)
	if err != nil || turn == nil {
		t.Fatalf("turn = %v, err = %v", turn, err)
	}
}

func TestCloudflareTURNIsOffWithoutItsSettings(t *testing.T) {
	if turn, err := cloudflareTURNConfig("", "", 0, noEnv); turn != nil || err != nil {
		t.Fatalf("turn = %v, err = %v; want it off", turn, err)
	}
}

func TestCloudflareTURNNeedsItsSecretWithTheKeyID(t *testing.T) {
	if _, err := cloudflareTURNConfig("2b9c5ee75e3a45f034f2a9d688661035", "", 0, noEnv); err == nil {
		t.Error("a key ID without its secret was accepted")
	}
}

func TestCloudflareTURNNeedsItsKeyIDWithTheSecret(t *testing.T) {
	if _, err := cloudflareTURNConfig("", secretFile(t, "s", 0o600), 0, noEnv); err == nil {
		t.Error("a secret without its key ID was accepted")
	}
}

func TestCloudflareTURNRefusesASecretFileOthersCanRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permissions")
	}
	if _, err := cloudflareTURNConfig("abc", secretFile(t, "s", 0o644), 0, noEnv); err == nil {
		t.Error("a secret file others can read was accepted")
	}
}

func TestOnlyOneTURNServiceIsChosen(t *testing.T) {
	f := relayFlags{
		turnSecret: secretFile(t, "s", 0o600), turnURLs: exampleTURNURLs,
		cloudflareKeyID: "abc", cloudflareSecret: secretFile(t, "s", 0o600),
	}
	if _, err := loadTURN(f, noEnv); err == nil {
		t.Error("coturn and Cloudflare were both accepted")
	}
	f.turnSecret, f.turnURLs = "", ""
	if turn, err := loadTURN(f, noEnv); err != nil || turn == nil || turn.Provider == nil {
		t.Errorf("Cloudflare alone: %v, %v", turn, err)
	}
}

func TestTheStartupLogNamesNoSecret(t *testing.T) {
	turn, err := cloudflareTURNConfig("2b9c5ee75e3a45f034f2a9d688661035", secretFile(t, "very-secret-value", 0o600), 0, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	logStart(mode{}, turn)
	if strings.Contains(out.String(), "very-secret-value") || !strings.Contains(out.String(), "Cloudflare") {
		t.Errorf("log = %q", out.String())
	}
}
