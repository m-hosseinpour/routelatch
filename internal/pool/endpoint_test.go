package pool

import (
	"net/netip"
	"testing"

	"routelatch/internal/contract"
)

func TestEndpointMatchesOnlyTheServerAddress(t *testing.T) {
	records := []contract.Record{
		{Server: "pool.example.com", Port: 443, SNI: "camouflage.example", Host: "front.example"},
		{Server: "203.0.113.9", Port: 8443},
		{Server: "2001:db8::9", Port: 443},
		{},
	}
	for _, tc := range []struct {
		name string
		dst  contract.Destination
		want bool
	}{
		{
			name: "hostname ignores case and port",
			dst:  contract.Destination{Kind: contract.DestDomain, Host: "POOL.EXAMPLE.COM", Port: 80},
			want: true,
		},
		{
			name: "hostname must match exactly",
			dst:  contract.Destination{Kind: contract.DestDomain, Host: "cdn.pool.example.com", Port: 443},
			want: false,
		},
		{
			name: "camouflage SNI is not an endpoint",
			dst:  contract.Destination{Kind: contract.DestDomain, Host: "camouflage.example", Port: 443},
			want: false,
		},
		{
			name: "camouflage Host is not an endpoint",
			dst:  contract.Destination{Kind: contract.DestDomain, Host: "front.example", Port: 443},
			want: false,
		},
		{
			name: "IPv4 ignores port",
			dst:  contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("203.0.113.9"), Port: 443},
			want: true,
		},
		{
			name: "IPv4-mapped IPv6 matches",
			dst:  contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("::ffff:203.0.113.9"), Port: 443},
			want: true,
		},
		{
			name: "IPv6 matches",
			dst:  contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("2001:db8::9"), Port: 80},
			want: true,
		},
		{
			name: "another IP does not match",
			dst:  contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("203.0.113.10"), Port: 443},
			want: false,
		},
		{
			name: "CIDR is never an endpoint target",
			dst:  contract.Destination{Kind: contract.DestCIDR, Prefix: netip.MustParsePrefix("203.0.113.0/24")},
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := EndpointMatches(records, tc.dst); got != tc.want {
				t.Fatalf("EndpointMatches(%+v) = %t, want %t", tc.dst, got, tc.want)
			}
		})
	}
}
