package routing

import (
	"strings"

	"golang.org/x/net/publicsuffix"
)

// RegistrableDomain returns the registrable domain (eTLD+1) of a hostname:
// the operand a domain-suffix rule derived from a hostname uses. For example,
// shared.akamai.steamstatic.com becomes steamstatic.com and
// developers.googleapis.com becomes googleapis.com, so one suffix rule covers
// the provider's other hosts instead of only this endpoint.
//
// The derivation deliberately uses only the ICANN section of the Public Suffix
// List (D88). A private-section entry such as googleapis.com or github.io is a
// provider namespace, not a registry boundary, so developers.googleapis.com
// becomes googleapis.com and user.github.io becomes github.io. A host that is
// itself an ICANN public suffix has no eTLD+1 and is kept unchanged.
func RegistrableDomain(host string) string {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return ""
	}
	if _, icann := publicsuffix.PublicSuffix(host); !icann {
		// PublicSuffix returns !icann for a private-section match and for the
		// default "*" rule. Walk toward the right to find the longest suffix
		// that is itself an ICANN public suffix; its parent label is the eTLD+1.
		labels := strings.Split(host, ".")
		for i := 1; i < len(labels); i++ {
			suffix := strings.Join(labels[i:], ".")
			ps, icann := publicsuffix.PublicSuffix(suffix)
			if icann && ps == suffix {
				return strings.Join(labels[i-1:], ".")
			}
		}
	}
	domain, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return host
	}
	return domain
}
