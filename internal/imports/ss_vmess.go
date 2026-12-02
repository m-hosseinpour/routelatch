package imports

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"routelatch/internal/contract"
)

// parseShadowsocksLink projects the three SS share-link shapes without ever
// handing the raw text to the engine: SIP002 with base64 userinfo, SIP002 with
// the SS2022 plain method:password userinfo, and the legacy fully-base64 form.
// The method is canonicalized and validated against the pinned core's list;
// plugins are rejected rather than imported as undialable nodes (D58).
func parseShadowsocksLink(raw string, srcID contract.SourceID, order int, now time.Time, audit *Audit) contract.Record {
	trimmed := strings.TrimSpace(raw)
	name := fragmentName(trimmed)
	body := strings.TrimSpace(trimmed[len("ss://"):])
	if i := strings.LastIndexByte(body, '#'); i >= 0 {
		body = body[:i]
	}

	var query url.Values
	pluginPresent := false
	if i := strings.IndexByte(body, '?'); i >= 0 {
		rawQuery := body[i+1:]
		pluginPresent = queryHasPlugin(rawQuery)
		values, err := url.ParseQuery(rawQuery)
		if err != nil {
			// SIP002 plugin values commonly contain a raw semicolon, which
			// url.ParseQuery rejects. That is still a plugin link, so report
			// the precise reason instead of invalid_json.
			if pluginPresent {
				return buildRecord(shadowsocksNode(name), &rejection{contract.RecordUnsupported, ReasonShadowsocksPlugin}, srcID, order, now, audit)
			}
			return rawKeyed(buildRecord(shadowsocksNode(name), &rejection{contract.RecordInvalid, ReasonInvalidJSON}, srcID, order, now, audit), trimmed)
		}
		query = values
		body = body[:i]
	}

	credentials, hostPort := "", ""
	if i := strings.LastIndexByte(body, '@'); i >= 0 {
		credentials, hostPort = body[:i], body[i+1:]
	} else {
		// Legacy: the whole authority is base64(method:password@host:port).
		decoded, ok := decodeAnyBase64(body)
		if !ok {
			return rawKeyed(buildRecord(shadowsocksNode(name), &rejection{contract.RecordInvalid, ReasonInvalidJSON}, srcID, order, now, audit), trimmed)
		}
		decodedText := string(decoded)
		if i := strings.IndexByte(decodedText, '?'); i >= 0 {
			rawQuery := decodedText[i+1:]
			if queryHasPlugin(rawQuery) {
				pluginPresent = true
			}
			values, err := url.ParseQuery(rawQuery)
			if err != nil {
				if pluginPresent {
					return buildRecord(shadowsocksNode(name), &rejection{contract.RecordUnsupported, ReasonShadowsocksPlugin}, srcID, order, now, audit)
				}
				return rawKeyed(buildRecord(shadowsocksNode(name), &rejection{contract.RecordInvalid, ReasonInvalidJSON}, srcID, order, now, audit), trimmed)
			}
			for key, vals := range values {
				if query == nil {
					query = make(url.Values)
				}
				query[key] = append(query[key], vals...)
			}
			decodedText = decodedText[:i]
		}
		j := strings.LastIndexByte(decodedText, '@')
		if j < 0 {
			return rawKeyed(buildRecord(shadowsocksNode(name), &rejection{contract.RecordInvalid, ReasonInvalidJSON}, srcID, order, now, audit), trimmed)
		}
		credentials, hostPort = decodedText[:j], decodedText[j+1:]
	}

	method, password, ok := splitShadowsocksCredentials(credentials)
	n := shadowsocksNode(name)
	n.creds.Password = password
	if method != "" {
		if canonical, supported := contract.CanonicalShadowsocksMethod(method); supported {
			n.ssMethod = canonical
		} else {
			n.ssMethod = strings.ToLower(strings.TrimSpace(method))
		}
	}

	var rej *rejection
	if !ok {
		rej = &rejection{contract.RecordInvalid, ReasonNoCredential}
	}
	if server, err := NormalizeServer(hostnameOf(hostPort)); err != nil || hostnameOf(hostPort) == "" {
		if rej == nil {
			rej = &rejection{contract.RecordInvalid, ReasonInvalidServer}
		}
	} else {
		n.server = server
	}
	if port, ok := portOf(hostPort); ok {
		n.port = port
	} else if rej == nil {
		rej = &rejection{contract.RecordInvalid, ReasonInvalidPort}
	}
	if pluginPresent || queryHasPluginValues(query) {
		if rej == nil {
			rej = &rejection{contract.RecordUnsupported, ReasonShadowsocksPlugin}
		}
	} else if len(query) > 0 {
		// SIP002 has no other node parameter. A TLS/path-like parameter (sni,
		// alpn, fp, allowInsecure, pin, ...) must not be dropped silently.
		if rej == nil {
			rej = &rejection{contract.RecordUnsupported, ReasonShadowsocksSetting}
		}
	}
	return buildRecord(n, rej, srcID, order, now, audit)
}

func shadowsocksNode(name string) node {
	return node{
		protocol:  contract.ProtocolShadowsocks,
		name:      name,
		transport: contract.TransportRaw,
		security:  contract.SecurityNone,
	}
}

// parseVMessLink projects the v2rayN-style base64 JSON. Authentication fields
// are checked explicitly: a non-zero alterId cannot be honored by the pinned
// core, and a cipher outside the pinned builder's set is refused instead of
// being silently converted to AUTO (D58).
func parseVMessLink(raw string, srcID contract.SourceID, order int, now time.Time, audit *Audit) contract.Record {
	trimmed := strings.TrimSpace(raw)
	name := fragmentName(trimmed)
	body := strings.TrimSpace(trimmed[len("vmess://"):])
	if i := strings.LastIndexByte(body, '#'); i >= 0 {
		body = body[:i]
	}
	if i := strings.IndexByte(body, '?'); i >= 0 {
		body = body[:i]
	}
	decoded, ok := decodeAnyBase64(body)
	if !ok {
		return rawKeyed(buildRecord(node{name: name}, &rejection{contract.RecordInvalid, ReasonInvalidJSON}, srcID, order, now, audit), trimmed)
	}
	dec := json.NewDecoder(bytes.NewReader(decoded))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return rawKeyed(buildRecord(node{name: name}, &rejection{contract.RecordInvalid, ReasonInvalidJSON}, srcID, order, now, audit), trimmed)
	}
	m, ok := root.(map[string]any)
	if !ok {
		return rawKeyed(buildRecord(node{name: name}, &rejection{contract.RecordInvalid, ReasonInvalidJSON}, srcID, order, now, audit), trimmed)
	}
	if reason := validateRecordJSON(m); reason != "" {
		return rawKeyed(buildRecord(node{name: name}, &rejection{contract.RecordInvalid, reason}, srcID, order, now, audit), trimmed)
	}
	if name == "" {
		name = getString(m, "ps", "remarks", "name")
	}

	n := node{
		protocol:  contract.ProtocolVMess,
		name:      name,
		transport: contract.TransportRaw,
		security:  contract.SecurityNone,
	}
	var rej *rejection
	reject := func(status contract.RecordStatus, reason string) {
		if rej == nil {
			rej = &rejection{status, reason}
		}
	}

	if server, err := NormalizeServer(getString(m, "add", "address", "server")); err != nil || server == "" {
		reject(contract.RecordInvalid, ReasonInvalidServer)
	} else {
		n.server = server
	}
	if port, ok := getPort(m, "port"); ok {
		n.port = port
	} else {
		reject(contract.RecordInvalid, ReasonInvalidPort)
	}
	uuid := strings.ToLower(getString(m, "id", "uuid"))
	if !noControl(uuid) {
		reject(contract.RecordInvalid, ReasonInvalidCredential)
	} else {
		n.creds.UserID = uuid
	}

	if rawAID, present := lookup(m, "aid", "alterId"); present && rawAID != nil {
		if aid, ok := intValue(rawAID); !ok || aid != 0 {
			reject(contract.RecordUnsupported, ReasonVMessAlterID)
		}
	}

	if security, ok := contract.CanonicalVMessSecurity(getString(m, "scy", "security")); ok {
		n.vmessSecurity = security
	} else {
		reject(contract.RecordUnsupported, ReasonVMessSecurity)
	}

	transport, ok := transportFromString(getString(m, "net", "network"))
	if !ok {
		reject(contract.RecordUnsupported, ReasonUnsupportedTransport)
	}
	n.transport = transport

	if header := strings.ToLower(getString(m, "type", "headerType")); header != "" && header != "none" {
		reject(contract.RecordUnsupported, ReasonVMessHeader)
	}

	switch strings.ToLower(getString(m, "tls")) {
	case "", "none":
		n.security = contract.SecurityNone
	case "tls":
		n.security = contract.SecurityTLS
	default:
		reject(contract.RecordUnsupported, ReasonUnsupportedSecurity)
	}

	n.sni = getString(m, "sni", "serverName")
	n.fp = getString(m, "fp", "fingerprint")
	if rawALPN, present := lookup(m, "alpn"); present {
		n.alpn = alpnStrings(rawALPN)
	}
	n.host = getString(m, "host")
	if n.transport == contract.TransportGRPC {
		n.grpc = getString(m, "path")
	} else {
		n.path = getString(m, "path")
	}
	if truthy(getString(m, "allowInsecure", "insecure")) || boolValue(m["allowInsecure"]) {
		n.insecure = true
	}
	if pinRaw := getString(m, "pinSHA256", "pinnedPeerCertSha256"); pinRaw != "" {
		if pin, ok := validatePin(pinRaw); ok {
			n.pin = pin
		} else {
			reject(contract.RecordInvalid, ReasonInvalidPin)
		}
	}
	if vn := getString(m, "verifyPeerCertByName"); vn != "" {
		if name, ok := validateVerifyName(vn); ok {
			n.verify = name
		} else {
			reject(contract.RecordInvalid, ReasonInvalidVerifyName)
		}
	}
	if _, present := lookup(m, "mux"); present && audit != nil {
		audit.DroppedKeys++
	}
	return buildRecord(n, rej, srcID, order, now, audit)
}

// splitShadowsocksCredentials accepts both SIP002 userinfo encodings. A colon
// means the SS2022 plain form; otherwise the value is base64(method:password).
func splitShadowsocksCredentials(raw string) (string, string, bool) {
	decoded, err := url.PathUnescape(strings.TrimSpace(raw))
	if err != nil {
		return "", "", false
	}
	if strings.Contains(decoded, ":") {
		method, password, ok := strings.Cut(decoded, ":")
		return strings.TrimSpace(method), password, ok && password != ""
	}
	plain, ok := decodeAnyBase64(decoded)
	if !ok {
		return "", "", false
	}
	method, password, ok := strings.Cut(string(plain), ":")
	return strings.TrimSpace(method), password, ok && password != ""
}

func decodeAnyBase64(raw string) ([]byte, bool) {
	compact := strings.TrimSpace(raw)
	if compact == "" {
		return nil, false
	}
	for _, encoding := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		decoded, err := encoding.DecodeString(compact)
		if err == nil && len(decoded) > 0 {
			return decoded, true
		}
	}
	return nil, false
}

func queryHasPlugin(rawQuery string) bool {
	for _, part := range strings.Split(rawQuery, "&") {
		key := part
		if i := strings.IndexByte(key, '='); i >= 0 {
			key = key[:i]
		}
		// The key itself may be percent-encoded (e.g. %70lugin); decode it
		// before the comparison so an encoded plugin key still gets the
		// precise plugin reason instead of invalid_json.
		if decoded, err := url.PathUnescape(key); err == nil {
			key = decoded
		}
		if strings.EqualFold(key, "plugin") {
			return true
		}
	}
	return false
}

func queryHasPluginValues(query url.Values) bool {
	for key := range query {
		if strings.EqualFold(key, "plugin") {
			return true
		}
	}
	return false
}

func hostnameOf(hostPort string) string {
	if i := strings.LastIndexByte(hostPort, '@'); i >= 0 {
		hostPort = hostPort[i+1:]
	}
	u, err := url.Parse("//" + hostPort)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func portOf(hostPort string) (uint16, bool) {
	u, err := url.Parse("//" + hostPort)
	if err != nil {
		return 0, false
	}
	return parsePort(u.Port())
}
