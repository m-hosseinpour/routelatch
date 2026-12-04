package pool

import (
	"net/netip"
	"strings"

	"routelatch/internal/contract"
)

// EndpointMatches reports whether dst is exactly one of the imported exits'
// server addresses. Only Record.Server is inspected: SNI, Host and
// VerifyPeerCertByName are camouflage or shared names, not the exit endpoint
// itself, so treating them as pool infrastructure would hide real
// destinations. A hostname comparison is case-insensitive and never resolved;
// an IP matches after unmapping. Ports are ignored because approved rules are
// port-agnostic, so a proposal for any port of that endpoint would create the
// same rule.
func EndpointMatches(records []contract.Record, dst contract.Destination) bool {
	switch dst.Kind {
	case contract.DestDomain:
		for _, rec := range records {
			if rec.Server != "" && strings.EqualFold(rec.Server, dst.Host) {
				return true
			}
		}
	case contract.DestIP:
		addr := dst.Addr.Unmap()
		for _, rec := range records {
			if server, err := netip.ParseAddr(rec.Server); err == nil && server.Unmap() == addr {
				return true
			}
		}
	}
	return false
}

// EndpointCoveredBySuffix reports whether a domain_suffix rule for suffix would
// match any pool exit's hostname server. It never resolves names and ignores IP
// servers because a suffix rule cannot cover an IP literal. suffix must already
// be a normalized hostname operand; the comparison is case-insensitive.
func EndpointCoveredBySuffix(records []contract.Record, suffix string) bool {
	suffix = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(suffix)), ".")
	if suffix == "" {
		return false
	}
	for _, rec := range records {
		server := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rec.Server)), ".")
		if server == "" {
			continue
		}
		if _, err := netip.ParseAddr(server); err == nil {
			continue
		}
		if server == suffix || strings.HasSuffix(server, "."+suffix) {
			return true
		}
	}
	return false
}
