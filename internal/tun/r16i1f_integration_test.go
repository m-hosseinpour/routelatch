package tun

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"routelatch/internal/contract"
)

// R16-I-1F gated runtime-proof cell: a relay bind failure aborts enable and
// adopt with the real pinned core factory and system network, so no rl-tun0
// interface, route or lease claiming coverage appears and the DNS path reports
// unavailable rather than a silent direct fallback. The failure is injected at
// the documented RelayFactory seam because an ephemeral loopback bind cannot be
// forced externally without disturbing the container's port space.
func TestR16I1FRelayBindFailureAbortsEnableAndAdoptWithRealCore(t *testing.T) {
	requireDisposableTunEnvironment(t)
	ctx := context.Background()
	dir := t.TempDir()

	failing := func() (DNSRelay, error) { return nil, errors.New("bind denied") }
	newRealService := func(lease string) *Service {
		svc, err := NewService(Options{
			Config:       ServiceConfig{AllowedUID: os.Geteuid(), SocksAddress: "127.0.0.1:1"},
			CoreFactory:  NewXrayCoreFactory(),
			Network:      NewSystemNetwork(),
			LeasePath:    lease,
			RelayFactory: failing,
			Logger:       nil,
		})
		if err != nil {
			t.Fatalf("NewService: %v", err)
		}
		t.Cleanup(func() { _ = svc.shutdown(context.Background()) })
		return svc
	}

	lease := filepath.Join(dir, "enable-lease.json")
	svc := newRealService(lease)
	err := svc.EnableWithDNS(ctx, &contract.TunDNSSettings{Mode: contract.DNSModePool, Target: "127.0.0.1:51001"})
	var te *contract.TunError
	if !errors.As(err, &te) || te.Kind != contract.Internal {
		t.Fatalf("enable bind failure error=%v, want internal", err)
	}
	if _, linkErr := net.InterfaceByName(InterfaceName); linkErr == nil {
		t.Fatal("relay bind failure created the TUN interface")
	}
	if _, statErr := os.Stat(lease); statErr == nil {
		t.Fatal("relay bind failure wrote a restart lease")
	}
	st, err := svc.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.State != contract.TunStateError || st.DNS != contract.TunDNSUnavailable {
		t.Fatalf("enable bind failure status=%+v, want error/unavailable", st)
	}

	// Adopt of a valid on-pool lease with a failing fresh relay bind must not
	// bring coverage up and must leave the fail-closed lease unchanged.
	adoptLease := filepath.Join(dir, "adopt-lease.json")
	rec := leaseRecord{
		Desired:            "on-pool",
		DNSMode:            string(contract.DNSModePool),
		DNSRelayTarget:     "127.0.0.1:41010",
		DNSForwarderTarget: "127.0.0.1:51002",
		DNSCapability:      contract.TunHelperCapabilityDNSV1,
		BootID:             readBootID(),
		PID:                1,
		Interface:          InterfaceName,
		Since:              "2026-12-21T00:00:00Z",
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(adoptLease, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	second := newRealService(adoptLease)
	second.adopt(ctx)
	if _, linkErr := net.InterfaceByName(InterfaceName); linkErr == nil {
		t.Fatal("adopt relay bind failure created the TUN interface")
	}
	st, err = second.Status(ctx)
	if err != nil {
		t.Fatalf("adopt status: %v", err)
	}
	if st.State != contract.TunStateError || st.DNS != contract.TunDNSUnavailable {
		t.Fatalf("adopt bind failure status=%+v, want error/unavailable", st)
	}
	after := readLeaseFile(t, adoptLease)
	if after.Desired != "on-pool" || after.DNSMode != string(contract.DNSModePool) {
		t.Fatalf("adopt bind failure changed the fail-closed lease: %+v", after)
	}
}
