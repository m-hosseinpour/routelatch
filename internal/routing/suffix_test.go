package routing

import (
	"testing"

	"routelatch/internal/contract"
)

func TestRegistrableDomain(t *testing.T) {
	for _, tc := range []struct {
		host string
		want string
	}{
		{"shared.akamai.steamstatic.com", "steamstatic.com"},
		{"api.example.com", "example.com"},
		{"example.com", "example.com"},
		{"a.b.example.co.uk", "example.co.uk"},
		{"service.example", "service.example"},
		// A private Public Suffix List entry is one tenant boundary: the
		// registrable domain stays the tenant, not the shared provider suffix.
		{"user.github.io", "user.github.io"},
		{"raw.githubusercontent.com", "raw.githubusercontent.com"},
		// A host that is itself a public suffix has no eTLD+1; the host is the
		// narrowest suffix operand and is valid under D46 for private entries.
		{"github.io", "github.io"},
		{"GitHub.IO.", "github.io"},
		{"", ""},
	} {
		t.Run(tc.host, func(t *testing.T) {
			if got := RegistrableDomain(tc.host); got != tc.want {
				t.Fatalf("RegistrableDomain(%q) = %q, want %q", tc.host, got, tc.want)
			}
		})
	}
}

// TestRegistrableDomainIsAValidSuffixOperand keeps the derived operand inside
// the same rule validation every other suffix rule uses.
func TestRegistrableDomainIsAValidSuffixOperand(t *testing.T) {
	for _, host := range []string{
		"shared.akamai.steamstatic.com",
		"a.b.example.co.uk",
		"user.github.io",
		"github.io",
	} {
		rule, err := NormalizeRuleAs(contract.RuleDomainSuffix, RegistrableDomain(host))
		if err != nil {
			t.Fatalf("suffix operand for %q was refused: %v", host, err)
		}
		rule.ID = "r-derived"
		if got, ok := Match([]contract.Rule{rule}, contract.Destination{Kind: contract.DestDomain, Host: host}); !ok || got.ID != rule.ID {
			t.Fatalf("derived rule for %q does not match its host: %+v, %t", host, got, ok)
		}
	}
}
