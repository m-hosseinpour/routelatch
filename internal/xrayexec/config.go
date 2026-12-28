package xrayexec

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"unicode"

	"routelatch/internal/contract"
)

const (
	// BlockedTag is the fail-closed blackhole outbound. It is the first
	// outbound, so an unforced dispatch can never reach a destination, and the
	// final routing rule always selects it.
	BlockedTag       = "rl-blocked"
	inboundTagPrefix = "rl-in-"

	maxExits     = 256
	maxTagLength = 128
	maxIDLength  = 64
)

// Exit is one outbound the external Xray process must serve. ID is the stable
// application identity of the exit; Tag is the already-generated engine tag
// used by the supplied outbound JSON and by the generated routing rules.
// Outbound is the application's existing coreOutbound object, not a link.
type Exit struct {
	ID       string
	Tag      string
	Outbound json.RawMessage
}

// GenerateOptions carries values RouteLatch owns itself. They never come from
// an imported exit, so an import cannot add a policy field to the document.
type GenerateOptions struct {
	LogLevel string
	// BypassInterface is set only while TUN coverage is active. It is merged
	// into every supplied outbound's streamSettings.sockopt.interface.
	BypassInterface string
}

// Generated bundles the document with the loopback endpoints it created, so
// the runtime can publish exactly one handoff per explicit outbound tag.
type Generated struct {
	Raw      []byte
	Config   Config
	Handoffs map[string]contract.SidecarHandoff
}

// Config is the generated document. It deliberately has no DNS, API, stats,
// policy, sniffing or log-output field.
type Config struct {
	Log       LogConfig `json:"log"`
	Inbounds  []Inbound `json:"inbounds"`
	Outbounds []any     `json:"outbounds"`
	Routing   Routing   `json:"routing"`
}

type LogConfig struct {
	LogLevel string `json:"logLevel"`
	Error    string `json:"error"`
	Access   string `json:"access"`
}

type Inbound struct {
	Tag      string          `json:"tag"`
	Listen   string          `json:"listen"`
	Port     uint16          `json:"port"`
	Protocol string          `json:"protocol"`
	Settings InboundSettings `json:"settings"`
}

type InboundSettings struct {
	Auth     string           `json:"auth"`
	Accounts []InboundAccount `json:"accounts"`
	UDP      bool             `json:"udp"`
}

type InboundAccount struct {
	User string `json:"user"`
	Pass string `json:"pass"`
}

type Routing struct {
	DomainStrategy string `json:"domainStrategy"`
	Rules          []Rule `json:"rules"`
}

type Rule struct {
	Type        string   `json:"type"`
	InboundTag  []string `json:"inboundTag,omitempty"`
	Network     string   `json:"network,omitempty"`
	OutboundTag string   `json:"outboundTag"`
}

type portAllocator func() (uint16, error)
type tokenSource func() (string, error)

// These tables are the outbound trust boundary. An imported link may only
// express a proxy transport the application itself supports; anything that
// could change routing, DNS, dialing or process policy is refused instead of
// being carried into the engine document.
var (
	allowedOutboundProtocols = map[string]bool{
		"vless": true, "vmess": true, "trojan": true, "shadowsocks": true,
	}
	allowedOutboundKeys = map[string]bool{
		"tag": true, "protocol": true, "settings": true, "streamSettings": true,
	}
	allowedStreamKeys = map[string]bool{
		"network": true, "security": true, "tlsSettings": true,
		"realitySettings": true, "wsSettings": true, "grpcSettings": true,
		"xhttpSettings": true, "sockopt": true, "finalmask": true,
	}
	allowedSockoptKeys = map[string]bool{
		"interface": true, "mark": true,
		"tcpFastOpen": true, "tcpNoDelay": true,
		"tcpKeepAliveIdle": true, "tcpKeepAliveInterval": true, "tcpKeepAliveCount": true,
		"tcpUserTimeout": true, "tcpCongestion": true, "tcpMaxSeg": true,
		"tcpMptcp": true, "tcpWindowClamp": true, "tcpKeepAlive": true,
	}
	forbiddenOutboundKeys = map[string]bool{
		"mux": true, "sendThrough": true, "proxySettings": true, "dialerProxy": true,
		"freedom": true, "dns": true, "blackhole": true, "loopback": true,
		// Xray 26.12.22 removed these nested outbound shapes; RouteLatch emits
		// only the flat protocol settings (D90).
		"vnext": true, "servers": true,
	}
)

// Generate builds a complete config and fresh credentials for every exit.
// Every supplied field is validated before construction; one rejected exit
// fails the whole generation instead of producing a partial or downgraded
// document.
func Generate(exits []Exit, opts GenerateOptions) (Generated, error) {
	return generate(exits, opts, loopbackPort, randomToken)
}

func generate(exits []Exit, opts GenerateOptions, nextPort portAllocator, nextToken tokenSource) (Generated, error) {
	if opts.BypassInterface != "" && !validInterface(opts.BypassInterface) {
		return Generated{}, internalFailure("the TUN bypass interface is not usable", nil)
	}
	if len(exits) == 0 {
		return Generated{}, invalidFailure("no exits to configure", nil)
	}
	if len(exits) > maxExits {
		return Generated{}, invalidFailure("too many exits", nil)
	}

	cfg := Config{
		Log: LogConfig{
			LogLevel: logLevelOrDefault(opts.LogLevel),
			Error:    "none",
			Access:   "none",
		},
		Inbounds:  make([]Inbound, 0, len(exits)),
		Outbounds: make([]any, 0, len(exits)+1),
		Routing: Routing{
			DomainStrategy: "AsIs",
			Rules:          make([]Rule, 0, len(exits)+1),
		},
	}
	// The blackhole is first, so it is the dispatcher's default handler.
	cfg.Outbounds = append(cfg.Outbounds, map[string]any{
		"protocol": "blackhole",
		"tag":      BlockedTag,
	})

	handoffs := make(map[string]contract.SidecarHandoff, len(exits))
	seenTags := make(map[string]bool, len(exits))
	seenIDs := make(map[string]bool, len(exits))
	usedPorts := make(map[uint16]bool, len(exits))

	for _, exit := range exits {
		if err := validateExit(exit, seenTags, seenIDs); err != nil {
			return Generated{}, invalidFailure("an exit is not usable", err)
		}
		outbound, err := decodeOutbound(exit)
		if err != nil {
			return Generated{}, invalidFailure("an exit outbound is not usable", err)
		}
		if opts.BypassInterface != "" {
			if err := mergeBypass(outbound, opts.BypassInterface); err != nil {
				return Generated{}, invalidFailure("an exit outbound cannot carry the TUN bypass", err)
			}
		}
		port, err := uniquePort(nextPort, usedPorts)
		if err != nil {
			return Generated{}, invalidFailure("a loopback endpoint could not be reserved", err)
		}
		user, err := nextToken()
		if err != nil {
			return Generated{}, invalidFailure("handoff credentials could not be generated", err)
		}
		password, err := nextToken()
		if err != nil {
			return Generated{}, invalidFailure("handoff credentials could not be generated", err)
		}

		inboundTag := inboundTagPrefix + exit.Tag
		cfg.Inbounds = append(cfg.Inbounds, Inbound{
			Tag:      inboundTag,
			Listen:   "127.0.0.1",
			Port:     port,
			Protocol: "socks",
			Settings: InboundSettings{
				Auth:     "password",
				Accounts: []InboundAccount{{User: user, Pass: password}},
				UDP:      true,
			},
		})
		cfg.Outbounds = append(cfg.Outbounds, outbound)
		cfg.Routing.Rules = append(cfg.Routing.Rules, Rule{
			Type:        "field",
			InboundTag:  []string{inboundTag},
			OutboundTag: exit.Tag,
		})
		handoffs[exit.Tag] = contract.SidecarHandoff{
			Address:  fmt.Sprintf("127.0.0.1:%d", port),
			Username: user,
			Password: password,
		}
	}

	// A catch-all with no effective condition is refused by the pinned router,
	// so the network pair makes the rule explicit. It is never a direct route.
	cfg.Routing.Rules = append(cfg.Routing.Rules, Rule{
		Type:        "field",
		Network:     "tcp,udp",
		OutboundTag: BlockedTag,
	})

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return Generated{}, internalFailure("the generated configuration could not be encoded", err)
	}
	return Generated{Raw: raw, Config: cfg, Handoffs: handoffs}, nil
}

func validateExit(exit Exit, seenTags, seenIDs map[string]bool) error {
	if exit.ID == "" || len(exit.ID) > maxIDLength || !validID(exit.ID) {
		return fmt.Errorf("exit id is not usable")
	}
	if seenIDs[exit.ID] {
		return fmt.Errorf("duplicate exit id")
	}
	seenIDs[exit.ID] = true

	if exit.Tag == "" || len(exit.Tag) > maxTagLength || !plainToken(exit.Tag) {
		return fmt.Errorf("exit tag is not usable")
	}
	if exit.Tag == BlockedTag || strings.HasPrefix(exit.Tag, inboundTagPrefix) {
		return fmt.Errorf("exit tag collides with a generated tag")
	}
	if seenTags[exit.Tag] {
		return fmt.Errorf("duplicate exit tag")
	}
	seenTags[exit.Tag] = true
	return nil
}

// decodeOutbound requires an object with its own string tag and protocol. The
// object is re-encoded from parsed fields, so an outbound cannot smuggle raw
// bytes or a second root document into the generated config.
func decodeOutbound(exit Exit) (map[string]any, error) {
	raw := bytes.TrimSpace(exit.Outbound)
	if len(raw) == 0 {
		return nil, fmt.Errorf("outbound is empty")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var outbound map[string]any
	if err := dec.Decode(&outbound); err != nil {
		return nil, fmt.Errorf("outbound is not a JSON object")
	}
	if outbound == nil {
		return nil, fmt.Errorf("outbound is not a JSON object")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("outbound has trailing data")
	}
	tag, ok := outbound["tag"].(string)
	if !ok || tag == "" {
		return nil, fmt.Errorf("outbound has no usable tag")
	}
	if tag != exit.Tag {
		return nil, fmt.Errorf("outbound tag does not match the exit tag")
	}
	protocol, ok := outbound["protocol"].(string)
	if !ok || protocol == "" {
		return nil, fmt.Errorf("outbound has no usable protocol")
	}
	if !allowedOutboundProtocols[protocol] {
		return nil, fmt.Errorf("outbound protocol is not allowed")
	}
	if err := validateOutboundKeys(outbound); err != nil {
		return nil, err
	}
	normalizeNullSections(outbound)
	return outbound, nil
}

// validateOutboundKeys refuses any field the application does not emit itself.
// forbiddenOutboundKeys is checked recursively so a policy key cannot hide in a
// protocol settings object.
func validateOutboundKeys(outbound map[string]any) error {
	if err := rejectForbiddenKeys(outbound); err != nil {
		return err
	}
	for key := range outbound {
		if !allowedOutboundKeys[key] {
			return fmt.Errorf("outbound key is not allowed")
		}
	}
	if settings, ok := outbound["settings"]; ok && settings != nil {
		if _, ok := settings.(map[string]any); !ok {
			return fmt.Errorf("settings is not an object")
		}
	}
	stream, ok := outbound["streamSettings"]
	if !ok || stream == nil {
		return nil
	}
	streamSettings, ok := stream.(map[string]any)
	if !ok {
		return fmt.Errorf("streamSettings is not an object")
	}
	for key := range streamSettings {
		if !allowedStreamKeys[key] {
			return fmt.Errorf("streamSettings key is not allowed")
		}
	}
	sockopt, ok := streamSettings["sockopt"]
	if !ok || sockopt == nil {
		return nil
	}
	sockoptSettings, ok := sockopt.(map[string]any)
	if !ok {
		return fmt.Errorf("sockopt is not an object")
	}
	for key := range sockoptSettings {
		if !allowedSockoptKeys[key] {
			return fmt.Errorf("sockopt key is not allowed")
		}
	}
	return nil
}

func rejectForbiddenKeys(value any) error {
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			if forbiddenOutboundKeys[key] {
				return fmt.Errorf("outbound key is not allowed")
			}
			if err := rejectForbiddenKeys(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range node {
			if err := rejectForbiddenKeys(child); err != nil {
				return err
			}
		}
	}
	return nil
}

// normalizeNullSections treats a JSON null streamSettings or sockopt as absent,
// so a link that spells "no transport" as null is equivalent to omitting it.
func normalizeNullSections(outbound map[string]any) {
	stream, ok := outbound["streamSettings"]
	if !ok {
		return
	}
	if stream == nil {
		delete(outbound, "streamSettings")
		return
	}
	streamSettings, ok := stream.(map[string]any)
	if !ok {
		return
	}
	if sockopt, ok := streamSettings["sockopt"]; ok && sockopt == nil {
		delete(streamSettings, "sockopt")
	}
}

// mergeBypass adds sockopt.interface while preserving every other stream
// setting. A non-object streamSettings or sockopt is refused rather than
// replaced, because silently dropping a transport field would change policy.
func mergeBypass(outbound map[string]any, name string) error {
	stream, ok := outbound["streamSettings"]
	if !ok || stream == nil {
		stream = map[string]any{}
		outbound["streamSettings"] = stream
	}
	streamSettings, ok := stream.(map[string]any)
	if !ok {
		return fmt.Errorf("streamSettings is not an object")
	}

	sockopt, ok := streamSettings["sockopt"]
	if !ok || sockopt == nil {
		sockopt = map[string]any{}
		streamSettings["sockopt"] = sockopt
	}
	sockoptSettings, ok := sockopt.(map[string]any)
	if !ok {
		return fmt.Errorf("sockopt is not an object")
	}
	sockoptSettings["interface"] = name
	return nil
}

func uniquePort(next portAllocator, used map[uint16]bool) (uint16, error) {
	for attempt := 0; attempt < 16; attempt++ {
		port, err := next()
		if err != nil {
			return 0, err
		}
		if port == 0 || used[port] {
			continue
		}
		used[port] = true
		return port, nil
	}
	return 0, fmt.Errorf("no unused loopback port")
}

func validID(id string) bool {
	if len(id) == 0 || len(id) > maxIDLength {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

func plainToken(s string) bool {
	for _, r := range s {
		if r <= 0x20 || r == 0x7f {
			return false
		}
		if unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
		switch r {
		case '"', '\'', '`':
			return false
		}
	}
	return true
}

func validInterface(name string) bool {
	if name == "" || len(name) > 15 || name == "." || name == ".." {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.' || r == ':':
		default:
			return false
		}
	}
	return true
}

func logLevelOrDefault(level string) string {
	switch level {
	case "debug", "info", "warning", "error", "none":
		return level
	default:
		return "warning"
	}
}

func randomToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// loopbackPort reserves a free loopback port and releases it. The small race
// before Xray binds it is bounded by the runtime's readiness check.
func loopbackPort() (uint16, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return uint16(ln.Addr().(*net.TCPAddr).Port), nil
}

func invalidFailure(message string, cause error) error {
	return &contract.Failure{
		Kind:    contract.ImportInvalid,
		Path:    contract.PathLocal,
		Op:      "xrayexec.config",
		Message: message,
		Err:     cause,
	}
}

func internalFailure(message string, cause error) error {
	return &contract.Failure{
		Kind:    contract.Internal,
		Path:    contract.PathLocal,
		Op:      "xrayexec.config",
		Message: message,
		Err:     cause,
	}
}
