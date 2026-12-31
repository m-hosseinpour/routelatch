package diagnostics

import (
	"context"
	"testing"

	"routelatch/internal/contract"
)

func TestHTTPRedirectAllowedReappliesHTTPSMatrix(t *testing.T) {
	ctx := context.Background()
	t.Run("eligible and shape guards", func(t *testing.T) {
		h := newHarness(t)
		target := hostPort(t, "redirect.example.com:443")
		if !h.m.HTTPRedirectAllowed(ctx, target) {
			t.Fatal("an unapproved direct ClassOther hostname should be an eligible redirect target")
		}
		if h.m.HTTPRedirectAllowed(ctx, hostPort(t, "redirect.example.com:8443")) {
			t.Fatal("a non-443 redirect target must be refused")
		}
		if h.m.HTTPRedirectAllowed(ctx, hostPort(t, "192.0.2.5:443")) {
			t.Fatal("an IP-literal redirect target must be refused")
		}
		h.m.opts.IsPoolEndpoint = func(dst contract.Destination) bool { return dst.Host == "pool.example.com" }
		if h.m.HTTPRedirectAllowed(ctx, hostPort(t, "pool.example.com:443")) {
			t.Fatal("a pool endpoint redirect target must be refused")
		}
		h.m.opts.IsPermanentlyRejected = func(dst contract.Destination) bool { return dst.Host == "rejected.example.com" }
		if h.m.HTTPRedirectAllowed(ctx, hostPort(t, "rejected.example.com:443")) {
			t.Fatal("a permanently rejected redirect target must be refused")
		}
	})
	for _, tc := range []struct {
		name   string
		modify func(h *harness)
	}{
		{"approved", func(h *harness) {
			h.router.dec = contract.Decision{Mode: contract.ModeTargeted, Class: contract.ClassApproved, Route: contract.RouteDirect, PolicyVersion: 1}
		}},
		{"bypass", func(h *harness) {
			h.router.dec = contract.Decision{Mode: contract.ModeTargeted, Class: contract.ClassBypass, Route: contract.RouteDirect, PolicyVersion: 1}
		}},
		{"pool route", func(h *harness) {
			h.router.dec = contract.Decision{Mode: contract.ModeTargeted, Class: contract.ClassOther, Route: contract.RoutePool, PolicyVersion: 1}
		}},
		{"all-proxy", func(h *harness) {
			h.router.dec = contract.Decision{Mode: contract.ModeProxyAll, Class: contract.ClassOther, Route: contract.RoutePool, PolicyVersion: 1}
			*h.mode = contract.ModeProxyAll
		}},
		{"all-direct", func(h *harness) {
			h.router.dec = contract.Decision{Mode: contract.ModeDirectAll, Class: contract.ClassOther, Route: contract.RouteDirect, PolicyVersion: 1}
			*h.mode = contract.ModeDirectAll
		}},
		{"stopped", func(h *harness) {
			*h.mode = contract.ModeStopped
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			tc.modify(h)
			if h.m.HTTPRedirectAllowed(ctx, hostPort(t, "redirect.example.com:443")) {
				t.Fatalf("%s redirect target must be refused", tc.name)
			}
		})
	}
}
