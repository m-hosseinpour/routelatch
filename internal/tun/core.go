package tun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/xtls/xray-core/app/router"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/inbound"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/infra/conf"
	confserial "github.com/xtls/xray-core/infra/conf/serial"
	_ "github.com/xtls/xray-core/main/distro/all"
	"github.com/xtls/xray-core/proxy"
	coretun "github.com/xtls/xray-core/proxy/tun"

	"routelatch/internal/contract"
)

// xrayCoreFactory builds the pinned core from the generated document. It
// exposes no config input: the only variables are the engine's loopback SOCKS
// target from the root-owned service config, the initial UDP/DNS modes and the
// TUN-service loopback relay target bound for this core's lifetime.
type xrayCoreFactory struct{}

// NewXrayCoreFactory returns the production core factory.
func NewXrayCoreFactory() CoreFactory { return xrayCoreFactory{} }

func (xrayCoreFactory) New(socksAddress string, mode contract.UDPMode, dnsMode contract.DNSMode, relayTarget string) (Core, error) {
	if !hasCapNetAdmin() {
		return nil, &contract.TunError{
			Kind:   contract.Unsupported,
			Reason: contract.TunReasonPlatformUnsupported,
		}
	}
	if _, err := os.Stat("/dev/net/tun"); err != nil {
		return nil, &contract.TunError{
			Kind:   contract.Unsupported,
			Reason: contract.TunReasonPlatformUnsupported,
			Err:    err,
		}
	}
	raw, err := buildXrayConfig(socksAddress, mode, dnsMode, relayTarget)
	if err != nil {
		return nil, &contract.TunError{Kind: contract.Internal, Err: err}
	}
	parsed, err := confserial.LoadJSONConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, &contract.TunError{Kind: contract.Internal, Err: err}
	}
	inst, err := core.New(parsed)
	if err != nil {
		return nil, &contract.TunError{Kind: contract.Internal, Err: err}
	}
	return &xrayCore{inst: inst, dns: newDNSHints(nil)}, nil
}

type xrayCore struct {
	inst *core.Instance
	// udp is the patched TUN inbound handler; nil before Start and after Stop.
	udp *coretun.Handler
	// dns holds short-lived passive DNS hints observed by the overlay.
	dns *dnsHints
}

func (c *xrayCore) Start(context.Context) error {
	if c.inst == nil {
		return fmt.Errorf("the TUN core is not built")
	}
	if err := c.inst.Start(); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return &contract.TunError{Kind: contract.Unsupported, Reason: contract.TunReasonPlatformUnsupported, Err: err}
		}
		return &contract.TunError{Kind: contract.Internal, Err: err}
	}
	if err := c.bindUDPHandler(); err != nil {
		_ = c.inst.Close()
		c.inst = nil
		return &contract.TunError{Kind: contract.Internal, Err: err}
	}
	return nil
}

// bindUDPHandler reaches the running TUN inbound through the pinned core's
// inbound manager. The overlay makes that handler expose the flow flush and
// counters; a missing handler means the document or module is not the expected
// one, so enable fails instead of running with weaker UDP behaviour.
func (c *xrayCore) bindUDPHandler() error {
	manager, ok := c.inst.GetFeature(inbound.ManagerType()).(inbound.Manager)
	if !ok || manager == nil {
		return fmt.Errorf("the pinned core has no inbound manager")
	}
	handler, err := manager.GetHandler(context.Background(), inboundTag)
	if err != nil {
		return fmt.Errorf("the TUN inbound handler is unavailable: %w", err)
	}
	// The manager stores the generic AlwaysOnInboundHandler; the TUN proxy is
	// the object it wraps and the one that owns the stack.
	wrapped, ok := handler.(interface{ GetInbound() proxy.Inbound })
	if !ok {
		return fmt.Errorf("the TUN inbound handler does not expose its proxy")
	}
	udp, ok := wrapped.GetInbound().(*coretun.Handler)
	if !ok {
		return fmt.Errorf("the TUN inbound is not the patched handler")
	}
	c.udp = udp
	if c.dns == nil {
		c.dns = newDNSHints(nil)
	}
	udp.SetDNSObserver(c.dns)
	return nil
}

// DNSHints returns the current unexpired passive DNS hints.
func (c *xrayCore) DNSHints() []contract.TunDNSHint {
	if c.dns == nil {
		return nil
	}
	return c.dns.Snapshot()
}

// UDPFlowController is the optional part of a started core that the service
// uses to flush TUN UDP flows and read the total-only counters. U2 asserts it
// before offering a live udp_mode switch; a core that does not implement it
// cannot honour the bounded flush guarantee.
type UDPFlowController interface {
	FlushUDPFlows() (int, error)
	UDPMetrics() (UDPMetrics, error)
}

// UDPMetrics mirrors the overlay's total-only snapshot without exposing a
// destination or domain. BlockedEngineDown is the blackhole drop total, which
// the fixed document reaches only for blocked UDP.
type UDPMetrics struct {
	Flows             int
	Flushed           uint64
	Dropped           uint64
	BlockedEngineDown uint64
}

var _ UDPFlowController = (*xrayCore)(nil)
var _ UDPRouteController = (*xrayCore)(nil)
var _ UDPDeadRouteController = (*xrayCore)(nil)

// ReplaceUDPRoute regenerates the fixed rule set for mode and replaces the
// running router's rules with one atomic AddRule(shouldAppend=false). The
// pinned router builds the new rules first and publishes them under its mutex,
// so a packet never observes a half-built table. No core restart, second core
// or manual route edit is involved (docs/contracts.md §11.2, §11.4).
func (c *xrayCore) ReplaceUDPRoute(mode contract.UDPMode, dnsMode contract.DNSMode) error {
	doc, err := buildXrayRouting(mode, dnsMode)
	if err != nil {
		return err
	}
	return c.replaceRouting(doc)
}

// ReplaceUDPDeadRoute installs the fixed engine-down rule set for mode through
// the same atomic replace-all. on-block points the UDP rule at rl-block; that
// drops and counts instead of leaking direct (docs/contracts.md §11.4, §11.9
// row 20).
func (c *xrayCore) ReplaceUDPDeadRoute(mode contract.UDPMode, dnsMode contract.DNSMode) error {
	doc, err := buildXrayRoutingFor(mode, dnsMode, true)
	if err != nil {
		return err
	}
	return c.replaceRouting(doc)
}

// replaceRouting builds and publishes one routing table atomically.
func (c *xrayCore) replaceRouting(doc xrayRouting) error {
	if c.inst == nil {
		return fmt.Errorf("the TUN core is not started")
	}
	feature := c.inst.GetFeature(routing.RouterType())
	r, ok := feature.(routing.Router)
	if !ok || r == nil {
		return fmt.Errorf("the pinned core has no router")
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	var cfg conf.RouterConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	built, err := cfg.Build()
	if err != nil {
		return err
	}
	var typed *router.Config = built
	return r.AddRule(serial.ToTypedMessage(typed), false)
}

// FlushUDPFlows closes every TUN UDP flow and reports how many were closed.
// The caller enforces the 500ms switch bound; the close itself does no I/O.
func (c *xrayCore) FlushUDPFlows() (int, error) {
	if c.udp == nil {
		return 0, fmt.Errorf("the TUN core is not started")
	}
	return c.udp.FlushUDPFlows(), nil
}

// UDPMetrics returns the TUN-side counters. Flushed and Dropped are
// process-lifetime totals.
func (c *xrayCore) UDPMetrics() (UDPMetrics, error) {
	if c.udp == nil {
		return UDPMetrics{}, fmt.Errorf("the TUN core is not started")
	}
	m := c.udp.UDPMetrics()
	return UDPMetrics{
		Flows:             m.Flows,
		Flushed:           m.Flushed,
		Dropped:           m.Dropped,
		BlockedEngineDown: m.BlockedEngineDown,
	}, nil
}

// Stop closes the fresh core and lets the pinned implementation remove its
// routes, addresses and link. The service still verifies the result afterwards.
func (c *xrayCore) Stop(context.Context) error {
	var err error
	if c.inst != nil {
		err = c.inst.Close()
		c.inst = nil
	}
	if c.udp != nil {
		c.udp.SetDNSObserver(nil)
		c.udp = nil
	}
	if c.dns != nil {
		c.dns.Reset()
	}
	if err != nil {
		return &contract.TunError{Kind: contract.Internal, Err: err}
	}
	return nil
}

func hasCapNetAdmin() bool {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[0] != "CapEff:" {
			continue
		}
		eff, err := strconv.ParseUint(fields[1], 16, 64)
		if err != nil {
			return false
		}
		return eff&(1<<12) != 0
	}
	return false
}
