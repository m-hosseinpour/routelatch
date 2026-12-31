package control

import (
	"context"
	"sync/atomic"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/diagnostics"
)

func TestServiceRedirectAllowedWiring(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	var slot atomic.Pointer[diagnostics.Manager]
	allowed := redirectAllowedFromDiagSlot(&slot)
	ctx := context.Background()
	dst := contract.Destination{Kind: contract.DestDomain, Host: "redirect.example.com", Port: 443}
	if allowed(ctx, dst) {
		t.Fatal("a nil diagnostics slot allowed a redirect target")
	}
	diag := diagnostics.New(diagnostics.Options{
		Prober: fixedProber{now: svc.now}, Router: routerView{s: svc}, Store: svc.props,
		Config:                func() contract.DiagnosticsConfig { return svc.Snapshot().Config.Diagnostics },
		ProbeConfig:           func() contract.ProbeConfig { return svc.Snapshot().Config.Probes },
		Mode:                  func() contract.Mode { return svc.Snapshot().State.Mode },
		PolicyVersion:         func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
		IsPoolEndpoint:        svc.poolEndpoint,
		IsPermanentlyRejected: svc.routePermanentlyRejected,
		Clock:                 svc.now,
	})
	t.Cleanup(func() { diag.Close(context.Background()) })
	slot.Store(diag)
	if !allowed(ctx, dst) {
		t.Fatal("an unapproved direct ClassOther redirect target should be allowed")
	}
	if _, err := svc.addRule(ctx, Request{Input: "redirect.example.com"}); err != nil {
		t.Fatal(err)
	}
	if allowed(ctx, dst) {
		t.Fatal("the production redirect callback allowed an approved destination")
	}
	if _, err := svc.setMode(ctx, string(contract.ModeDirectAll)); err != nil {
		t.Fatal(err)
	}
	if allowed(ctx, dst) {
		t.Fatal("the production redirect callback allowed all-direct mode")
	}
}
