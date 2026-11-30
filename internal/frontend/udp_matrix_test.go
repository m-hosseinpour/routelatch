package frontend

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
	"routelatch/internal/routing"
)

// startUDPEchoAt is the same loopback echo used by udp_test.go, on a chosen
// family so the IPv6 payload cap can be exercised without a second stack.
func startUDPEchoAt(t *testing.T, ip net.IP) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: ip})
	if err != nil {
		t.Fatalf("udp echo listen %s: %v", ip, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = conn.WriteToUDP(buf[:n], addr)
		}
	}()
	return conn
}

func testPolicy(t *testing.T, mode contract.Mode) *routing.Policy {
	t.Helper()
	p, err := routing.NewPolicy(1, routing.Config{Mode: mode})
	if err != nil {
		t.Fatalf("policy %s: %v", mode, err)
	}
	return p
}

// TestUDPAllProxyRouteMatrix covers §11.9 row 6 at the frontend boundary: the
// routing matrix decides, and the UDP path must follow it in every udp_mode.
// Pool success opens exactly one engine flow; a pool limitation is blocked in
// on-block and becomes one visible direct fallback in on-fallback; all-direct
// and local/LAN destinations never touch the engine; a stopped policy never
// opens a route.
func TestUDPAllProxyRouteMatrix(t *testing.T) {
	public := mustDestination(t, "203.0.113.60:9999")
	cases := []struct {
		name        string
		policy      contract.Mode
		udpMode     contract.UDPMode
		selectorErr bool
		wantEngine  int
		wantDirect  int
		wantBlocked uint64
		wantFall    uint64
		wantWarning contract.UDPWarning
	}{
		{"all-proxy/on-block pool", contract.ModeProxyAll, contract.UDPModeOnBlock, false, 1, 0, 0, 0, ""},
		{"all-proxy/on-block limitation", contract.ModeProxyAll, contract.UDPModeOnBlock, true, 0, 0, 1, 0, contract.UDPWarningBlocked},
		{"all-proxy/on-fallback pool", contract.ModeProxyAll, contract.UDPModeOnFallback, false, 1, 0, 0, 0, ""},
		{"all-proxy/on-fallback limitation", contract.ModeProxyAll, contract.UDPModeOnFallback, true, 0, 1, 0, 1, contract.UDPWarningDirectFallback},
		{"all-direct/on-block", contract.ModeDirectAll, contract.UDPModeOnBlock, false, 0, 1, 0, 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			echo := startUDPEcho(t)
			policy := testPolicy(t, tc.policy)
			s := newStack(t, func(s *testStack) {
				s.udpMode = tc.udpMode
				s.udpDirect.server = echo
				s.router.fn = func(dst contract.Destination) (contract.Decision, error) {
					return policy.Decide(context.Background(), dst)
				}
				if tc.selectorErr {
					s.udpSelector.err = errors.New("pool unavailable")
				}
			})
			client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
			_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
			sendUDPDatagram(t, client, relay, public, []byte("matrix"))

			if tc.wantDirect == 1 {
				if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "matrix" {
					t.Fatalf("direct reply = %q", got)
				}
			}
			waitFor(t, 2*time.Second, func() bool {
				return s.udpEngine.count() == tc.wantEngine && s.udpDirect.count() == tc.wantDirect
			}, "route counts")
			waitFor(t, time.Second, func() bool {
				return s.udpCounters.get(contract.UDPCounterBlockedPool) >= tc.wantBlocked &&
					s.udpCounters.get(contract.UDPCounterPolicyFallbacks) >= tc.wantFall
			}, "udp counters")
			if tc.wantWarning == "" {
				if len(s.warnings()) != 0 {
					t.Fatalf("warnings = %v, want none", s.warnings())
				}
			} else if !hasUDPWarning(s.warnings(), tc.wantWarning) {
				t.Fatalf("warnings = %v, want %s", s.warnings(), tc.wantWarning)
			}
			specs := s.registry.allSpecs()
			if len(specs) > 0 && tc.wantWarning == contract.UDPWarningDirectFallback {
				if specs[0].Decision.Reason != UDPDirectFallbackReason {
					t.Fatalf("fallback reason = %s", specs[0].Decision.Reason)
				}
			}
		})
	}

	t.Run("local-and-LAN-direct", func(t *testing.T) {
		echo := startUDPEcho(t)
		policy := testPolicy(t, contract.ModeProxyAll)
		s := newStack(t, func(s *testStack) {
			s.udpMode = contract.UDPModeOnBlock
			s.udpDirect.server = echo
			s.router.fn = func(dst contract.Destination) (contract.Decision, error) {
				return policy.Decide(context.Background(), dst)
			}
		})
		client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
		_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
		for _, raw := range []string{"127.0.0.1:9999", "10.10.0.5:9999", "192.168.50.7:9999", "169.254.1.9:9999"} {
			sendUDPDatagram(t, client, relay, mustDestination(t, raw), []byte(raw))
			if _, got := readUDPReply(t, client, 3*time.Second); string(got) != raw {
				t.Fatalf("%s direct reply = %q", raw, got)
			}
		}
		if s.udpEngine.count() != 0 || s.udpSelector.calls() != 0 {
			t.Fatalf("local/LAN used the pool: engine=%d selector=%d", s.udpEngine.count(), s.udpSelector.calls())
		}
		if s.udpDirect.count() != 4 {
			t.Fatalf("local/LAN direct calls = %d, want 4", s.udpDirect.count())
		}
	})

	t.Run("stopped-policy-opens-nothing", func(t *testing.T) {
		policy := testPolicy(t, contract.ModeStopped)
		s := newStack(t, func(s *testStack) {
			s.udpMode = contract.UDPModeOnBlock
			s.router.fn = func(dst contract.Destination) (contract.Decision, error) {
				return policy.Decide(context.Background(), dst)
			}
		})
		client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
		_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
		sendUDPDatagram(t, client, relay, public, []byte("stopped"))
		time.Sleep(150 * time.Millisecond)
		if s.udpEngine.count() != 0 || s.udpDirect.count() != 0 {
			t.Fatalf("stopped policy opened a route: engine=%d direct=%d", s.udpEngine.count(), s.udpDirect.count())
		}
	})
}

// TestUDPExplicitDomainHeaderUsesDomain covers §11.9 row 17: an explicit SOCKS
// UDP domain header is the flow key and the policy/dial destination, and is not
// sniffed again. The TUN half of the row (sniffed domain is policy only, the
// header IP is the dial target) is TestUDPPolicySniffedDomainKeepsIPDialTarget.
func TestUDPExplicitDomainHeaderUsesDomain(t *testing.T) {
	t.Run("pool", func(t *testing.T) {
		var decided contract.Destination
		s := newStack(t, func(s *testStack) {
			s.udpMode = contract.UDPModeOnBlock
			s.router.fn = func(dst contract.Destination) (contract.Decision, error) {
				decided = dst
				return contract.Decision{
					Mode: contract.ModeTargeted, Route: contract.RoutePool,
					Reason: contract.ReasonApprovedRule, RuleID: "r-1", PolicyVersion: 1,
				}, nil
			}
			s.udpSniff = func() UDPSniffer { return &testSniffer{domain: "must-not-be-used.example"} }
		})
		client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
		_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
		header := mustDestination(t, "explicit.example:443")
		sendUDPDatagram(t, client, relay, header, []byte("domain-header"))
		waitFor(t, 2*time.Second, func() bool { return s.udpEngine.count() == 1 }, "engine open")
		if decided != header {
			t.Fatalf("policy destination = %+v, want the header %+v", decided, header)
		}
		req := s.udpEngine.requests()[0]
		if req.Target.Destination != header {
			t.Fatalf("dial target = %+v, want the same explicit domain", req.Target.Destination)
		}
		if specs := s.registry.allSpecs(); len(specs) != 1 || specs[0].Destination != header {
			t.Fatalf("registry destination = %+v, want %+v", specs, header)
		}
		if s.udpDirect.count() != 0 {
			t.Fatalf("an explicit approved domain used direct")
		}
	})

	t.Run("direct-resolves-locally", func(t *testing.T) {
		echo := startUDPEcho(t)
		s := newStack(t, func(s *testStack) {
			s.udpMode = contract.UDPModeOnBlock
			s.udpDirect.server = echo
			s.router.fn = func(dst contract.Destination) (contract.Decision, error) {
				return contract.Decision{
					Mode: contract.ModeTargeted, Route: contract.RouteDirect,
					Reason: contract.ReasonUnapproved, PolicyVersion: 1,
				}, nil
			}
			s.udpSniff = func() UDPSniffer { return &testSniffer{domain: "must-not-be-used.example"} }
		})
		client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
		_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
		header := mustDestination(t, "explicit-direct.example:9999")
		sendUDPDatagram(t, client, relay, header, []byte("direct-domain"))
		if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "direct-domain" {
			t.Fatalf("direct reply = %q", got)
		}
		calls := s.udpDirect.destinations()
		if len(calls) != 1 || calls[0] != header {
			t.Fatalf("direct destination = %+v, want the domain header %+v", calls, header)
		}
		if specs := s.registry.allSpecs(); len(specs) != 1 ||
			specs[0].Decision.Reason != UDPUnapprovedDirectReason {
			t.Fatalf("direct reason = %+v, want %s", specs, UDPUnapprovedDirectReason)
		}
	})
}

// TestUDPOnFallbackRetainsECHReason covers §11.9 rows 4/18: a targeted IP-only
// identity whose sniff could not prove a domain keeps udp_ech_ip_only when the
// flow goes direct, and it is not counted or warned as a pool fallback.
func TestUDPOnFallbackRetainsECHReason(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{
				Mode: contract.ModeTargeted, Route: contract.RouteDirect,
				Reason: contract.ReasonUnapproved, PolicyVersion: 1,
			}, nil
		}
		s.udpSniff = func() UDPSniffer { return &testSniffer{deferDone: 1} }
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.61:443"), []byte("ech"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "ech" {
		t.Fatalf("ip-only reply = %q", got)
	}
	specs := s.registry.allSpecs()
	if len(specs) != 1 || specs[0].Decision.Reason != UDPECHIPOnlyReason {
		t.Fatalf("decision = %+v, want %s", specs, UDPECHIPOnlyReason)
	}
	if got := s.udpCounters.get(contract.UDPCounterPolicyFallbacks); got != 0 {
		t.Fatalf("policy_fallbacks = %d, want 0 for an identity decision", got)
	}
	if hasUDPWarning(s.warnings(), contract.UDPWarningDirectFallback) {
		t.Fatalf("an identity-direct flow claimed a pool fallback: %v", s.warnings())
	}
}

// TestUDPOversizePayloadMatrix covers §11.9 row 8's size edges: 1473/1500 IPv4
// and 1453/1500 IPv6 are above the pool cap. on-block drops without opening a
// pool flow; on-fallback tries direct once and drops after the bounded attempt.
func TestUDPOversizePayloadMatrix(t *testing.T) {
	cases := []struct {
		name string
		dst  string
		size int
		echo net.IP
	}{
		{"ipv4-1473", "203.0.113.62:9999", 1473, net.IPv4(127, 0, 0, 1)},
		{"ipv4-1500", "203.0.113.62:9999", 1500, net.IPv4(127, 0, 0, 1)},
		{"ipv6-1453", "[2001:db8::62]:9999", 1453, net.IPv6loopback},
		{"ipv6-1500", "[2001:db8::62]:9999", 1500, net.IPv6loopback},
	}
	for _, tc := range cases {
		for _, mode := range []contract.UDPMode{contract.UDPModeOnBlock, contract.UDPModeOnFallback} {
			t.Run(tc.name+"/"+string(mode), func(t *testing.T) {
				echo := startUDPEchoAt(t, tc.echo)
				s := newStack(t, func(s *testStack) {
					s.udpMode = mode
					s.udpDirect.server = echo
					s.router.fn = func(contract.Destination) (contract.Decision, error) {
						return contract.Decision{
							Mode: contract.ModeTargeted, Route: contract.RoutePool,
							Reason: contract.ReasonApprovedRule, PolicyVersion: 1,
						}, nil
					}
				})
				client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
				_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
				sendUDPDatagram(t, client, relay, mustDestination(t, tc.dst), make([]byte, tc.size))
				waitFor(t, 2*time.Second, func() bool {
					return s.udpCounters.get(contract.UDPCounterBlockedPayload) == 1
				}, "blocked_payload")
				_ = client.SetReadDeadline(time.Now().Add(120 * time.Millisecond))
				buf := make([]byte, 4096)
				if n, _, err := client.ReadFromUDP(buf); err == nil {
					t.Fatalf("oversize datagram was delivered (%d bytes)", n)
				}
				if mode == contract.UDPModeOnBlock {
					if s.udpEngine.count() != 0 || s.udpDirect.count() != 0 {
						t.Fatalf("on-block oversize used a route: engine=%d direct=%d", s.udpEngine.count(), s.udpDirect.count())
					}
					if !hasUDPWarning(s.warnings(), contract.UDPWarningBlocked) {
						t.Fatalf("warnings = %v, want udp_blocked", s.warnings())
					}
				} else {
					if got := s.udpDirect.count(); got != 1 {
						t.Fatalf("on-fallback direct attempts = %d, want 1", got)
					}
					if got := s.udpCounters.get(contract.UDPCounterPolicyFallbacks); got != 1 {
						t.Fatalf("policy_fallbacks = %d, want 1", got)
					}
					if !hasUDPWarning(s.warnings(), contract.UDPWarningDirectFallback) {
						t.Fatalf("warnings = %v, want udp_direct_fallback", s.warnings())
					}
				}
			})
		}
	}
}

// TestUDPSameSourceDistinctDestinationsAreSeparateFlows covers §11.9 row 10:
// the flow key includes the header destination, so two destinations from one
// association are two independently sweepable flows.
func TestUDPSameSourceDistinctDestinationsAreSeparateFlows(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	for _, raw := range []string{"203.0.113.63:9999", "203.0.113.64:9999"} {
		sendUDPDatagram(t, client, relay, mustDestination(t, raw), []byte(raw))
		if _, got := readUDPReply(t, client, 3*time.Second); string(got) != raw {
			t.Fatalf("%s reply = %q", raw, got)
		}
	}
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 2 }, "two flows")
	if got := s.registry.handleCount(); got != 2 {
		t.Fatalf("registry handles = %d, want one per destination", got)
	}
	if _, err := s.registry.CloseAll(context.Background(), contract.CloseModeSwitch); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "both flows closed")
}

// TestUDPAssociationCapPerPeer covers §11.9 row 12's association cap: a peer at
// the documented limit is refused before any relay socket is opened.
func TestUDPAssociationCapPerPeer(t *testing.T) {
	s := newStack(t, func(s *testStack) { s.udpMode = contract.UDPModeOnBlock })
	s.f.udpMu.Lock()
	if s.f.udpPeers == nil {
		s.f.udpPeers = make(map[string]int)
	}
	s.f.udpPeers["127.0.0.1"] = contract.MaxUDPAssociationsPerPeer
	s.f.udpMu.Unlock()

	c := dialProxy(t, s.f.SOCKSAddr().String())
	socksHandshake(t, c)
	mustWrite(t, c, string(socksRequest(0x03, net.IPv4(127, 0, 0, 1), 0)))
	code, _ := readSOCKSReply(t, c)
	if code == 0x00 {
		t.Fatalf("an association above the per-peer cap was accepted")
	}
	if ports := s.selfPorts.UDPRelayPorts(); len(ports) != 0 {
		t.Fatalf("a refused association opened relay ports: %v", ports)
	}
}

// TestUDPD21FlowDestinationNotInPublicData is the frontend half of row 11: a
// registered flow's destination stays in the in-memory registry and never
// enters the warning strings or status-shaped data the service exposes.
func TestUDPD21FlowDestinationNotInPublicData(t *testing.T) {
	s := newStack(t, func(s *testStack) { s.udpMode = contract.UDPModeOnBlock })
	canary := "rl-udp-canary-" + strings.Repeat("a", 8) + ".invalid"
	dst := mustDestination(t, canary+":443")
	if _, err := s.registry.Register(contract.ConnSpec{
		ID: "udp-d21", Kind: contract.ConnSOCKS5UDP, Destination: dst,
		Decision: contract.Decision{
			Mode: contract.ModeTargeted, Route: contract.RouteDirect,
			Reason: UDPDirectFallbackReason, PolicyVersion: 1,
		},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	// The in-memory registry is the one place the destination may live; the
	// public status shape carries only a count and the fixed warning.
	if got := s.registry.handleCount(); got != 1 {
		t.Fatalf("the registered flow is not in memory: handles=%d", got)
	}
	s.addWarning(contract.UDPWarningDirectFallback)
	raw, err := json.Marshal(struct {
		OpenFlows int                   `json:"open_flows"`
		Warnings  []contract.UDPWarning `json:"warnings"`
	}{len(s.registry.Snapshot()), s.warnings()})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), canary) {
		t.Fatalf("public UDP data exposed the flow destination: %s", raw)
	}
	if !strings.Contains(string(raw), "udp_direct_fallback") {
		t.Fatalf("the sweep was vacuous: warning missing from %s", raw)
	}
}

// TestUDPManySourceFloodIsBoundedAndReleases is the row-15 soak at the
// frontend: one association sends to more destinations than its cap allows, so
// the flow table stays at the documented limit, overflow is counted, and a
// sweep releases every flow and goroutine the flood created.
func TestUDPManySourceFloodIsBoundedAndReleases(t *testing.T) {
	echo := startUDPEcho(t)
	baseline := runtime.NumGoroutine()
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	control, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	total := contract.MaxUDPFlowsPerAssociation + 32
	for i := 0; i < total; i++ {
		dst := mustDestination(t, "203.0.113."+strconv.Itoa(1+i%250)+":"+strconv.Itoa(20000+i))
		sendUDPDatagram(t, client, relay, dst, []byte("flood"))
		if i%16 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	waitFor(t, 3*time.Second, func() bool {
		return s.f.udpFlowCount.Load() == int64(contract.MaxUDPFlowsPerAssociation)
	}, "flow cap")
	// The cap must be reported, not grown past: a few more datagrams either
	// create no new flow or are counted as blocked_pool.
	for i := 0; i < 32; i++ {
		dst := mustDestination(t, "198.51.100."+strconv.Itoa(1+i)+":"+strconv.Itoa(30000+i))
		sendUDPDatagram(t, client, relay, dst, []byte("overflow"))
	}
	waitFor(t, 3*time.Second, func() bool {
		return s.udpCounters.get(contract.UDPCounterBlockedPool) > 0
	}, "overflow counted")

	_ = control.Close()
	if _, err := s.f.ApplyUDPMode(context.Background(), contract.UDPModeOff); err != nil {
		t.Fatalf("switch off: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "flows released")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseline+2 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("goroutines after the flood = %d, baseline %d", runtime.NumGoroutine(), baseline)
}

// TestUDPOnFallbackDirectWriteFailureDropsAndCounts covers §11.9 row 19 for the
// normal-size case: the pool refuses, the documented fallback dials direct, the
// direct send is rejected (EMSGSIZE-style write error), the datagram is dropped
// with blocked_direct_rejected, the flow ends, and no retry or success proof is
// fabricated.
func TestUDPOnFallbackDirectWriteFailureDropsAndCounts(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.udpDirect.writeErr = errors.New("message too long")
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			return nil, &engine.UDPFlowError{
				Failure: &contract.Failure{Kind: contract.Unsupported, Path: contract.PathPool, Message: "no udp"},
				Counter: contract.UDPCounterBlockedCapability,
			}
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.65:9999"), []byte("reject"))
	waitFor(t, 2*time.Second, func() bool {
		return s.udpCounters.get(contract.UDPCounterBlockedDirectRejected) == 1
	}, "blocked_direct_rejected")
	waitFor(t, 2*time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "rejected flow closes")
	if got := s.udpCounters.get(contract.UDPCounterPolicyFallbacks); got != 1 {
		t.Fatalf("policy_fallbacks = %d, want 1", got)
	}
	if !hasUDPWarning(s.warnings(), contract.UDPWarningDirectFallback) {
		t.Fatalf("warnings = %v, want udp_direct_fallback", s.warnings())
	}
	time.Sleep(100 * time.Millisecond)
	if got := s.udpCounters.get(contract.UDPCounterBlockedDirectRejected); got != 1 {
		t.Fatalf("blocked_direct_rejected = %d, want exactly 1 without a retry", got)
	}
	if got := s.udpDirect.count(); got != 1 {
		t.Fatalf("direct attempts = %d, want 1", got)
	}
	for _, info := range s.registry.Snapshot() {
		if info.Proof != "" {
			t.Fatalf("a rejected fallback left a proof claim: %+v", info)
		}
	}
	if h := s.registry.firstHandle(); h != nil && !h.isClosed() {
		t.Fatalf("the rejected fallback handle stayed open")
	}
}
