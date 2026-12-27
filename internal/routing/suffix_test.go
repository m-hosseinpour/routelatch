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
		// D88: private Public Suffix List entries are provider namespaces, not
		// registry boundaries, so the ICANN-only eTLD+1 is derived.
		{"developers.googleapis.com", "googleapis.com"},
		{"googleapis.com", "googleapis.com"},
		{"user.github.io", "github.io"},
		{"foo.github.io", "github.io"},
		{"raw.githubusercontent.com", "githubusercontent.com"},
		{"s3.amazonaws.com", "amazonaws.com"},
		{"bucket.s3.amazonaws.com", "amazonaws.com"},
		{"a.mid.example", "mid.example"},
		{"github.io", "github.io"},
		{"GitHub.IO.", "github.io"},
		// A host that is itself an ICANN public suffix has no eTLD+1; keeping
		// it unchanged matches the existing rule validation that refuses it.
		{"co.uk", "co.uk"},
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
		"developers.googleapis.com",
		"user.github.io",
		"raw.githubusercontent.com",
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
