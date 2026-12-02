// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/barahn/chirp/signalling"
)

// turnConfig turns TURN on when both the secret file and the URLs are given,
// and leaves it off when neither is. The secret is the one coturn holds as
// static-auth-secret; it is read from a file only its owner can read, never
// from a flag or relay.env, which other users of the machine can see.
func turnConfig(secretFile, urlList string) (*signalling.TURN, error) {
	if secretFile == "" && strings.TrimSpace(urlList) == "" {
		return nil, nil
	}
	if secretFile == "" {
		return nil, errors.New("-turn-urls needs -turn-secret-file")
	}
	if strings.TrimSpace(urlList) == "" {
		return nil, errors.New("-turn-secret-file needs -turn-urls")
	}
	secret, err := readSecret(secretFile)
	if err != nil {
		return nil, err
	}
	urls, err := turnURLs(urlList)
	if err != nil {
		return nil, err
	}
	return &signalling.TURN{Secret: secret, URLs: urls}, nil
}

// cloudflareKeyEnv holds the TURN key's secret for a relay whose service
// manager passes secrets in the environment; a file is preferred.
const cloudflareKeyEnv = "CHIRP_RELAY_CLOUDFLARE_TURN_SECRET"

// loadTURN picks the TURN service the flags set up: a coturn that shares a
// secret with the relay, or a Cloudflare Realtime TURN key. Both is a mistake.
func loadTURN(f relayFlags, getenv func(string) string) (*signalling.TURN, error) {
	shared, err := turnConfig(f.turnSecret, f.turnURLs)
	if err != nil {
		return nil, err
	}
	managed, err := cloudflareTURNConfig(f.cloudflareKeyID, f.cloudflareSecret, f.turnTTL, getenv)
	if err != nil {
		return nil, err
	}
	if shared != nil && managed != nil {
		return nil, errors.New("-turn-secret-file and -cloudflare-turn-key-id both set up TURN: use one")
	}
	if managed != nil {
		return managed, nil
	}
	return shared, nil
}

// cloudflareTURNConfig turns TURN on through Cloudflare Realtime TURN when a
// key ID is given. The key's secret comes from a file only its owner can read,
// or from the environment; it is not a flag, which other users can see.
func cloudflareTURNConfig(keyID, secretFile string, ttl time.Duration, getenv func(string) string) (*signalling.TURN, error) {
	env := strings.TrimSpace(getenv(cloudflareKeyEnv))
	if !cloudflareRequested(keyID, secretFile, env) {
		return nil, nil
	}
	if keyID == "" {
		return nil, errors.New("a Cloudflare TURN secret needs -cloudflare-turn-key-id")
	}
	secret, err := cloudflareSecret(secretFile, env)
	if err != nil {
		return nil, err
	}
	provider, err := signalling.NewCloudflareTURN(keyID, secret, ttl)
	if err != nil {
		return nil, fmt.Errorf("-cloudflare-turn-key-id: %w", err)
	}
	return &signalling.TURN{Provider: provider}, nil
}

// cloudflareRequested reports whether any Cloudflare TURN setting is given.
func cloudflareRequested(settings ...string) bool {
	return slices.ContainsFunc(settings, func(s string) bool { return s != "" })
}

// cloudflareSecret reads the key's secret from its file, or else the
// environment.
func cloudflareSecret(file, env string) (string, error) {
	if file != "" {
		secret, err := readSecret(file)
		if err != nil {
			return "", fmt.Errorf("-cloudflare-turn-secret-file: %w", err)
		}
		return secret, nil
	}
	if env == "" {
		return "", fmt.Errorf("-cloudflare-turn-key-id needs the key's secret in -cloudflare-turn-secret-file or %s", cloudflareKeyEnv)
	}
	return env, nil
}

func readSecret(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("-turn-secret-file: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("-turn-secret-file: %s is readable by others (mode %04o); chmod 600 it", path, info.Mode().Perm())
	}
	b, err := os.ReadFile(path) // #nosec G304 -- the operator names this file
	if err != nil {
		return "", fmt.Errorf("-turn-secret-file: %w", err)
	}
	secret := strings.TrimSpace(string(b))
	if secret == "" {
		return "", fmt.Errorf("-turn-secret-file: %s is empty", path)
	}
	return secret, nil
}

func turnURLs(list string) ([]string, error) {
	var urls []string
	for _, u := range strings.Split(list, ",") {
		u = strings.TrimSpace(u)
		if !strings.HasPrefix(u, "turn:") && !strings.HasPrefix(u, "turns:") {
			return nil, fmt.Errorf("-turn-urls: %q is not a turn: or turns: URL", u)
		}
		urls = append(urls, u)
	}
	return urls, nil
}
