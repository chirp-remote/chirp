// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

package front

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSealedValueGivesTheNameBack(t *testing.T) {
	for _, name := range []string{Name, "a.b", "x"} {
		sealed, key, err := Seal(name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := open(sealed, key)
		if err != nil || got != name {
			t.Errorf("open(Seal(%q)) = %q, %v", name, got, err)
		}
	}
}

func TestSealedValueDoesNotHoldTheName(t *testing.T) {
	sealed, key, err := Seal(Name)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{sealed, key} {
		if strings.Contains(s, Name) || strings.Contains(s, "usechirp") {
			t.Errorf("%q holds the name", s)
		}
	}
	other, otherKey, _ := Seal(Name)
	if sealed == other || key == otherKey {
		t.Error("two seals are the same: the key is not per build")
	}
}

func TestTheGeneratedDefaultIsTheName(t *testing.T) {
	if got := Host(); got != Name {
		t.Fatalf("Host() = %q, want %q: run go generate ./internal/front", got, Name)
	}
	if got := URL(); got != "https://"+Name {
		t.Fatalf("URL() = %q", got)
	}
}

func TestAMalformedSealGivesNoAddress(t *testing.T) {
	for _, c := range [][2]string{{"zz", "00"}, {"00", "0"}, {"0000", "00"}, {"", ""}} {
		if got, err := open(c[0], c[1]); err == nil {
			t.Errorf("open(%q, %q) = %q, want an error", c[0], c[1], got)
		}
	}
	if bytes.Contains([]byte(defaultSealed), []byte(Name)) {
		t.Error("the generated default holds the name")
	}
}

// The linker's -X flags, which a release build uses, replace the default pair,
// and the address that comes out is still the name.
func TestLinkerFlagsSetTheSealedAddress(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	flags, err := exec.Command("go", "run", "./seal").Output()
	if err != nil {
		t.Fatalf("go run ./seal: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "print")
	args := append([]string{"build", "-trimpath", "-ldflags", "-s -w " + strings.TrimSpace(string(flags)), "-o", bin}, "./testdata/print")
	if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	got, err := exec.Command(bin).Output()
	if err != nil || strings.TrimSpace(string(got)) != "https://"+Name {
		t.Fatalf("the built program printed %q, %v", got, err)
	}
	raw, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(Name)) {
		t.Error("the built program holds the name")
	}
}
