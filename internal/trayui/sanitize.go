package trayui

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

const (
	// LabelLimit is the documented item-label bound (80 runes). HeaderLimit is
	// the header/notification bound (120 runes); both end a truncated string
	// with an ellipsis (docs/contracts.md §7.3).
	LabelLimit  = 80
	HeaderLimit = 120
)

// SanitizeLabel makes one untrusted dynamic string safe for a menu item. It
// reuses control.SanitizeTerminal, which strips ESC/OSC sequences, C0/C1
// controls and bidi/isolate controls, collapses whitespace and caps the result
// at contract.MaxNodeNameRunes, then applies the smaller 80-rune item bound.
func SanitizeLabel(s string) string {
	return sanitizeLimit(s, LabelLimit)
}

// SanitizeHeader is the same rule with the 120-rune header/notification bound.
func SanitizeHeader(s string) string {
	return sanitizeLimit(s, HeaderLimit)
}

func sanitizeLimit(s string, limit int) string {
	if s == "" {
		return ""
	}
	over := utf8.RuneCountInString(s) > limit
	clean := control.SanitizeTerminal(s)
	r := []rune(clean)
	if len(r) > limit || (over && len(r) == limit) {
		if limit <= 1 {
			return string(r[:limit])
		}
		return string(r[:limit-1]) + "…"
	}
	return string(r)
}

// updateInstallCompletion appends the service notice to an install result
// without letting the header bound cut off the actionable clause. A managed
// install that the running engine will not use gets a short action-specific
// suffix; any other long notice keeps both ends.
func updateInstallCompletion(message, notice string) string {
	message = SanitizeHeader(message)
	suffix := ""
	if strings.Contains(notice, "takes precedence") {
		suffix = "managed install unused until the override is removed"
	} else {
		suffix = notice
	}
	full := message + "; " + suffix
	if utf8.RuneCountInString(full) <= HeaderLimit {
		return full
	}
	available := HeaderLimit - utf8.RuneCountInString(message) - 2
	if available < 1 {
		return message
	}
	return message + "; " + middleElide(suffix, available)
}

// manualCommandNotification shows the exact fallback command when it fits the
// header bound. A longer command is elided in the middle so both the
// executable and the runnable `menu` suffix survive; the ellipsis makes the
// truncation explicit instead of silently dropping the tail (docs/contracts.md
// §7.3, §7.4).
func manualCommandNotification(command string) string {
	const prefix = "No terminal found; run manually: "
	command = strings.TrimSpace(command)
	if command == "" {
		return "No supported terminal found"
	}
	available := HeaderLimit - utf8.RuneCountInString(prefix)
	if available < 1 {
		return SanitizeHeader(prefix)
	}
	safe := SanitizeHeader(command)
	if safe == "" {
		return "No supported terminal found"
	}
	if utf8.RuneCountInString(safe) <= available {
		return prefix + safe
	}
	return SanitizeHeader(prefix + middleElide(command, available))
}

// middleElide shortens s to at most limit runes by keeping its beginning and
// end around an ellipsis. The result is still untrusted text and must be
// sanitized by the caller.
func middleElide(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	if limit <= 0 {
		return ""
	}
	keep := limit - 1
	head := (keep + 1) / 2
	tail := keep - head
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

// stableKeyPart turns an id received from the management socket into a safe
// piece of a stable menu key. Contract ids are normally an ASCII id such as
// "r-1a2b" or "x-<hex>", but these strings are still untrusted input: an id
// with a control character, slash or dot must not be able to merge or escape
// keys. Unsafe values become a deterministic hash, so the same id keeps the
// same key across rebuilds.
func stableKeyPart(s string) string {
	if s == "" {
		return "none"
	}
	safe := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		safe = false
		break
	}
	if safe {
		return s
	}
	sum := sha256.Sum256([]byte(s))
	return "h" + hex.EncodeToString(sum[:6])
}

// shortID is the safe, bounded id shown in menu labels and details. It never
// includes the full operand, so a label cannot leak a destination.
func shortID(s string) string {
	key := stableKeyPart(s)
	if len(key) > 10 {
		return key[:10]
	}
	return key
}

// updateErrorPatterns strip the parts of a status.update error that D21 keeps
// out of menu labels: a URL (an explicit scheme or a protocol-relative // form)
// and an IP literal with an optional port. Bare words are kept because a
// release check error can name an actionable artifact such as
// xray-26.12.1-linux-64.zip; a hostname-only pattern would turn that into
// "[host]". The remaining reason text is still untrusted and is sanitized.
var (
	updateURLPattern = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.\-]*:)?//[^\s"'<>]+`)
	updateIPPattern  = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`)
)

// redactUpdateReason turns one status.update error into a bounded reason with
// no URL or IP. It is the only form allowed in a menu label or the
// update-check completion line.
func redactUpdateReason(raw string) string {
	reason := strings.TrimSpace(SanitizeHeader(raw))
	if reason == "" {
		return ""
	}
	reason = updateURLPattern.ReplaceAllString(reason, "[link]")
	reason = updateIPPattern.ReplaceAllString(reason, "[host]")
	return strings.TrimSpace(SanitizeHeader(reason))
}

// redactSourceError turns one `pool sources` error into a bounded reason
// without a URL, an IP literal or an absolute path (D21). The menu only needs
// enough to say whether the source needs attention.
func redactSourceError(raw string) string {
	reason := redactUpdateReason(raw)
	if reason == "" {
		return ""
	}
	reason = sourcePathPattern.ReplaceAllString(reason, "[path]")
	return SanitizeLabel(strings.TrimSpace(reason))
}

var sourcePathPattern = regexp.MustCompile(`(?:\b[A-Za-z]:)?/[^\s"'<>]+`)

// errorKindLabel is the only error text used in a last-action line,
// notification or menu. The raw caller/server message is never rendered: it is
// the one field that could carry a destination or URL (D21).
func errorKindLabel(err error) string {
	if err == nil {
		return ""
	}
	var envErr *EnvelopeError
	if asEnvelopeError(err, &envErr) {
		if envErr.Kind == "" {
			return "internal"
		}
		return sanitizeLimit(string(envErr.Kind), LabelLimit)
	}
	var failure *contract.Failure
	if errors.As(err, &failure) && failure.Kind != "" {
		return sanitizeLimit(string(failure.Kind), LabelLimit)
	}
	if isCanceled(err) {
		return "interrupted"
	}
	if isTimeout(err) {
		return "timeout"
	}
	switch {
	case errors.Is(err, ErrBusy):
		return "busy"
	case errors.Is(err, ErrBlocked):
		return "blocked"
	case errors.Is(err, ErrNoLifecycle):
		return "lifecycle unavailable"
	case errors.Is(err, ErrNoTerminal):
		return "no terminal found"
	case errors.Is(err, ErrTerminalUnavailable):
		return "terminal unavailable"
	case errors.Is(err, ErrDialogUnavailable):
		return "dialog unavailable"
	case errors.Is(err, ErrInvalidInput):
		return "invalid input"
	case errors.Is(err, ErrAdminUnavailable):
		return "admin unavailable"
	case errors.Is(err, ErrAdminCanceled):
		return "admin canceled"
	case errors.Is(err, ErrAdminFailed):
		return "admin failed"
	}
	if isUnavailable(err) {
		return "engine unavailable"
	}
	return "internal"
}
