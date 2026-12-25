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

func TestDialDNSDomainAcceptedAndNonDialableRejected(t *testing.T) {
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
		Destination:   contract.Destination{Kind: contract.DestDomain, Host: "resolver.example", Port: 8443},
		PolicyVersion: snap.State.PolicyVersion,
	}
	res, err := d.DialDNS(context.Background(), req)
	if err != nil {
		t.Fatalf("DialDNS hostname: %v", err)
	}
	if exit != "x-a" || seen.Kind != contract.DestDomain || seen.Host != "resolver.example" || seen.Port != 8443 {
		t.Fatalf("dial exit=%q dst=%+v", exit, seen)
	}
	if snap.State.Health != nil || snap.State.SelectedExit != "x-a" || snap.State.PolicyVersion != 3 {
		t.Fatalf("DNS dial mutated state: %+v", snap.State)
	}
	_ = res.Conn.Close()
	// An uncanonical, empty or non-hostname DestDomain is rejected before an
	// exit is selected, and DestCIDR stays undialable.
	for _, dst := range []contract.Destination{
		{Kind: contract.DestDomain, Host: "Resolver.Example", Port: 443},
		{Kind: contract.DestDomain, Host: "", Port: 443},
		{Kind: contract.DestDomain, Host: "localhost", Port: 443},
		{Kind: contract.DestDomain, Host: "203.0.113.10", Port: 443},
		{Kind: contract.DestCIDR, Prefix: mustPrefix("203.0.113.0/24"), Port: 443},
	} {
		req.Destination = dst
		if _, err := d.DialDNS(context.Background(), req); err == nil {
			t.Fatalf("DialDNS accepted invalid destination %+v", dst)
		}
	}
	if snap.State.Health != nil || snap.State.SelectedExit != "x-a" || snap.State.PolicyVersion != 3 {
		t.Fatalf("rejected DNS dial mutated state: %+v", snap.State)
	}
}

func TestDialDNSDomainHonorsSelectorFenceAndNoReplay(t *testing.T) {
	snap := dnsTestSnapshot(t)
	calls := 0
	d := NewDialer(func() (contract.Snapshot, bool) { return snap, true }, func(context.Context, contract.ExitID, contract.Destination) (net.Conn, contract.ProofClass, string, error) {
		calls++
		return nil, contract.ProofUnknown, "", nil
	}, nil)
	req := contract.PoolDialRequest{
		Destination:   contract.Destination{Kind: contract.DestDomain, Host: "resolver.example", Port: 443},
		PolicyVersion: snap.State.PolicyVersion,
	}
	if _, err := d.DialDNS(context.Background(), req); err == nil {
		t.Fatal("DNS dial with no connection succeeded")
	}
	if calls != 1 {
		t.Fatalf("DNS dial attempts = %d, want exactly 1 (no replay)", calls)
	}
	req.PolicyVersion = snap.State.PolicyVersion - 1
	if _, err := d.DialDNS(context.Background(), req); err == nil {
		t.Fatal("stale policy version accepted for hostname DNS dial")
	}
	if calls != 1 {
		t.Fatalf("stale DNS dial reached exit (calls=%d)", calls)
	}
	snap.State.Records[0].Status = contract.RecordInvalid
	d = NewDialer(func() (contract.Snapshot, bool) { return snap, true }, func(context.Context, contract.ExitID, contract.Destination) (net.Conn, contract.ProofClass, string, error) {
		t.Fatal("invalid exit was dialed")
		return nil, contract.ProofUnknown, "", nil
	}, nil)
	req.PolicyVersion = snap.State.PolicyVersion
	if _, err := d.DialDNS(context.Background(), req); err == nil {
		t.Fatal("DNS dial accepted an unusable pool")
	}
	// Selection/health must remain untouched.
	if snap.State.SelectedExit != "x-a" || len(snap.State.Health) != 0 {
		t.Fatal("unexpected state mutation")
	}
}

func mustPrefix(raw string) netip.Prefix {
	p, err := netip.ParsePrefix(raw)
	if err != nil {
		panic(err)
	}
	return p
}

func mustAddr(raw string) netip.Addr {
	a, err := netip.ParseAddr(raw)
	if err != nil {
		panic(err)
	}
	return a
}
