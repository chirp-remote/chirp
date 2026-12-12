// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

// Package front holds the address of the server a downloaded Chirp uses when
// it is given none, kept out of the binary as plain text: deployment details
// belong to whoever deploys, not to a search of the code or of the strings in
// a release.
//
// The address is stored in two parts, the name masked with a key. A release
// build gives both on the linker's command line, with a key of its own:
//
//	go build -ldflags "$(go run ./internal/front/seal)" ./cmd/chirp
//
// Without them, a build uses the pair in defaults_gen.go, written by go
// generate from Name. That only keeps the name from showing in the binary; it
// does not protect it from someone who runs Chirp and watches where it
// connects.
package front

//go:generate go run ./seal -write defaults_gen.go

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
)

// Name is the front's host name. It is read by the generator and the tests and
// by nothing that is linked into Chirp, so it is not in the binary; a test
// builds Chirp and checks that.
const Name = "api.usechirp.app"

// sealed and mask are set at link time (see the package comment). A variable
// set with -X must start as a constant string.
var (
	sealed = defaultSealed
	mask   = defaultMask
)

// Host returns the front's host name, or "" if the sealed pair is malformed.
func Host() string {
	h, err := open(sealed, mask)
	if err != nil {
		return ""
	}
	return h
}

// URL returns the front as an https: URL, or "" when there is no host.
func URL() string {
	if h := Host(); h != "" {
		return "https://" + h
	}
	return ""
}

// Seal masks name with a fresh random key and returns both as hex.
func Seal(name string) (sealed, key string, err error) {
	k := make([]byte, len(name))
	if _, err := rand.Read(k); err != nil {
		return "", "", err
	}
	masked := make([]byte, len(name))
	for i := range masked {
		masked[i] = name[i] ^ k[i]
	}
	return hex.EncodeToString(masked), hex.EncodeToString(k), nil
}

func open(sealed, key string) (string, error) {
	m, err := hex.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	k, err := hex.DecodeString(key)
	if err != nil {
		return "", err
	}
	if len(m) == 0 || len(m) != len(k) {
		return "", errors.New("front: the sealed address and its key differ in length")
	}
	out := make([]byte, len(m))
	for i := range out {
		out[i] = m[i] ^ k[i]
	}
	return string(out), nil
}
