package pool

import (
	"context"
	"net"
	"net/netip"
	"testing"

	"routelatch/internal/contract"
)

func dnsTestSnapshot(t *testing.T) contract.Snapshot {
	t.Helper()
	state := contract.State{
		PolicyVersion: 3,
		Mode:          contract.ModeTargeted,
		SelectedExit:  "x-a",
		Records: []contract.Record{
			{ID: "x-a", DedupeKey: "sha256:a", Protocol: contract.ProtocolSOCKS5, Server: "203.0.113.20", Port: 1080, Status: contract.RecordUnknown},
		},
	}
	return contract.Snapshot{State: state}
}

func TestDialDNSBypassesApprovedFilterButSharesFenceSelector(t *testing.T) {
	snap := dnsTestSnapshot(t)
	var seen contract.Destination
	var exit contract.ExitID
	d := NewDialer(func() (contract.Snapshot, bool) { return snap, true }, func(_ context.Context, got contract.ExitID, dst contract.Destination) (net.Conn, contract.ProofClass, string, error) {
		exit = got
		seen = dst
		c1, c2 := net.Pipe()
		go func() { _ = c2.Close() }()
		return c1, contract.ProofAccepted, "", nil
	}, nil)
	req := contract.PoolDialRequest{
		Destination:   contract.Destination{Kind: contract.DestIP, Addr: mustAddr("203.0.113.10"), Port: 443},
		PolicyVersion: snap.State.PolicyVersion,
	}
	res, err := d.DialDNS(context.Background(), req)
	if err != nil {
		t.Fatalf("DialDNS: %v", err)
	}
	defer res.Conn.Close()
	if exit != "x-a" || seen.Kind != contract.DestIP || seen.Port != 443 {
		t.Fatalf("dial exit=%q dst=%+v", exit, seen)
	}
	if snap.State.Health != nil {
		t.Fatal("DNS dial mutated persisted health")
	}
	if snap.State.SelectedExit != "x-a" || snap.State.PolicyVersion != 3 {
		t.Fatalf("DNS dial mutated selection/version: %+v", snap.State)
	}
}

func TestDialDNSStalePolicyIsFencedAndNotRetried(t *testing.T) {
	snap := dnsTestSnapshot(t)
	calls := 0
	d := NewDialer(func() (contract.Snapshot, bool) { return snap, true }, func(context.Context, contract.ExitID, contract.Destination) (net.Conn, contract.ProofClass, string, error) {
		calls++
		return nil, contract.ProofUnknown, "", nil
	}, nil)
	req := contract.PoolDialRequest{
		Destination:   contract.Destination{Kind: contract.DestIP, Addr: mustAddr("203.0.113.10"), Port: 443},
		PolicyVersion: snap.State.PolicyVersion - 1,
	}
	if _, err := d.DialDNS(context.Background(), req); err == nil {
		t.Fatal("stale policy version accepted for DNS dial")
	}
	if calls != 0 {
		t.Fatalf("stale DNS dial reached exit %d times", calls)
	}
}

func TestDialDNSRejectsNonIPDestinationAndUnusablePool(t *testing.T) {
	snap := dnsTestSnapshot(t)
	snap.State.Records[0].Status = contract.RecordInvalid
	d := NewDialer(func() (contract.Snapshot, bool) { return snap, true }, func(context.Context, contract.ExitID, contract.Destination) (net.Conn, contract.ProofClass, string, error) {
		t.Fatal("invalid exit was dialed")
		return nil, contract.ProofUnknown, "", nil
	}, nil)
	req := contract.PoolDialRequest{
		Destination:   contract.Destination{Kind: contract.DestDomain, Host: "example.test", Port: 443},
		PolicyVersion: snap.State.PolicyVersion,
	}
	if _, err := d.DialDNS(context.Background(), req); err == nil {
		t.Fatal("DNS dial accepted a hostname destination")
	}
	req.Destination = contract.Destination{Kind: contract.DestIP, Addr: mustAddr("203.0.113.10"), Port: 443}
	if _, err := d.DialDNS(context.Background(), req); err == nil {
		t.Fatal("DNS dial accepted an unusable pool")
	}
	// Selection/health must remain untouched.
	if snap.State.SelectedExit != "x-a" || len(snap.State.Health) != 0 {
		t.Fatal("unexpected state mutation")
	}
}

func mustAddr(raw string) netip.Addr {
	a, err := netip.ParseAddr(raw)
	if err != nil {
		panic(err)
	}
	return a
}
