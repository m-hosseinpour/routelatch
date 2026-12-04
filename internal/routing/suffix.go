package routing

import (
	"strings"

	"golang.org/x/net/publicsuffix"
)

// RegistrableDomain returns the registrable domain (eTLD+1) of a hostname:
// the operand a hostname proposal uses when it is accepted as a domain suffix.
// For example, shared.akamai.steamstatic.com becomes steamstatic.com, so one
// suffix rule covers the provider's other hosts instead of only this endpoint.
//
// A host that is itself a Public Suffix List entry has no eTLD+1 and is kept
// unchanged. Private entries such as github.io are valid suffix operands
// (D46); the host is already the narrowest suffix rule that covers it.
func RegistrableDomain(host string) string {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return ""
	}
	domain, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return host
	}
	return domain
}
