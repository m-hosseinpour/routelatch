package tun

import (
	"encoding/json"
	"fmt"

	"routelatch/internal/contract"
)

// The generated Xray document is fixed. It contains one TUN inbound, the
// outbounds the fixed routes need and four routing rules; there is no API, DNS
// section, user routing or second inbound. logLevel/access/error stay "none"
// because stock Xray logs flow destinations at info/debug (D21, contracts
// §10.5). The structs below are the complete writable surface: anything not
// named here cannot be generated.

type xrayDocument struct {
	Log       xrayLog        `json:"log"`
	Inbounds  []xrayInbound  `json:"inbounds"`
	Outbounds []xrayOutbound `json:"outbounds"`
	Routing   xrayRouting    `json:"routing"`
}

type xrayLog struct {
	LogLevel string `json:"logLevel"`
	Access   string `json:"access"`
	Error    string `json:"error"`
}

type xrayInbound struct {
	Tag      string       `json:"tag"`
	Protocol string       `json:"protocol"`
	Settings xrayTun      `json:"settings"`
	Sniffing xraySniffing `json:"sniffing"`
}

type xrayTun struct {
	Name                   string   `json:"name"`
	MTU                    uint32   `json:"mtu"`
	Gateway                []string `json:"gateway"`
	AutoSystemRoutingTable []string `json:"autoSystemRoutingTable"`
	AutoOutboundsInterface string   `json:"autoOutboundsInterface"`
	AutoSystemDnsToGateway bool     `json:"autoSystemDnsToGateway"`
}

type xraySniffing struct {
	Enabled      bool     `json:"enabled"`
	DestOverride []string `json:"destOverride"`
	RouteOnly    bool     `json:"routeOnly"`
}

type xrayOutbound struct {
	Tag      string                `json:"tag"`
	Protocol string                `json:"protocol"`
	Settings *xrayOutboundSettings `json:"settings,omitempty"`
}

type xrayOutboundSettings struct {
	Servers  []xraySocksServer `json:"servers,omitempty"`
	Redirect string            `json:"redirect,omitempty"`
}

type xraySocksServer struct {
	Address string `json:"address"`
	Port    uint16 `json:"port"`
}

type xrayRouting struct {
	DomainStrategy string     `json:"domainStrategy"`
	Rules          []xrayRule `json:"rules"`
}

type xrayRule struct {
	Type        string   `json:"type"`
	InboundTag  []string `json:"inboundTag,omitempty"`
	Network     string   `json:"network,omitempty"`
	Port        string   `json:"port,omitempty"`
	OutboundTag string   `json:"outboundTag"`
}

// buildXrayRouting renders the fixed four-rule routing table for one UDP mode
// and one DNS mode. Only the non-DNS UDP rule depends on udp_mode and only the
// DNS/53 rule depends on dns_mode: direct selects the fixed freedom direct
// outbound and pool selects the fixed freedom redirect outbound. TCP keeps
// going to the engine's loopback SOCKS listener and the final rule stays a hard
// block. This is the one place the modes are translated into rules
// (docs/contracts.md §12.3, §10.5).
func buildXrayRouting(mode contract.UDPMode, dnsMode contract.DNSMode) (xrayRouting, error) {
	return buildXrayRoutingFor(mode, dnsMode, false)
}

// buildXrayRoutingFor is buildXrayRouting with the engine-down path. dead only
// changes the non-DNS UDP rule: on-fallback stays direct, on-block moves to
// rl-block. The DNS mode (and therefore the port-53 rule) is preserved so an
// engine-down switch never turns pool DNS into direct DNS.
func buildXrayRoutingFor(mode contract.UDPMode, dnsMode contract.DNSMode, dead bool) (xrayRouting, error) {
	if !mode.Valid() {
		return xrayRouting{}, fmt.Errorf("unknown udp_mode")
	}
	if !dnsMode.Valid() {
		return xrayRouting{}, fmt.Errorf("unknown dns_mode")
	}
	dnsOutbound := dnsDirectTag
	if dnsMode == contract.DNSModePool {
		dnsOutbound = dnsRelayTag
	}
	udpTag := socksTag
	switch {
	case dead:
		if mode == contract.UDPModeOnFallback {
			udpTag = udpDirectTag
		} else {
			udpTag = blockTag
		}
	case contract.TunUDPRouteForMode(mode) == contract.TunUDPRouteDirect:
		udpTag = udpDirectTag
	}
	return xrayRouting{
		DomainStrategy: "AsIs",
		Rules: []xrayRule{
			// Plain DNS on TCP or UDP follows the DNS mode: the direct
			// freedom outbound stays on the physical interface, while the
			// relay outbound statically redirects to the TUN relay.
			{Type: "field", Network: "tcp,udp", Port: "53", OutboundTag: dnsOutbound},
			// Everything else TCP goes to the engine's loopback SOCKS
			// listener, which owns policy, pool and registry.
			{Type: "field", InboundTag: []string{inboundTag}, Network: "tcp", OutboundTag: socksTag},
			// Non-DNS UDP follows the fixed udp_mode route. The service has
			// no destination policy: off is the explicit direct choice, both
			// on-* modes hand UDP to the engine. In off mode peer-reflexive
			// replies still work because the pinned TUN inbound keys UDP by
			// application source and this freedom outbound uses an
			// unconnected packet socket; the gated matrix test
			// off/direct-peer-reflexive pins that behavior.
			{Type: "field", Network: "udp", OutboundTag: udpTag},
			// Final catch-all: never a direct fallback. The network field
			// is required; the pinned router refuses a rule with no
			// effective condition.
			{Type: "field", Network: "tcp,udp", OutboundTag: blockTag},
		},
	}, nil
}

// buildXrayConfig renders the service's fixed document for one loopback SOCKS
// target and one initial UDP mode. It is called once per enable; there is no
// persistent Xray config file.
//
// The UDP-direct freedom outbound is always present. Xray's live routing API
// can replace rules atomically but cannot add or remove outbounds on a running
// core, so a later `tun.configure` from on-block to off/on-fallback must
// already have a handler to point at. It is only ever referenced by the NAT
// rule when the mode needs it. The inbound's autoOutboundsInterface=auto is the
// tested way to keep this freedom outbound on the physical interface (§10.5-
// §10.6); an explicit sockopt.interface is not used because it timed out on
// the non-root service in R16-A.
func buildXrayConfig(socksAddress string, mode contract.UDPMode, dnsMode contract.DNSMode, relayTarget string) ([]byte, error) {
	host, port, err := ParseSocksAddress(socksAddress)
	if err != nil {
		return nil, err
	}
	relay, ok := contract.NormalizeLoopbackTarget(relayTarget)
	if !ok || relay != relayTarget {
		return nil, fmt.Errorf("the DNS relay target must be a loopback IP literal")
	}
	routing, err := buildXrayRouting(mode, dnsMode)
	if err != nil {
		return nil, err
	}
	doc := xrayDocument{
		Log: xrayLog{LogLevel: "none", Access: "none", Error: "none"},
		Inbounds: []xrayInbound{{
			Tag:      inboundTag,
			Protocol: "tun",
			Settings: xrayTun{
				Name:                   InterfaceName,
				MTU:                    MTU,
				Gateway:                append([]string(nil), Gateways...),
				AutoSystemRoutingTable: append([]string(nil), HalfRoutes...),
				AutoOutboundsInterface: "auto",
				AutoSystemDnsToGateway: false,
			},
			Sniffing: xraySniffing{
				Enabled:      true,
				DestOverride: []string{"http", "tls"},
				RouteOnly:    false,
			},
		}},
		Outbounds: []xrayOutbound{
			{Tag: blockTag, Protocol: "blackhole"},
			{Tag: dnsDirectTag, Protocol: "freedom"},
			{
				Tag:      dnsRelayTag,
				Protocol: "freedom",
				Settings: &xrayOutboundSettings{Redirect: relay},
			},
			{
				Tag:      socksTag,
				Protocol: "socks",
				Settings: &xrayOutboundSettings{Servers: []xraySocksServer{{Address: host, Port: port}}},
			},
			{Tag: udpDirectTag, Protocol: "freedom"},
		},
		Routing: routing,
	}
	return json.MarshalIndent(doc, "", "  ")
}
