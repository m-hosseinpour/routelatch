package contract

import (
	"encoding/base64"
	"strings"
)

// Stable, user-visible reasons for Shadowsocks/VMess settings that the pinned
// core cannot honor (decision 2026-12-02, D58). They live here because the
// importer stores them and the docs/tests pin the literals; the engine's
// per-record quarantine still reports engine_record_rejected, so these reasons
// never claim a dial was attempted.
const (
	// ReasonVMessAlterIDUnsupported: the pinned VMess builder has no alterId
	// field. Importing a non-zero aid would change authentication silently.
	ReasonVMessAlterIDUnsupported = "vmess_alter_id_unsupported"
	// ReasonVMessSecurityUnsupported: the VMess cipher is outside the three
	// values the pinned builder honors. `none` in particular must not become
	// AUTO by the builder's default branch.
	ReasonVMessSecurityUnsupported = "vmess_security_unsupported"
	// ReasonShadowsocksMethodUnsupported: the cipher method is not accepted by
	// the pinned Shadowsocks builder (AEAD or SS2022).
	ReasonShadowsocksMethodUnsupported = "shadowsocks_method_unsupported"
	// ReasonShadowsocksPluginUnsupported: the link asks for an SS plugin, but
	// RouteLatch ships no plugin runtime and must not import an undialable node.
	ReasonShadowsocksPluginUnsupported = "shadowsocks_plugin_unsupported"
	// ReasonShadowsocksKeyInvalid: an SS2022 password/key does not decode to
	// the exact key length the pinned core requires. The core checks this while
	// constructing the outbound handler, after the config-load gate, so import
	// and the engine must reject it first or one record can abort Start.
	ReasonShadowsocksKeyInvalid = "shadowsocks_key_invalid"
)

// CanonicalShadowsocksMethod maps the spellings the pinned Shadowsocks builder
// accepts to one canonical method name, so aliases share one record identity.
// It reports false for every other method instead of guessing a cipher.
func CanonicalShadowsocksMethod(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "aes-128-gcm", "aead_aes_128_gcm":
		return "aes-128-gcm", true
	case "aes-256-gcm", "aead_aes_256_gcm":
		return "aes-256-gcm", true
	case "chacha20-poly1305", "chacha20-ietf-poly1305", "aead_chacha20_poly1305":
		return "chacha20-poly1305", true
	case "xchacha20-poly1305", "xchacha20-ietf-poly1305", "aead_xchacha20_poly1305":
		return "xchacha20-poly1305", true
	case "2022-blake3-aes-128-gcm":
		return "2022-blake3-aes-128-gcm", true
	case "2022-blake3-aes-256-gcm":
		return "2022-blake3-aes-256-gcm", true
	case "2022-blake3-chacha20-poly1305":
		return "2022-blake3-chacha20-poly1305", true
	default:
		return strings.ToLower(strings.TrimSpace(raw)), false
	}
}

// CanonicalVMessSecurity maps a VMess account cipher to the value the pinned
// core honors. An omitted value is the core's "auto" default. Everything else,
// including "none"/"zero"/"plaintext", is refused: the pinned builder silently
// falls back to AUTO, which would change the selected authentication cipher.
func CanonicalVMessSecurity(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto":
		return "auto", true
	case "aes-128-gcm":
		return "aes-128-gcm", true
	case "chacha20-poly1305":
		return "chacha20-poly1305", true
	default:
		return strings.ToLower(strings.TrimSpace(raw)), false
	}
}

// ValidShadowsocksKey mirrors the pinned core's SS2022 key check. Classic AEAD
// methods have no key-shape gate here, so they return true. SS2022 requires
// every ":"-separated key to decode (standard base64, or raw bytes on decode
// failure) to exactly the method's key length; chacha20-poly1305 accepts only
// one key. The core performs this at handler construction, so import and the
// engine must perform it before a record can look dialable (D58, R32).
func ValidShadowsocksKey(method, password string) bool {
	canonical, ok := CanonicalShadowsocksMethod(method)
	if !ok {
		return false
	}
	keyLength := 0
	switch canonical {
	case "2022-blake3-aes-128-gcm":
		keyLength = 16
	case "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
		keyLength = 32
	default:
		return true
	}
	parts := strings.Split(password, ":")
	if canonical == "2022-blake3-chacha20-poly1305" && len(parts) > 1 {
		return false
	}
	for _, part := range parts {
		raw, err := base64.StdEncoding.DecodeString(part)
		if err != nil {
			raw = []byte(part)
		}
		if len(raw) != keyLength {
			return false
		}
	}
	return true
}
