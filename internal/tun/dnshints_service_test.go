package tun

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
)

func TestControlDNSHintsRoundTripAndNoPublicStatusLeak(t *testing.T) {
	svc, factory, _ := newControlService(t, os.Getuid(), false)
	path, cancel, done := startServed(t, svc)
	defer func() { cancel(); <-done }()
	client := &Client{Path: path, Timeout: 5 * time.Second}
	var source contract.TunDNSHintSource = client

	if hints, err := source.DNSHints(context.Background()); err != nil || len(hints) != 0 {
		t.Fatalf("hints before enable=%+v err=%v", hints, err)
	}
	if err := client.Enable(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []contract.TunDNSHint{{
		Addr:      "192.0.2.10",
		Name:      "private-hint.example",
		ExpiresAt: testNow.Add(5 * time.Minute),
	}}
	factory.cores[0].setDNSHints(want)

	got, err := source.DNSHints(context.Background())
	if err != nil {
		t.Fatalf("dns_hints: %v", err)
	}
	if len(got) != 1 || got[0].Addr != want[0].Addr || got[0].Name != want[0].Name ||
		!got[0].ExpiresAt.Equal(want[0].ExpiresAt) {
		t.Fatalf("hints=%+v, want %+v", got, want)
	}

	// The status command shares the private response type, but must not carry
	// hints; the public TunStatus type and JSON must not gain a hint field.
	st, err := client.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	publicJSON, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"dns_hints", "private-hint.example", "192.0.2.10"} {
		if strings.Contains(string(publicJSON), banned) {
			t.Fatalf("public status leaked %q: %s", banned, publicJSON)
		}
	}

	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte(`{"cmd":"status"}` + "\n")); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	raw, err := io.ReadAll(conn)
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"dns_hints", "private-hint.example", "192.0.2.10"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("status control response leaked %q: %s", banned, raw)
		}
	}

	if err := client.Disable(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err = source.DNSHints(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("hints after disable=%+v err=%v", got, err)
	}
}

func TestControlDNSHintsRejectsPeerUID(t *testing.T) {
	svc, _, _ := newControlService(t, os.Getuid()+1, false)
	path, cancel, done := startServed(t, svc)
	defer func() { cancel(); <-done }()

	var resp controlResponse
	var raw []byte
	deadline := time.Now().Add(2 * time.Second)
	for {
		conn, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = conn.Write([]byte(`{"cmd":"dns_hints"}` + "\n"))
		raw, _ = io.ReadAll(conn)
		_ = conn.Close()
		if len(raw) > 0 {
			if decodeErr := json.Unmarshal(raw, &resp); decodeErr == nil {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no rejection response: %v raw=%q", err, raw)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if resp.OK || resp.Error != "peer_uid_rejected" {
		t.Fatalf("resp=%+v", resp)
	}
	if strings.Contains(string(raw), `"dns_hints"`) {
		t.Fatalf("rejected response carried hints: %s", raw)
	}

	client := &Client{Path: path, Timeout: 2 * time.Second}
	_, err := client.DNSHints(context.Background())
	var te *contract.TunError
	if !errors.As(err, &te) || te.Kind != contract.Internal {
		t.Fatalf("client err=%v", err)
	}
}

func TestClientDNSHintsOldHelperIsUnsupported(t *testing.T) {
	for _, code := range []string{"unknown_command", "bad_request"} {
		t.Run(code, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "old.sock")
			ln, err := net.Listen("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			go func() {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				var req controlRequest
				if err := json.NewDecoder(conn).Decode(&req); err != nil {
					return
				}
				if req.Cmd != "dns_hints" {
					t.Errorf("cmd=%q, want dns_hints", req.Cmd)
				}
				_ = json.NewEncoder(conn).Encode(controlResponse{OK: false, Error: code, Status: contract.TunStatus{State: contract.TunOn}})
			}()
			client := &Client{Path: path, Timeout: 2 * time.Second}
			hints, err := client.DNSHints(context.Background())
			if len(hints) != 0 {
				t.Fatalf("old helper returned hints: %+v", hints)
			}
			var te *contract.TunError
			if !errors.As(err, &te) || te.Kind != contract.Unsupported || te.Reason != contract.TunReasonHelperUnavailable {
				t.Fatalf("error=%v, want unsupported/helper_unavailable", err)
			}
		})
	}
}

func TestControlDNSHintsEmptyWithoutHintSource(t *testing.T) {
	// plainCore implements Core but not the optional hint source; the command
	// succeeds with an empty response.
	dir := t.TempDir()
	netw := &fakeNetwork{}
	svc, err := NewService(Options{
		Config:      ServiceConfig{AllowedUID: os.Getuid(), SocksAddress: "127.0.0.1:1080"},
		CoreFactory: plainFactory{},
		Network:     netw,
		LeasePath:   filepath.Join(dir, "lease.json"),
		Now:         func() time.Time { return testNow },
		BootID:      func() string { return "boot-test" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Enable(context.Background()); err != nil {
		t.Fatalf("enable: %v", err)
	}
	path, cancel, done := startServed(t, svc)
	defer func() { cancel(); <-done }()
	client := &Client{Path: path, Timeout: 5 * time.Second}
	hints, err := client.DNSHints(context.Background())
	if err != nil || len(hints) != 0 {
		t.Fatalf("hints=%+v err=%v", hints, err)
	}
}

func TestClientMaxControlResponseCoversHints(t *testing.T) {
	if maxControlResponse != 128*1024 {
		t.Fatalf("maxControlResponse=%d, want 128 KiB", maxControlResponse)
	}
}
