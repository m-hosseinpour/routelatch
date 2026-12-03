package platform

import (
	"slices"
	"strings"

	"routelatch/internal/contract"
)

// NoProxyFor returns the fixed local/LAN list plus the bypass entries that
// NO_PROXY can express without widening their scope.
//
// NO_PROXY has no exact-host match: every common client (Go, curl/libproxy)
// treats a hostname entry as a domain suffix. An exact-domain bypass entry is
// therefore deliberately omitted; the router still sends it direct, so the
// proxy path enforces the user's choice without letting a subdomain escape the
// proxy by accident. A domain_suffix entry, an IP literal and a CIDR prefix do
// map to NO_PROXY semantics (clients that reject CIDR simply keep using the
// proxy, which still routes direct).
func NoProxyFor(bypass []contract.Rule) string {
	entries := NoProxyEntries(bypass)
	if len(entries) == 0 {
		return NoProxy
	}
	return NoProxy + "," + strings.Join(entries, ",")
}

// NoProxyEntries returns only the additive entries, sorted and de-duplicated.
// The fixed local/LAN list is not included.
func NoProxyEntries(bypass []contract.Rule) []string {
	base := make(map[string]struct{})
	for _, entry := range strings.Split(NoProxy, ",") {
		base[entry] = struct{}{}
	}
	seen := make(map[string]struct{}, len(bypass))
	additions := make([]string, 0, len(bypass))
	for _, rule := range bypass {
		var entry string
		switch rule.Kind {
		case contract.RuleDomainSuffix:
			entry = rule.Host
		case contract.RuleIP:
			if !rule.Addr.IsValid() {
				continue
			}
			entry = rule.Addr.String()
		case contract.RuleCIDR:
			if !rule.Prefix.IsValid() {
				continue
			}
			entry = rule.Prefix.String()
		default:
			// An exact domain cannot be expressed without also matching its
			// subdomains; the router enforces that entry instead.
			continue
		}
		if entry == "" || strings.ContainsAny(entry, ", \t\r\n'\"\\") {
			continue
		}
		if _, duplicate := base[entry]; duplicate {
			continue
		}
		if _, duplicate := seen[entry]; duplicate {
			continue
		}
		seen[entry] = struct{}{}
		additions = append(additions, entry)
	}
	slices.Sort(additions)
	return additions
}
