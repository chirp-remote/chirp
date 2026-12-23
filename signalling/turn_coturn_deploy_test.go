// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

package signalling

import (
	"bytes"
	"context"
	"encoding/hex"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/barahn/chirp/internal/testnet"
	"github.com/pion/turn/v5"
)

// startDeployedCoturn runs coturn on deploy/coturn's template, filled in as
// install.sh does, and returns its address and its log.
func startDeployedCoturn(t *testing.T) (string, string) {
	t.Helper()
	bin := coturnBinary(t)
	port, err := testnet.FreeUDPAndTCPPort()
	if err != nil {
		t.Fatal(err)
	}
	template, err := os.ReadFile("../deploy/coturn/turnserver.conf")
	if err != nil {
		t.Fatal(err)
	}
	conf := strings.NewReplacer(
		"@SECRET@", testTURNSecret, "@EXTERNAL_IP@", "",
		"@MIN_PORT@", "49160", "@MAX_PORT@", "49459", "@BPS_CAPACITY@", "25000000",
		"listening-port=3478", "listening-port="+strconv.Itoa(port),
		"\nsyslog\n", "\nlog-file=stdout\n",
	).Replace(string(template))
	dir := t.TempDir()
	confFile, logFile := filepath.Join(dir, "turnserver.conf"), filepath.Join(dir, "log")
	if err := os.WriteFile(confFile, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	logs, err := os.Create(logFile)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, "-c", confFile, "--pidfile="+filepath.Join(dir, "pid"),
		"--listening-ip=127.0.0.1", "--relay-ip=127.0.0.1")
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatalf("start coturn: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
		_ = logs.Close()
	})
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	waitForSTUN(t, addr)
	return addr, logFile
}

func TestDeployedCoturnAcceptsItsConfig(t *testing.T) {
	_, logFile := startDeployedCoturn(t)
	log, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(log), "Bad configuration format") || strings.Contains(string(log), "Wrong address") {
		t.Fatalf("coturn rejected part of the template:\n%s", log)
	}
}

func TestDeployedCoturnRefusesTCPAllocations(t *testing.T) {
	addr, _ := startDeployedCoturn(t)
	cred, err := (&TURN{Secret: testTURNSecret}).credential()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c, err := turn.NewClient(&turn.ClientConfig{
		STUNServerAddr: addr, TURNServerAddr: addr,
		Username: cred.Username, Password: cred.Credential, Realm: "chirp",
		Conn: turn.NewSTUNConn(conn),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Listen(); err != nil {
		t.Fatal(err)
	}
	alloc, err := c.AllocateTCP()
	if err == nil {
		_ = alloc.Close()
		t.Fatal("coturn opened a TCP allocation")
	}
	if !strings.Contains(err.Error(), "442") {
		t.Fatalf("coturn refused a TCP allocation with %v, want 442 (Unsupported Transport Protocol)", err)
	}
}

func TestDeployedCoturnKeepsSTUNAnswersSmall(t *testing.T) {
	addr, _ := startDeployedCoturn(t)
	conn, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	// A binding request with no attributes: type, length, magic cookie and a
	// transaction ID.
	req, err := hex.DecodeString("000100002112a442" + "0102030405060708090a0b0c")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(req); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 1500)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(buf[:n], []byte("oturn")) {
		t.Error("coturn names its software")
	}
	if n > 64 {
		t.Errorf("coturn answered %d bytes with %d, want at most 64", len(req), n)
	}
}
