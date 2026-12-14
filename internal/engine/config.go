package engine

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"strings"

	"github.com/xtls/xray-core/common/geodata"
	"github.com/xtls/xray-core/common/uuid"
	xraytls "github.com/xtls/xray-core/transport/internet/tls"

	"routelatch/internal/contract"
)

// The core configuration is generated from typed fields only. Nothing from an
// imported share link reaches the core as configuration: Record is already a
// sanitized, typed value (docs/contracts.md §5.4) and every field below is
// named here, so a new key in an imported payload cannot appear in the config.
// The generated document has exactly two root keys: "log" and "outbounds".
//
// There is no routing, no balancer, no DNS app, no API, no environment, no
// inbound, no policy, no stats and no direct/freedom outbound. The first
// outbound is a blackhole named rl-blocked: it is the dispatcher's default
// handler, so an accidental unforced dial fails closed instead of reaching the
// destination directly (spike/xray/FINDINGS.md §6). Pool dials always force
// their exit's tag, so the default handler is never used by design.

const (
	// BlockedTag is the tag of the fail-closed default outbound.
	BlockedTag = "rl-blocked"
	tagPrefix  = "rl-"

	maxXHTTPHeaders = 16
)

// coreConfig is the whole document we hand to the pinned core.
type coreConfig struct {
	Log       *coreLog       `json:"log,omitempty"`
	Outbounds []coreOutbound `json:"outbounds"`
}

type coreLog struct {
	LogLevel string `json:"loglevel"`
	// Error is "none": the pinned core's error lines can name the destination
	// of a dial, and D21 forbids recording a visited destination anywhere.
	// Dial failures are reported through typed Exit/kind values instead.
	Error  string `json:"error"`
	Access string `json:"access"`
}

type coreOutbound struct {
	Protocol string          `json:"protocol"`
	Tag      string          `json:"tag"`
	Settings any             `json:"settings,omitempty"`
	Stream   *streamSettings `json:"streamSettings,omitempty"`
}

type streamSettings struct {
	Network   string             `json:"network"`
	Security  string             `json:"security,omitempty"`
	TLS       *tlsSettings       `json:"tlsSettings,omitempty"`
	Reality   *realitySettings   `json:"realitySettings,omitempty"`
	WS        *wsSettings        `json:"wsSettings,omitempty"`
	GRPC      *grpcSettings      `json:"grpcSettings,omitempty"`
	XHTTP     map[string]any     `json:"xhttpSettings,omitempty"`
	FinalMask *finalMaskSettings `json:"finalmask,omitempty"`
}

// finalMaskSettings mirrors the pinned core's streamSettings.finalmask. RouteLatch
// emits only the TCP hello split: no UDP mask and no QUIC parameters.
type finalMaskSettings struct {
	TCP []fragmentMask `json:"tcp"`
}

type fragmentMask struct {
	Type     string               `json:"type"`
	Settings fragmentMaskSettings `json:"settings"`
}

// fragmentMaskSettings uses the core's range strings ("8-16"); the core parses
// the plain "from-to" form it documents for Int32Range.
type fragmentMaskSettings struct {
	Packets  string   `json:"packets"`
	Lengths  []string `json:"lengths"`
	Delays   []string `json:"delays"`
	MaxSplit string   `json:"maxSplit"`
}

type realitySettings struct {
	ServerName  string `json:"serverName,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	PublicKey   string `json:"publicKey,omitempty"`
	ShortID     string `json:"shortId,omitempty"`
	SpiderX     string `json:"spiderX,omitempty"`
}

type tlsSettings struct {
	ServerName           string   `json:"serverName,omitempty"`
	ALPN                 []string `json:"alpn,omitempty"`
	Fingerprint          string   `json:"fingerprint,omitempty"`
	PinnedPeerCertSHA256 string   `json:"pinnedPeerCertSha256,omitempty"`
	VerifyPeerCertByName string   `json:"verifyPeerCertByName,omitempty"`
}

type wsSettings struct {
	Host string `json:"host,omitempty"`
	Path string `json:"path,omitempty"`
}

type grpcSettings struct {
	ServiceName string `json:"serviceName,omitempty"`
}

type vlessSettings struct {
	Vnext []vlessTarget `json:"vnext"`
}

type vlessTarget struct {
	Address string      `json:"address"`
	Port    uint16      `json:"port"`
	Users   []vlessUser `json:"users"`
}

type vlessUser struct {
	ID         string `json:"id"`
	Encryption string `json:"encryption"`
	Flow       string `json:"flow,omitempty"`
}

type trojanSettings struct {
	Servers []trojanServer `json:"servers"`
}

type trojanServer struct {
	Address  string `json:"address"`
	Port     uint16 `json:"port"`
	Password string `json:"password"`
	Flow     string `json:"flow,omitempty"`
}

// shadowsocksSettings is the pinned core's client shape: one server entry
// carrying both the method and the password. There is no streamSettings for SS
// and no plugin runtime (D58).
type shadowsocksSettings struct {
	Servers []shadowsocksServer `json:"servers"`
}

type shadowsocksServer struct {
	Address  string `json:"address"`
	Port     uint16 `json:"port"`
	Method   string `json:"method"`
	Password string `json:"password"`
}

// vmessSettings mirrors the pinned VMess outbound. VMessAccount has no
// alterId field in this revision, so it is deliberately absent: a non-zero aid
// is rejected at import and never silently dropped here (D58).
type vmessSettings struct {
	Vnext []vmessTarget `json:"vnext"`
}

type vmessTarget struct {
	Address string      `json:"address"`
	Port    uint16      `json:"port"`
	Users   []vmessUser `json:"users"`
}

type vmessUser struct {
	ID       string `json:"id"`
	Security string `json:"security"`
}

// xhttpExtraKeys is the allow-list from docs/contracts.md §5.4. Keys outside it
// are refused rather than dropped: the importer is expected to have rejected
// them, so seeing one here is a bug or an attempt to widen the config surface.
var xhttpExtraKeys = map[string]bool{
	"host": true, "path": true, "mode": true, "headers": true,
	"xPaddingBytes": true, "noGRPCHeader": true, "noSSEHeader": true,
	"scMaxEachPostBytes": true, "scMinPostsIntervalMs": true,
	"scMaxBufferedPosts": true, "scStreamUpServerSecs": true,
	"xmux": true,
}

var xmuxKeys = map[string]bool{
	"maxConcurrency": true, "maxConnections": true, "cMaxReuseTimes": true,
	"hMaxRequestTimes": true, "hMaxReusableSecs": true, "hKeepAlivePeriod": true,
}

// tagFor is the stable engine tag of one record (docs/contracts.md §2.7). It
// depends only on the record id, never on the policy generation.
func tagFor(id contract.RecordID) string { return tagPrefix + string(id) }

// validateRecord checks the record shape and returns a typed failure. It does
// not consult health or status: exit selection and health belong to the pool,
// and the engine only answers "can this record be dialed at all".
func validateRecord(rec contract.Record) error {
	if rec.ID == "" {
		return invalidRecord("record id is empty")
	}
	if rec.DedupeKey == "" {
		return invalidRecord("record has no dedupe key")
	}
	if !validID(string(rec.ID)) {
		return invalidRecord("record id contains unsupported characters")
	}
	if tagFor(rec.ID) == BlockedTag {
		return invalidRecord("record id collides with the engine's fail-closed tag")
	}
	if !validServer(rec.Server) {
		return invalidRecord("exit server is not a usable host or IP address")
	}
	if rec.Port == 0 {
		return invalidRecord("exit port is missing")
	}
	if rec.InsecureTLS && rec.PinnedPeerCertSHA256 == "" && rec.VerifyPeerCertByName == "" {
		return &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "engine.record",
			Message: "skip-verify TLS is not dialable in v1; use a pinned certificate",
		}
	}
	// Invalid and Unsupported are trust states, not health: the record is
	// quarantined and must not gain a handler even if its fields look dialable.
	// Health states (unknown/healthy/cooling) are selection's business and are
	// deliberately ignored here.
	switch rec.Status {
	case contract.RecordInvalid:
		return invalidRecord("record is marked invalid")
	case contract.RecordUnsupported:
		return &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "engine.record",
			Message: "record is quarantined",
		}
	}

	switch rec.Protocol {
	case contract.ProtocolVLESS:
		if rec.Credentials.UserID == "" {
			return invalidRecord("vless record has no user id")
		}
		if !validUserID(rec.Credentials.UserID) {
			return invalidRecord("vless user id is not accepted by the pinned core")
		}
	case contract.ProtocolTrojan:
		if rec.Credentials.Password == "" {
			return invalidRecord("trojan record has no password")
		}
	case contract.ProtocolVMess:
		if rec.Credentials.UserID == "" {
			return invalidRecord("vmess record has no user id")
		}
		if !validUserID(rec.Credentials.UserID) {
			return invalidRecord("vmess user id is not accepted by the pinned core")
		}
		if _, ok := contract.CanonicalVMessSecurity(rec.VMessSecurity); !ok {
			return unsupportedRecord("VMess cipher is not accepted by the pinned core")
		}
		if rec.Flow != "" {
			return invalidRecord("VMess does not support flow")
		}
		switch rec.Transport {
		case contract.TransportRaw, contract.TransportWS, contract.TransportGRPC:
		default:
			return unsupportedRecord("VMess supports only the raw, ws or gRPC transport")
		}
		if rec.Transport != contract.TransportWS && (rec.Path != "" || rec.Host != "") {
			return &contract.Failure{
				Kind:    contract.Unsupported,
				Path:    contract.PathLocal,
				Op:      "engine.record",
				Message: "VMess record carries ws options that would be ignored",
			}
		}
		if rec.Transport != contract.TransportGRPC && rec.GRPCService != "" {
			return &contract.Failure{
				Kind:    contract.Unsupported,
				Path:    contract.PathLocal,
				Op:      "engine.record",
				Message: "VMess record carries a gRPC service without the gRPC transport",
			}
		}
		if len(rec.XHTTPExtra) > 0 {
			return unsupportedRecord("VMess XHTTP is outside this build")
		}
		if rec.Security != contract.SecurityNone && rec.Security != contract.SecurityTLS {
			return unsupportedRecord("VMess supports only none or tls transport security")
		}
		if rec.Security == contract.SecurityNone &&
			(rec.SNI != "" || len(rec.ALPN) > 0 || rec.Fingerprint != "" ||
				rec.PinnedPeerCertSHA256 != "" || rec.VerifyPeerCertByName != "") {
			return &contract.Failure{
				Kind:    contract.Unsupported,
				Path:    contract.PathLocal,
				Op:      "engine.record",
				Message: "VMess TLS options require TLS transport security",
			}
		}
	case contract.ProtocolShadowsocks:
		if rec.Credentials.Password == "" {
			return invalidRecord("shadowsocks record has no password")
		}
		if _, ok := contract.CanonicalShadowsocksMethod(rec.ShadowsocksMethod); !ok {
			return unsupportedRecord("Shadowsocks method is not accepted by the pinned core")
		}
		if !contract.ValidShadowsocksKey(rec.ShadowsocksMethod, rec.Credentials.Password) {
			return invalidRecord("Shadowsocks 2022 key does not have the pinned core's key length")
		}
		if rec.Transport != contract.TransportRaw || rec.Security != contract.SecurityNone {
			return unsupportedRecord("Shadowsocks supports only the raw transport without TLS")
		}
		if rec.SNI != "" || len(rec.ALPN) > 0 || rec.Fingerprint != "" || rec.Flow != "" ||
			rec.GRPCService != "" || rec.Path != "" || rec.Host != "" || len(rec.XHTTPExtra) > 0 ||
			rec.PinnedPeerCertSHA256 != "" || rec.VerifyPeerCertByName != "" ||
			rec.PublicKey != "" || rec.ShortID != "" || rec.SpiderX != "" {
			return &contract.Failure{
				Kind:    contract.Unsupported,
				Path:    contract.PathLocal,
				Op:      "engine.record",
				Message: "Shadowsocks record carries transport options that would be ignored",
			}
		}
	case contract.ProtocolSOCKS5:
		// Credentials are optional; the adapter offers both no-auth and
		// username/password when a user id is present. RFC 1929 caps each
		// field at 255 bytes.
		if len(rec.Credentials.UserID) > 255 || len(rec.Credentials.Password) > 255 {
			return invalidRecord("socks5 credentials are too long")
		}
		// A SOCKS5 exit is dialed by our own plaintext client. Accepting any
		// other transport/security value here would leave the user, status and
		// audit trail claiming TLS while auth and traffic went out in the
		// clear, and would drop a configured pin silently. Refuse the record
		// instead of downgrading it.
		if rec.Transport != contract.TransportRaw || rec.Security != contract.SecurityNone {
			return &contract.Failure{
				Kind:    contract.Unsupported,
				Path:    contract.PathLocal,
				Op:      "engine.record",
				Message: "SOCKS5 exits support only the raw transport without TLS in v1",
			}
		}
		if rec.SNI != "" || len(rec.ALPN) > 0 || rec.Fingerprint != "" || rec.Flow != "" ||
			rec.GRPCService != "" || rec.Path != "" || rec.Host != "" || len(rec.XHTTPExtra) > 0 ||
			rec.PinnedPeerCertSHA256 != "" || rec.VerifyPeerCertByName != "" {
			return &contract.Failure{
				Kind:    contract.Unsupported,
				Path:    contract.PathLocal,
				Op:      "engine.record",
				Message: "SOCKS5 record carries transport options that would be ignored",
			}
		}
	case contract.ProtocolHysteria2:
		if err := validateHysteria2Record(rec); err != nil {
			return err
		}
	case contract.ProtocolHTTP:
		return &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "engine.record",
			Message: "HTTP proxy exits are not supported in v1",
		}
	default:
		return &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "engine.record",
			Message: "exit protocol is outside v1",
		}
	}

	switch rec.Transport {
	case contract.TransportRaw, contract.TransportTLS, contract.TransportWS,
		contract.TransportGRPC, contract.TransportXHTTP:
	default:
		return &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "engine.record",
			Message: "exit transport is outside v1",
		}
	}

	if rec.Transport == contract.TransportTLS && rec.Security != contract.SecurityTLS &&
		rec.Security != contract.SecurityReality {
		return &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "engine.record",
			Message: "TLS transport without TLS security",
		}
	}

	// The pinned core refuses plaintext VLESS/Trojan to a public address
	// (infra/conf/xray.go requiresTransportSecurity). That is a policy limit of
	// the engine, not a malformed record, so it is Unsupported rather than a
	// record-validation error. Loopback, private and non-public domains remain
	// usable, which is what the loopback tests exercise. SOCKS5, VMess and
	// Shadowsocks are exempt: they are dialed by our adapter or carry their own
	// protocol authentication/encryption.
	if (rec.Protocol == contract.ProtocolVLESS || rec.Protocol == contract.ProtocolTrojan) &&
		rec.Security != contract.SecurityTLS && rec.Security != contract.SecurityReality &&
		publicServer(rec.Server) {
		return &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "engine.record",
			Message: "the pinned core prohibits VLESS/Trojan without TLS to a public exit",
		}
	}

	switch rec.Security {
	case contract.SecurityNone:
		if rec.PinnedPeerCertSHA256 != "" || rec.VerifyPeerCertByName != "" {
			return &contract.Failure{
				Kind:    contract.Unsupported,
				Path:    contract.PathLocal,
				Op:      "engine.record",
				Message: "certificate pin without TLS security",
			}
		}
	case contract.SecurityTLS:
	case contract.SecurityReality:
		if rec.Protocol != contract.ProtocolVLESS && rec.Protocol != contract.ProtocolTrojan {
			return unsupportedRecord("REALITY supports only VLESS or Trojan")
		}
		if rec.Transport != contract.TransportRaw && rec.Transport != contract.TransportGRPC &&
			rec.Transport != contract.TransportXHTTP {
			return &contract.Failure{
				Kind:    contract.Unsupported,
				Path:    contract.PathLocal,
				Op:      "engine.record",
				Message: "REALITY supports only the raw, gRPC or XHTTP transport",
			}
		}
		if len(rec.ALPN) > 0 {
			return invalidRecord("REALITY does not accept an explicit ALPN")
		}
		if rec.PinnedPeerCertSHA256 != "" || rec.VerifyPeerCertByName != "" {
			return invalidRecord("REALITY does not accept certificate pinning or name verification")
		}
		if !validRealityPublicKey(rec.PublicKey) {
			return invalidRecord("REALITY public key is not a base64url-encoded 32-byte value")
		}
		if !validRealityShortID(rec.ShortID) {
			return invalidRecord("REALITY short id is not at most 16 hex characters")
		}
		if rec.SpiderX != "" && !strings.HasPrefix(rec.SpiderX, "/") {
			return invalidRecord("REALITY spiderX must be an absolute path")
		}
	default:
		return &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "engine.record",
			Message: "exit security is outside v1",
		}
	}

	// Import accepts a fingerprint for every profile, and the pinned core dials
	// it through uTLS. Validate it here for both TLS and REALITY so a typo is a
	// record defect instead of a core build error; the two presets that turn
	// uTLS off are refused as unsupported, not silently downgraded to Go TLS.
	if rec.Security == contract.SecurityTLS || rec.Security == contract.SecurityReality {
		if err := validateFingerprint(rec.Fingerprint); err != nil {
			return err
		}
	}

	if rec.Transport == contract.TransportGRPC && rec.GRPCService == "" {
		return invalidRecord("gRPC record has no service name")
	}
	switch rec.Protocol {
	case contract.ProtocolVLESS:
		// The pinned core removed flow support everywhere except VLESS
		// vision, including the udp443 variant that lets Vision carry
		// UDP/443 (docs/contracts.md §11.5). A Trojan record with a flow is a
		// removed feature, not a software defect.
		if rec.Flow != "" && rec.Flow != "xtls-rprx-vision" &&
			rec.Flow != "xtls-rprx-vision-udp443" {
			return invalidRecord("flow is not supported by the pinned core")
		}
	case contract.ProtocolTrojan:
		if rec.Flow != "" {
			return &contract.Failure{
				Kind:    contract.Unsupported,
				Path:    contract.PathLocal,
				Op:      "engine.record",
				Message: "the pinned core removed flow support for Trojan",
			}
		}
	}
	if rec.PinnedPeerCertSHA256 != "" && !validSHA256(rec.PinnedPeerCertSHA256) {
		return invalidRecord("pinned certificate hash is not 64 hex characters")
	}
	if err := validName("server name", rec.SNI); err != nil {
		return err
	}
	if err := validName("certificate name", rec.VerifyPeerCertByName); err != nil {
		return err
	}
	for _, alpn := range rec.ALPN {
		if alpn == "" || len(alpn) > 255 || strings.ContainsAny(alpn, " \t\r\n") {
			return invalidRecord("ALPN value is not usable")
		}
	}
	if strings.ContainsAny(rec.Path, "\r\n") || strings.ContainsAny(rec.Host, "\r\n") {
		return invalidRecord("record path or host contains a line break")
	}
	if _, err := xhttpBlock(rec); err != nil {
		return err
	}
	return nil
}

// maxSidecarMbps mirrors the importer's bound for an explicit, trusted
// bandwidth. A value outside it is a record defect, not a silent clamp.
const maxSidecarMbps = 100000

// validateHysteria2Record checks the settings RouteLatch can actually enforce
// in the separate sing-box config. Anything it would have to ignore is
// refused: a silent downgrade is not acceptable (D18, D21).
func validateHysteria2Record(rec contract.Record) error {
	unsupported := func(message string) error {
		return &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "engine.record",
			Message: message,
		}
	}
	if rec.Credentials.Password == "" || len(rec.Credentials.Password) > 4096 ||
		strings.ContainsAny(rec.Credentials.Password, "\r\n\x00") {
		return invalidRecord("hysteria2 record has no usable password")
	}
	if rec.Transport != contract.TransportRaw || rec.Security != contract.SecurityTLS {
		return unsupported("hysteria2 requires the raw transport with TLS")
	}
	switch rec.Hysteria2Obfs {
	case "", "salamander", "gecko":
	default:
		return unsupported("hysteria2 obfs is not supported")
	}
	if strings.ContainsAny(rec.Hysteria2ObfsPassword, "\r\n\x00") ||
		(rec.Hysteria2Obfs == "salamander" && rec.Hysteria2ObfsPassword == "") {
		return invalidRecord("hysteria2 obfs password is not usable")
	}
	if rec.Hysteria2UpMbps > maxSidecarMbps || rec.Hysteria2DownMbps > maxSidecarMbps {
		return invalidRecord("hysteria2 bandwidth is out of range")
	}
	// sing-box cannot enforce a hex leaf pin (its pin option is a base64
	// public-key hash), so a pinned record would lose its constraint. Refuse
	// it rather than weaken verification.
	if rec.PinnedPeerCertSHA256 != "" {
		return unsupported("hysteria2 certificate pins cannot be enforced by the sidecar")
	}
	if rec.Flow != "" || rec.Path != "" || rec.Host != "" || rec.GRPCService != "" ||
		len(rec.XHTTPExtra) > 0 || len(rec.ALPN) > 0 || rec.Fingerprint != "" {
		return unsupported("hysteria2 record carries transport options that would be ignored")
	}
	return nil
}

// outboundOptions carries the engine options that shape generated outbounds.
// Both Start and CheckRecordWithOptions pass it through buildOutboundWith, so
// the per-record document and the combined Start document cannot diverge.
type outboundOptions struct {
	fragmentTLSHello bool
}

// buildOutbound returns the core outbound for a core-backed record, or nil for
// a record dialed without a core handler (SOCKS5 by our adapter, hysteria2 by
// the separate sidecar). Such a record has no engine tag on the pinned core.
func buildOutbound(rec contract.Record) (*coreOutbound, error) {
	return buildOutboundWith(rec, outboundOptions{})
}

// buildOutboundWith is buildOutbound with explicit stream shaping.
func buildOutboundWith(rec contract.Record, opts outboundOptions) (*coreOutbound, error) {
	if rec.Protocol == contract.ProtocolSOCKS5 || rec.Protocol == contract.ProtocolHysteria2 {
		return nil, nil
	}

	ob := &coreOutbound{Tag: tagFor(rec.ID)}
	ss := &streamSettings{}
	switch rec.Transport {
	case contract.TransportRaw, contract.TransportTLS:
		ss.Network = "tcp"
	case contract.TransportWS:
		ss.Network = "ws"
		ss.WS = &wsSettings{Host: rec.Host, Path: rec.Path}
	case contract.TransportGRPC:
		ss.Network = "grpc"
		ss.GRPC = &grpcSettings{ServiceName: rec.GRPCService}
	case contract.TransportXHTTP:
		ss.Network = "xhttp"
		block, err := xhttpBlock(rec)
		if err != nil {
			return nil, err
		}
		ss.XHTTP = block
	}

	// The pinned core's uTLS table is lowercase and a profile name never carries
	// surrounding whitespace. Normalize before emitting so a mixed-case import
	// cannot pass validation and then be rejected by the REALITY dialer, which
	// looks the name up without folding case.
	fingerprint := strings.ToLower(strings.TrimSpace(rec.Fingerprint))
	switch rec.Security {
	case contract.SecurityTLS:
		ss.Security = "tls"
		ss.TLS = &tlsSettings{
			ServerName:           rec.SNI,
			ALPN:                 rec.ALPN,
			Fingerprint:          fingerprint,
			PinnedPeerCertSHA256: rec.PinnedPeerCertSHA256,
			VerifyPeerCertByName: rec.VerifyPeerCertByName,
		}
	case contract.SecurityReality:
		ss.Security = "reality"
		ss.Reality = &realitySettings{
			ServerName:  rec.SNI,
			Fingerprint: fingerprint,
			PublicKey:   rec.PublicKey,
			ShortID:     rec.ShortID,
			SpiderX:     rec.SpiderX,
		}
	}
	ob.Stream = ss
	if rec.Protocol == contract.ProtocolShadowsocks {
		// Shadowsocks has no Xray streamSettings; the cipher is the transport.
		ob.Stream = nil
	}

	switch rec.Protocol {
	case contract.ProtocolVLESS:
		ob.Protocol = "vless"
		ob.Settings = vlessSettings{Vnext: []vlessTarget{{
			Address: rec.Server,
			Port:    rec.Port,
			Users: []vlessUser{{
				ID:         rec.Credentials.UserID,
				Encryption: "none",
				Flow:       rec.Flow,
			}},
		}}}
	case contract.ProtocolTrojan:
		ob.Protocol = "trojan"
		ob.Settings = trojanSettings{Servers: []trojanServer{{
			Address:  rec.Server,
			Port:     rec.Port,
			Password: rec.Credentials.Password,
			Flow:     rec.Flow,
		}}}
	case contract.ProtocolVMess:
		security, ok := contract.CanonicalVMessSecurity(rec.VMessSecurity)
		if !ok {
			return nil, unsupportedRecord("VMess cipher is not accepted by the pinned core")
		}
		ob.Protocol = "vmess"
		ob.Settings = vmessSettings{Vnext: []vmessTarget{{
			Address: rec.Server,
			Port:    rec.Port,
			Users: []vmessUser{{
				ID:       rec.Credentials.UserID,
				Security: security,
			}},
		}}}
	case contract.ProtocolShadowsocks:
		method, ok := contract.CanonicalShadowsocksMethod(rec.ShadowsocksMethod)
		if !ok {
			return nil, unsupportedRecord("Shadowsocks method is not accepted by the pinned core")
		}
		ob.Protocol = "shadowsocks"
		ob.Settings = shadowsocksSettings{Servers: []shadowsocksServer{{
			Address:  rec.Server,
			Port:     rec.Port,
			Method:   method,
			Password: rec.Credentials.Password,
		}}}
	default:
		return nil, &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "engine.record",
			Message: "exit protocol is outside v1",
		}
	}
	if opts.fragmentTLSHello && tlsFragmentEligible(rec) {
		ob.Stream.FinalMask = tlsHelloFragment()
	}
	return ob, nil
}

// tlsFragmentEligible reports whether a TLS-hello split can shape this exit's
// stream. It is limited to TCP-carried TLS/REALITY outbounds: plaintext raw and
// Shadowsocks records carry no TLS stream. XHTTP is eligible unless its ALPN is
// exactly ["h3"], because only that exact single value selects H3/QUIC; a
// multi-entry list such as ["h3","h2"] negotiates H2 over TCP.
func tlsFragmentEligible(rec contract.Record) bool {
	if rec.Security != contract.SecurityTLS && rec.Security != contract.SecurityReality {
		return false
	}
	switch rec.Transport {
	case contract.TransportRaw, contract.TransportTLS,
		contract.TransportWS, contract.TransportGRPC:
		return true
	case contract.TransportXHTTP:
		return !(len(rec.ALPN) == 1 && rec.ALPN[0] == "h3")
	default:
		return false
	}
}

// tlsHelloFragment returns the opt-in ClientHello split. It changes the shape
// of the first TCP writes only: it does not encrypt, hide the SNI, add padding,
// or protect QUIC/UDP, and it enables neither mux nor TCP Fast Open.
func tlsHelloFragment() *finalMaskSettings {
	return &finalMaskSettings{TCP: []fragmentMask{{
		Type: "fragment",
		Settings: fragmentMaskSettings{
			Packets:  "tlshello",
			Lengths:  []string{"8-16", "16-32"},
			Delays:   []string{"1-2"},
			MaxSplit: "3-6",
		},
	}}}
}

// xhttpBlock returns the allow-listed xhttpSettings block for a record. Both
// host and path come from typed fields; extra is copied key by key only after
// its keys are checked, and header names/values are validated so they cannot
// inject a line break into the HTTP request.
func xhttpBlock(rec contract.Record) (map[string]any, error) {
	if strings.ContainsAny(rec.Host, "\r\n") || strings.ContainsAny(rec.Path, "\r\n") {
		return nil, invalidRecord("record path or host contains a line break")
	}
	for key := range rec.XHTTPExtra {
		if !xhttpExtraKeys[key] {
			return nil, &contract.Failure{
				Kind:    contract.Unsupported,
				Path:    contract.PathLocal,
				Op:      "engine.record",
				Message: "xhttp extra field is not allowed",
			}
		}
	}
	block := make(map[string]any, len(rec.XHTTPExtra)+2)
	if rec.Host != "" {
		block["host"] = rec.Host
	}
	if rec.Path != "" {
		block["path"] = rec.Path
	}
	for key, value := range rec.XHTTPExtra {
		switch key {
		case "headers":
			headers, ok := value.(map[string]any)
			if !ok || len(headers) > maxXHTTPHeaders {
				return nil, invalidRecord("xhttp headers are not a usable map")
			}
			out := make(map[string]string, len(headers))
			for name, raw := range headers {
				if !validHeaderName(name) {
					return nil, invalidRecord("xhttp header name is invalid")
				}
				text, ok := raw.(string)
				if !ok || strings.ContainsAny(text, "\r\n") {
					return nil, invalidRecord("xhttp header value is invalid")
				}
				out[name] = text
			}
			block["headers"] = out
		case "xmux":
			xmux, ok := value.(map[string]any)
			if !ok {
				return nil, invalidRecord("xhttp xmux is not a map")
			}
			out := make(map[string]any, len(xmux))
			for name, raw := range xmux {
				if !xmuxKeys[name] {
					return nil, &contract.Failure{
						Kind:    contract.Unsupported,
						Path:    contract.PathLocal,
						Op:      "engine.record",
						Message: "xhttp xmux field is not allowed",
					}
				}
				out[name] = raw
			}
			block["xmux"] = out
		default:
			block[key] = value
		}
	}
	return block, nil
}

func generatedConfig(logLevel string, outbounds []coreOutbound) ([]byte, error) {
	doc := coreConfig{
		Log:       &coreLog{LogLevel: logLevel, Error: "none", Access: "none"},
		Outbounds: append([]coreOutbound{{Protocol: "blackhole", Tag: BlockedTag}}, outbounds...),
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, &contract.Failure{
			Kind:    contract.Internal,
			Path:    contract.PathLocal,
			Op:      "engine.config",
			Message: "generated configuration could not be encoded",
			Err:     err,
		}
	}
	return raw, nil
}

func invalidRecord(message string) error {
	return &contract.Failure{
		Kind:    contract.ImportInvalid,
		Path:    contract.PathLocal,
		Op:      "engine.record",
		Message: message,
	}
}

func unsupportedRecord(message string) error {
	return &contract.Failure{
		Kind:    contract.Unsupported,
		Path:    contract.PathLocal,
		Op:      "engine.record",
		Message: message,
	}
}

func validID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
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

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// validRealityPublicKey mirrors the pinned core's REALITY client check:
// base64url (unpadded) text that decodes to a 32-byte X25519 public key.
func validRealityPublicKey(value string) bool {
	if value == "" {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(raw) == 32
}

// validRealityShortID mirrors the pinned core: an optional even-length hex
// string of at most 16 characters (8 bytes).
func validRealityShortID(value string) bool {
	if value == "" {
		return true
	}
	if len(value) > 16 || len(value)%2 != 0 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// unsupportedFingerprintReason is the stable message for a fingerprint that
// turns uTLS off. The record is refused rather than dialed with plain Go TLS.
const unsupportedFingerprintReason = "fingerprint selects plain Go TLS without uTLS and is not supported"

// validateFingerprint uses the pinned core's own uTLS table, so the engine and
// the core agree on accepted names. Empty keeps the core's Chrome default. The
// two non-uTLS presets are unsupported; anything else outside the table is a
// record defect. The message never echoes the value, so it stays redacted.
func validateFingerprint(value string) error {
	value = strings.ToLower(strings.TrimSpace(value))
	switch value {
	case "":
		return nil
	case "unsafe", "hellogolang":
		return unsupportedRecord(unsupportedFingerprintReason)
	}
	if xraytls.GetFingerprint(value) == nil {
		return invalidRecord("fingerprint is not accepted by the pinned core")
	}
	return nil
}

// validUserID uses the pinned core's own parser, so accepted forms (dashed
// UUID, 32 hex characters, or a 1-30 byte legacy id) match what the core will
// dial instead of a stricter local guess that would block a whole subscription.
func validUserID(value string) bool {
	_, err := uuid.ParseString(value)
	return err == nil
}

// validServer accepts an IP literal (optionally bracketed IPv6) or a hostname.
// The record's Server is an address, never a URL or host:port pair; those shapes
// used to reach the core and come back as an "internal" error.
func validServer(value string) bool {
	if value == "" || len(value) > 253 || strings.ContainsAny(value, " \t\r\n/@?#") {
		return false
	}
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		_, err := netip.ParseAddr(value[1 : len(value)-1])
		return err == nil
	}
	if _, err := netip.ParseAddr(value); err == nil {
		return true
	}
	if strings.HasSuffix(value, ".") {
		value = strings.TrimSuffix(value, ".")
	}
	if value == "" || len(value) > 253 || strings.Contains(value, "..") {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			default:
				return false
			}
		}
	}
	return true
}

// validName rejects an empty-or-unusable TLS name. It is a shape check; the
// certificate itself is still verified against it by the core.
func validName(what, value string) error {
	if value == "" {
		return nil
	}
	if len(value) > 253 || strings.ContainsAny(value, " \t\r\n/") {
		return invalidRecord(what + " is not usable")
	}
	return nil
}

// publicServer reports whether the pinned core would demand transport security
// for this exit address. It mirrors requiresTransportSecurity in the pinned
// config layer, including its private-domain list.
func publicServer(server string) bool {
	host := server
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		return !(addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast())
	}
	domain := strings.TrimSuffix(strings.ToLower(host), ".")
	return !geodata.GetPrivateDomainMatcher().MatchAny(domain)
}

func validHeaderName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", r):
		default:
			return false
		}
	}
	return true
}

// logLevelOrDefault maps an empty or unknown level to the engine default. The
// level is kept for the generated document, but both the error and the access
// sink are disabled, so the core never writes a per-request line or a
// destination (D21).
func logLevelOrDefault(level string) string {
	switch level {
	case "debug", "info", "warning", "error", "none":
		return level
	default:
		return "warning"
	}
}

// describeConfigError keeps core build errors (which may carry record fields)
// out of the user-facing message. It exists so callers cannot accidentally
// format a config error that mentions a credential.
func describeConfigError(err error) error {
	if err == nil {
		return nil
	}
	return &contract.Failure{
		Kind:    contract.Internal,
		Path:    contract.PathLocal,
		Op:      "engine.config",
		Message: "the pinned core rejected the engine configuration",
		Err:     err,
	}
}

// describeRecordError is the same for a document built from one record: the
// pinned core rejecting it means the record shape got past our validation, so
// the honest classification is a rejected record, not a software defect.
func describeRecordError(err error) error {
	if err == nil {
		return nil
	}
	return &contract.Failure{
		Kind:    contract.ImportInvalid,
		Path:    contract.PathLocal,
		Op:      "engine.record",
		Message: "the pinned core rejected the record configuration",
		Err:     err,
	}
}
