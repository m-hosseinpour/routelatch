package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
)

type fakeProber struct {
	mu          sync.Mutex
	calls       []contract.ProbeRequest
	fn          func(context.Context, contract.ProbeRequest) (contract.ProbeResult, error)
	cancelCalls int
	cleared     []contract.Destination
	clearFn     func(contract.Destination)
	started     chan contract.ProbeRequest
	finished    chan contract.ProbeRequest
}

func (f *fakeProber) ClearDestinationCooldown(dst contract.Destination) {
	f.mu.Lock()
	f.cleared = append(f.cleared, dst)
	fn := f.clearFn
	f.mu.Unlock()
	if fn != nil {
		fn(dst)
	}
}

func (f *fakeProber) clearedDestinations() []contract.Destination {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]contract.Destination(nil), f.cleared...)
}

func newFakeProber() *fakeProber {
	return &fakeProber{
		started:  make(chan contract.ProbeRequest, 64),
		finished: make(chan contract.ProbeRequest, 64),
	}
}

func (f *fakeProber) Enqueue(context.Context, contract.ProbeRequest) error { return nil }

func (f *fakeProber) Run(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	fn := f.fn
	f.mu.Unlock()
	f.started <- req
	var (
		res contract.ProbeResult
		err error
	)
	if fn != nil {
		res, err = fn(ctx, req)
	} else {
		res = contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: time.Now(), Outcome: contract.OutcomeSuccess,
		}
	}
	f.finished <- req
	return res, err
}

func (f *fakeProber) CancelQueued(context.Context) (int, error) {
	f.mu.Lock()
	f.cancelCalls++
	f.mu.Unlock()
	return 0, nil
}

func (f *fakeProber) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeProber) requests() []contract.ProbeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]contract.ProbeRequest(nil), f.calls...)
}

func (f *fakeProber) cancels() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cancelCalls
}

type fakeRouter struct {
	dec contract.Decision
	err error
}

func (r *fakeRouter) Decide(context.Context, contract.Destination) (contract.Decision, error) {
	return r.dec, r.err
}

func (r *fakeRouter) PolicyVersion() contract.PolicyVersion { return r.dec.PolicyVersion }

type fakeStore struct {
	mu       sync.Mutex
	byID     map[contract.ProposalID]contract.Proposal
	upserts  int
	upserted chan contract.Evidence
}

func newFakeStore() *fakeStore {
	return &fakeStore{byID: make(map[contract.ProposalID]contract.Proposal), upserted: make(chan contract.Evidence, 16)}
}

func fakeID(dst contract.Destination) contract.ProposalID {
	if dst.Kind == contract.DestDomain {
		return contract.ProposalID("p-" + dst.Host)
	}
	return contract.ProposalID("p-" + dst.Addr.String())
}

func (s *fakeStore) Upsert(dst contract.Destination, ev contract.Evidence, note string) (contract.Proposal, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upserts++
	id := fakeID(dst)
	p, ok := s.byID[id]
	if !ok {
		p = contract.Proposal{
			ID: id, Destination: dst, Status: contract.ProposalPending,
			CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(contract.ProposalRetention),
		}
	}
	p.Evidence = append(p.Evidence, ev)
	if note != "" {
		p.Note = note
	}
	s.byID[id] = p
	select {
	case s.upserted <- ev:
	default:
	}
	return p, !ok, nil
}

func (s *fakeStore) Pending() []contract.Proposal {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []contract.Proposal
	for _, p := range s.byID {
		if p.Status == contract.ProposalPending {
			out = append(out, p)
		}
	}
	return out
}

func (s *fakeStore) Get(id contract.ProposalID) (contract.Proposal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.byID[id]
	return p, ok
}

func (s *fakeStore) Accept(id contract.ProposalID) (contract.Destination, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.byID[id]
	if !ok {
		return contract.Destination{}, errors.New("proposal not found")
	}
	if p.Status != contract.ProposalPending {
		return contract.Destination{}, errors.New("proposal was already decided")
	}
	p.Status = contract.ProposalAccepted
	s.byID[id] = p
	return p.Destination, nil
}

func (s *fakeStore) Reject(id contract.ProposalID, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.byID[id]
	if !ok {
		return errors.New("proposal not found")
	}
	p.Status = contract.ProposalRejected
	if note != "" {
		p.Note = note
	}
	s.byID[id] = p
	return nil
}

func (s *fakeStore) Recheck(id contract.ProposalID, ev contract.Evidence, note string) (contract.Proposal, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.byID[id]
	if !ok {
		return contract.Proposal{}, false, errors.New("proposal not found")
	}
	p.Evidence = append(p.Evidence, ev)
	if note != "" {
		p.Note = note
	}
	s.byID[id] = p
	return p, true, nil
}

func (s *fakeStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.upserts
}

func (s *fakeStore) all() []contract.Proposal {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]contract.Proposal, 0, len(s.byID))
	for _, p := range s.byID {
		out = append(out, p)
	}
	return out
}

type mutClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *mutClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *mutClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func defaultConfig() *contract.DiagnosticsConfig {
	return &contract.DiagnosticsConfig{Enabled: true, QueueLimit: 32, MaxConcurrent: 1, RetentionDays: 30}
}

func ptrMode(m contract.Mode) *contract.Mode { return &m }

func hostPort(t *testing.T, raw string) contract.Destination {
	t.Helper()
	host, portRaw, err := net.SplitHostPort(raw)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.ParseUint(portRaw, 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return contract.Destination{Kind: contract.DestIP, Addr: ip.Unmap(), Port: uint16(port)}
	}
	return contract.Destination{Kind: contract.DestDomain, Host: strings.ToLower(host), Port: uint16(port)}
}

func failure(kind contract.ErrorKind, dst contract.Destination) *contract.Failure {
	return &contract.Failure{
		Kind: kind, Path: contract.PathDirect, Op: "proxy.connect", Destination: dst,
		Message: "redacted failure",
	}
}

type harness struct {
	m      *Manager
	prober *fakeProber
	store  *fakeStore
	router *fakeRouter
	cfg    *contract.DiagnosticsConfig
	mode   *contract.Mode
	clock  *mutClock
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		prober: newFakeProber(),
		store:  newFakeStore(),
		router: &fakeRouter{dec: contract.Decision{
			Mode: contract.ModeTargeted, Class: contract.ClassOther,
			Route: contract.RouteDirect, PolicyVersion: 1,
		}},
		cfg:   defaultConfig(),
		mode:  ptrMode(contract.ModeTargeted),
		clock: &mutClock{t: time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)},
	}
	h.m = New(Options{
		Prober:        h.prober,
		Router:        h.router,
		Store:         h.store,
		Config:        func() contract.DiagnosticsConfig { return *h.cfg },
		Mode:          func() contract.Mode { return *h.mode },
		Clock:         h.clock.now,
		PolicyVersion: func() contract.PolicyVersion { return 1 },
		RetryWait:     func(context.Context, time.Duration) bool { return true },
	})
	t.Cleanup(func() { h.m.Close(context.Background()) })
	return h
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestEligibilityMatrix(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	dst := hostPort(t, "example.com:443")

	for _, kind := range []contract.ErrorKind{contract.ConnectRefused, contract.Timeout, contract.DNSFailure} {
		ok, reason := h.m.Evaluate(ctx, FailureEvent{Failure: failure(kind, dst)})
		if !ok {
			t.Fatalf("%s should be eligible, refused: %s", kind, reason)
		}
	}

	all := []contract.ErrorKind{
		contract.InvalidDestination, contract.Unsupported, contract.PolicyDenied,
		contract.Stopped, contract.PoolUnavailable, contract.ExitUnreachable,
		contract.HandshakeRejected, contract.DestinationRefused,
		contract.DestinationUnconfirmed, contract.Timeout, contract.Canceled,
		contract.ConnectRefused, contract.DNSFailure, contract.TLSFailure,
		contract.SourceFetch, contract.ImportInvalid, contract.StateCorrupt,
		contract.StateLocked, contract.PeerRejected, contract.Internal,
	}
	eligible := map[contract.ErrorKind]bool{
		contract.ConnectRefused: true, contract.Timeout: true, contract.DNSFailure: true,
	}
	for _, kind := range all {
		if eligible[kind] {
			continue
		}
		ok, reason := h.m.Evaluate(ctx, FailureEvent{Failure: failure(kind, dst)})
		if ok || reason == "" {
			t.Fatalf("%s must be refused with a reason, got ok=%v reason=%q", kind, ok, reason)
		}
	}

	if ok, _ := h.m.Evaluate(ctx, FailureEvent{Failure: &contract.Failure{
		Kind: contract.ConnectRefused, Path: contract.PathPool, Destination: dst,
	}}); ok {
		t.Fatal("pool-path failure became eligible")
	}
	for name, ev := range map[string]FailureEvent{
		"http":      {Failure: failure(contract.ConnectRefused, dst), HTTPStatus: 403},
		"captcha":   {Failure: failure(contract.ConnectRefused, dst), Challenge: true},
		"ratelimit": {Failure: failure(contract.ConnectRefused, dst), RateLimited: true},
		"eof":       {Failure: failure(contract.ConnectRefused, dst), CleanEOF: true},
	} {
		if ok, _ := h.m.Evaluate(ctx, ev); ok {
			t.Fatalf("%s observation became eligible", name)
		}
	}

	*h.mode = contract.ModeStopped
	if ok, _ := h.m.Evaluate(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); ok {
		t.Fatal("stopped mode became eligible")
	}
	*h.mode = contract.ModeDirectAll
	if ok, _ := h.m.Evaluate(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); ok {
		t.Fatal("all-direct automatic diagnosis became eligible")
	}
	*h.mode = contract.ModeProxyAll
	if ok, _ := h.m.Evaluate(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); ok {
		t.Fatal("all-proxy candidate became eligible")
	}

	*h.mode = contract.ModeTargeted
	h.router.dec.Route = contract.RoutePool
	if ok, _ := h.m.Evaluate(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); ok {
		t.Fatal("pool-routed destination became a direct candidate")
	}
	h.router.dec.Route = contract.RouteDirect
	h.router.dec.Class = contract.ClassApproved
	if ok, _ := h.m.Evaluate(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); ok {
		t.Fatal("already-approved destination became a candidate")
	}
	h.router.dec.Class = contract.ClassOther
	if ok, _ := h.m.Evaluate(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, contract.Destination{Kind: contract.DestCIDR})}); ok {
		t.Fatal("CIDR target became eligible")
	}
	if ok, _ := h.m.Evaluate(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, contract.Destination{Kind: contract.DestDomain, Host: "example.com"})}); ok {
		t.Fatal("port-less target became eligible")
	}
}

func TestPoolEndpointIsNeverEligible(t *testing.T) {
	h := newHarness(t)
	h.m.opts.IsPoolEndpoint = func(dst contract.Destination) bool {
		return dst.Kind == contract.DestDomain && dst.Host == "pool.example.com"
	}
	ctx := context.Background()
	poolDst := hostPort(t, "pool.example.com:443")

	if ok, reason := h.m.Evaluate(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, poolDst)}); ok || reason != ReasonPoolEndpoint {
		t.Fatalf("pool endpoint evaluate = %t %q, want false %q", ok, reason, ReasonPoolEndpoint)
	}

	res, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, poolDst)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted || res.Reason != ReasonPoolEndpoint {
		t.Fatalf("pool endpoint submit = %#v, want a refused candidate", res)
	}
	if got := h.prober.callCount(); got != 0 {
		t.Fatalf("pool endpoint candidate started %d probes", got)
	}

	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		res := contract.ProbeResult{
			Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(),
			Outcome: contract.OutcomeSuccess,
		}
		if req.Kind == contract.ProbeDirectTLS {
			res.Outcome = contract.OutcomeTimeout
			res.Failure = contract.Timeout
			res.Eligible = true
		}
		return res, nil
	}
	diag, err := h.m.Diagnose(ctx, poolDst)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Eligible || diag.Reason != ReasonPoolEndpoint || diag.ProposalID != "" {
		t.Fatalf("pool endpoint diagnose = %#v, want ineligible with %q", diag, ReasonPoolEndpoint)
	}
	if len(diag.Attempts) != 2 {
		t.Fatalf("manual diagnose attempts = %#v, want the bounded probe result kept", diag.Attempts)
	}
	if got := h.store.count(); got != 0 {
		t.Fatalf("pool endpoint recorded %d proposals", got)
	}

	other := hostPort(t, "ordinary.example.com:443")
	diag, err = h.m.Diagnose(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	if !diag.Eligible || diag.Reason != "" || diag.ProposalID == "" {
		t.Fatalf("ordinary destination diagnose = %#v, want a proposal", diag)
	}
	if got := h.store.count(); got != 1 {
		t.Fatalf("ordinary destination proposals = %d, want 1", got)
	}
}

func TestAutomaticIPLiteralIsRefusedButManualStillWorks(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		return contract.ProbeResult{
			Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(),
			Outcome: contract.OutcomeRefused, Failure: contract.ConnectRefused, Eligible: true,
		}, nil
	}

	if ok, reason := h.m.Evaluate(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, hostPort(t, "auto.example.com:443"))}); !ok {
		t.Fatalf("automatic domain candidate refused: %s", reason)
	}

	for _, raw := range []string{"203.0.113.7:443", "[2001:db8::7]:5228"} {
		dst := hostPort(t, raw)
		if dst.Kind != contract.DestIP {
			t.Fatalf("fixture %q did not normalize to an IP literal: %+v", raw, dst)
		}
		ok, reason := h.m.Evaluate(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, dst)})
		if ok || reason != ReasonIPLiteral {
			t.Fatalf("automatic IP candidate %s = %t %q, want false %q", raw, ok, reason, ReasonIPLiteral)
		}
		res, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, dst)})
		if err != nil {
			t.Fatal(err)
		}
		if res.Accepted || res.Reason != ReasonIPLiteral {
			t.Fatalf("automatic IP submit %s = %#v, want refused with %q", raw, res, ReasonIPLiteral)
		}
	}
	if got := h.prober.callCount(); got != 0 {
		t.Fatalf("automatic IP-literal candidates started %d probes", got)
	}
	if got := h.store.count(); got != 0 {
		t.Fatalf("automatic IP-literal candidates recorded %d proposals", got)
	}

	poolIP := hostPort(t, "[2001:db8::9]:443")
	h.m.opts.IsPoolEndpoint = func(dst contract.Destination) bool { return dst == poolIP }
	if ok, reason := h.m.Evaluate(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, poolIP)}); ok || reason != ReasonPoolEndpoint {
		t.Fatalf("pool endpoint IP evaluate = %t %q, want false %q", ok, reason, ReasonPoolEndpoint)
	}

	manualDst := hostPort(t, "[2001:db8::8]:443")
	diag, err := h.m.Diagnose(ctx, manualDst)
	if err != nil {
		t.Fatal(err)
	}
	if !diag.Eligible || diag.ProposalID == "" || h.store.count() != 1 {
		t.Fatalf("manual IP diagnose = %#v store=%d, want an eligible proposal", diag, h.store.count())
	}
	if got := h.prober.callCount(); got != 1 {
		t.Fatalf("manual IP diagnose ran %d probes, want 1 TCP probe", got)
	}

	reDst := hostPort(t, "203.0.113.10:443")
	reID := fakeID(reDst)
	h.store.byID[reID] = contract.Proposal{
		ID: reID, Destination: reDst, Status: contract.ProposalPending,
		CreatedAt: h.clock.now(), ExpiresAt: h.clock.now().Add(contract.ProposalRetention),
	}
	recheck, err := h.m.Recheck(ctx, reID)
	if err != nil {
		t.Fatal(err)
	}
	if !recheck.Eligible || !recheck.EvidenceAdded {
		t.Fatalf("manual IP recheck = %#v, want fresh evidence", recheck)
	}
}

func TestPoolEndpointImportedDuringProbeStillProducesNoProposal(t *testing.T) {
	h := newHarness(t)
	var endpoint atomic.Bool
	h.m.opts.IsPoolEndpoint = func(contract.Destination) bool { return endpoint.Load() }
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		// The worker has already passed its pre-probe eligibility check; the
		// import lands while the probe is running.
		endpoint.Store(true)
		return contract.ProbeResult{
			Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(),
			Outcome: contract.OutcomeRefused, Failure: contract.ConnectRefused, Eligible: true,
		}, nil
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.ConnectRefused, hostPort(t, "late.example.com:443"))}); err != nil {
		t.Fatal(err)
	}
	<-h.prober.finished
	waitFor(t, "idle", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0
	})
	if got := h.store.count(); got != 0 {
		t.Fatalf("a pool endpoint imported during the probe produced %d proposals", got)
	}
}

func TestSubmitProbeFailureCreatesProposalWithoutRequestMaterial(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "example.com:443")
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		return contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: time.Now(), Outcome: contract.OutcomeRefused,
			Failure: contract.ConnectRefused, Eligible: true,
		}, nil
	}
	f := failure(contract.ConnectRefused, dst)
	f.Message = "GET https://user:pass@example.com/private?token=SECRET Cookie: sid=SECRET body=SECRET"

	res, err := h.m.Submit(context.Background(), FailureEvent{Failure: f})
	if err != nil || !res.Accepted {
		t.Fatalf("submit = %#v err=%v", res, err)
	}
	waitFor(t, "proposal", func() bool { return h.store.count() == 1 })

	proposals := h.store.all()
	if len(proposals) != 1 || len(proposals[0].Evidence) != 1 {
		t.Fatalf("proposals = %#v", proposals)
	}
	ev := proposals[0].Evidence[0]
	if ev.Address != "example.com:443" || ev.ProbeKind != contract.ProbeDirectTCP ||
		ev.Kind != contract.EvidenceDirectRefused {
		t.Fatalf("evidence = %#v", ev)
	}
	requests := h.prober.requests()
	if len(requests) != 1 || requests[0].Kind != contract.ProbeDirectTCP {
		t.Fatalf("probe requests = %#v", requests)
	}
	raw, err := json.Marshal(h.store.all())
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"SECRET", "Cookie", "user:pass", "?token", "/private"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("serialized evidence contains %q: %s", forbidden, raw)
		}
	}
}

func TestProbeThatOnlyProvedTCPCreatesNoProposal(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "example.com:80")
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); err != nil {
		t.Fatal(err)
	}
	<-h.prober.finished
	waitFor(t, "idle", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0
	})
	if got := h.store.count(); got != 0 {
		t.Fatalf("TCP-only success produced %d proposals", got)
	}
}

func TestIPEvidenceIsTCPStageOnly(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "192.0.2.10:80")
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		return contract.ProbeResult{
			Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(),
			Outcome: contract.OutcomeRefused, Failure: contract.ConnectRefused, Eligible: true,
		}, nil
	}
	diag, err := h.m.Diagnose(context.Background(), dst)
	if err != nil {
		t.Fatal(err)
	}
	if !diag.Eligible || diag.ProposalID == "" {
		t.Fatalf("manual IP diagnose = %#v, want an eligible proposal", diag)
	}
	p := h.store.all()[0]
	if p.Evidence[0].ProbeKind != contract.ProbeDirectTCP || !strings.Contains(p.Note, "TCP stage only") {
		t.Fatalf("IP evidence is not labelled as TCP-only: %#v note=%q", p.Evidence[0], p.Note)
	}
	if len(h.prober.requests()) != 1 {
		t.Fatalf("IP destination received a TLS probe: %#v", h.prober.requests())
	}
}

func TestHostnameTLSStageUsesVerificationAndKeepsStage(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "example.com:443")
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		res := contract.ProbeResult{
			Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(),
			Outcome: contract.OutcomeSuccess,
		}
		if req.Kind == contract.ProbeDirectTLS {
			res.Outcome = contract.OutcomeTimeout
			res.Failure = contract.Timeout
			res.Eligible = true
		}
		return res, nil
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "proposal", func() bool { return h.store.count() == 1 })
	reqs := h.prober.requests()
	if len(reqs) != 2 || reqs[0].Kind != contract.ProbeDirectTCP || reqs[1].Kind != contract.ProbeDirectTLS {
		t.Fatalf("probe plan = %#v", reqs)
	}
	p := h.store.all()[0]
	if p.Evidence[0].ProbeKind != contract.ProbeDirectTLS || !strings.Contains(p.Note, "full certificate verification") {
		t.Fatalf("TLS evidence is not labelled: %#v note=%q", p.Evidence[0], p.Note)
	}
}

func TestInvalidTLSProducesNoProposal(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "example.com:443")
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		res := contract.ProbeResult{Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(), Outcome: contract.OutcomeSuccess}
		if req.Kind == contract.ProbeDirectTLS {
			res.Outcome = contract.OutcomeTLSFailure
			res.Failure = contract.TLSFailure
			res.Eligible = false
		}
		return res, nil
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); err != nil {
		t.Fatal(err)
	}
	<-h.prober.finished
	<-h.prober.finished
	waitFor(t, "idle", func() bool { s := h.m.Stats(); return s.Queued == 0 && s.InFlight == 0 })
	if got := h.store.count(); got != 0 {
		t.Fatalf("TLS verification failure produced %d proposals", got)
	}
}

func TestDisableCancelsQueueAndInFlight(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	defer close(release)
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		select {
		case <-ctx.Done():
			return contract.ProbeResult{}, ctx.Err()
		case <-release:
			return contract.ProbeResult{Kind: req.Kind, Destination: req.Destination, Outcome: contract.OutcomeSuccess}, nil
		}
	}
	ctx := context.Background()
	for _, host := range []string{"a.example:80", "b.example:80", "c.example:80"} {
		if _, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, hostPort(t, host))}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "in-flight probe", func() bool { return h.m.Stats().InFlight == 1 })
	waitFor(t, "queued probes", func() bool { return h.m.Stats().Queued == 2 })

	queued, inflight := h.m.Disable(ctx)
	if queued != 2 || inflight != 1 {
		t.Fatalf("disable canceled queued=%d inflight=%d, want 2/1", queued, inflight)
	}
	if s := h.m.Stats(); s.Queued != 0 || s.InFlight != 0 {
		t.Fatalf("stats after disable = %#v", s)
	}
	if h.prober.cancels() == 0 {
		t.Fatal("Prober.CancelQueued was not called")
	}
	if res, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, hostPort(t, "d.example:80"))}); err != nil || res.Accepted || res.Reason != ReasonDisabled {
		t.Fatalf("submit while disabled = %#v err=%v", res, err)
	}
}

func TestQueueCapDropsOldestDiagnostic(t *testing.T) {
	h := newHarness(t)
	h.cfg.QueueLimit = 2
	release := make(chan struct{})
	defer close(release)
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		select {
		case <-ctx.Done():
			return contract.ProbeResult{}, ctx.Err()
		case <-release:
			return contract.ProbeResult{Kind: req.Kind, Destination: req.Destination, Outcome: contract.OutcomeSuccess}, nil
		}
	}
	ctx := context.Background()
	if _, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, hostPort(t, "a.example:80"))}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "in-flight", func() bool { return h.m.Stats().InFlight == 1 })
	for _, host := range []string{"b.example:80", "c.example:80"} {
		res, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, hostPort(t, host))})
		if err != nil || !res.Accepted || res.DroppedOldest {
			t.Fatalf("submit %s = %#v err=%v", host, res, err)
		}
	}
	res, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, hostPort(t, "d.example:80"))})
	if err != nil || !res.Accepted || !res.DroppedOldest {
		t.Fatalf("overflow submit = %#v err=%v", res, err)
	}
	if s := h.m.Stats(); s.Queued != 2 || s.InFlight != 1 {
		t.Fatalf("queue cap not enforced: %#v", s)
	}
	if got := h.prober.callCount(); got != 1 {
		t.Fatalf("probe calls = %d, want 1 (only the in-flight job)", got)
	}
}

func TestCooldownCap(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "example.com:80")
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		return contract.ProbeResult{
			Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(),
			Outcome: contract.OutcomeRefused, Failure: contract.ConnectRefused, Eligible: true,
		}, nil
	}
	ctx := context.Background()
	if _, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "proposal", func() bool { return h.store.count() == 1 })
	res, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, dst)})
	if err != nil || res.Accepted || res.Reason != ReasonCooldown {
		t.Fatalf("second submit = %#v err=%v", res, err)
	}
	h.clock.advance(contract.ProbeCooldownBase + time.Second)
	res, err = h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, dst)})
	if err != nil || !res.Accepted {
		t.Fatalf("submit after cooldown = %#v err=%v", res, err)
	}
}

func TestAllProxyCreatesNoComparisonProbe(t *testing.T) {
	h := newHarness(t)
	*h.mode = contract.ModeProxyAll
	h.router.dec = contract.Decision{
		Mode: contract.ModeProxyAll, Class: contract.ClassOther,
		Route: contract.RoutePool, PolicyVersion: 1,
	}
	res, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.ConnectRefused, hostPort(t, "example.com:443"))})
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted || res.Reason != ReasonAllProxy {
		t.Fatalf("all-proxy submit = %#v", res)
	}
	if got := h.prober.callCount(); got != 0 {
		t.Fatalf("all-proxy started %d probes", got)
	}
}

func TestDisabledDiagnosticsCreatesNoCandidate(t *testing.T) {
	h := newHarness(t)
	h.cfg.Enabled = false
	res, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.ConnectRefused, hostPort(t, "example.com:80"))})
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted || res.Reason != ReasonDisabled {
		t.Fatalf("disabled submit = %#v", res)
	}
	if got := h.prober.callCount(); got != 0 {
		t.Fatalf("disabled diagnostics started %d probes", got)
	}
}

func TestManualDiagnoseIsBoundedAndIndependentOfDisable(t *testing.T) {
	h := newHarness(t)
	h.m.Disable(context.Background())
	dst := hostPort(t, "example.com:443")
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		res := contract.ProbeResult{
			Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(),
			Outcome: contract.OutcomeSuccess,
		}
		if req.Kind == contract.ProbeDirectTLS {
			res.Outcome = contract.OutcomeTimeout
			res.Failure = contract.Timeout
			res.Eligible = true
		}
		return res, nil
	}
	res, err := h.m.Diagnose(context.Background(), dst)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Eligible || res.ProposalID == "" || len(res.Attempts) != 2 {
		t.Fatalf("manual diagnose = %#v", res)
	}
	if !strings.Contains(res.Scope, "one destination") {
		t.Fatalf("scope = %q", res.Scope)
	}
	if got := h.prober.callCount(); got != 2 {
		t.Fatalf("manual diagnose ran %d probes, want at most 2", got)
	}
	if _, err := h.m.Diagnose(context.Background(), dst); !errors.Is(err, ErrCooldown) {
		t.Fatalf("second manual diagnose error = %v, want ErrCooldown", err)
	}
	if got := h.prober.callCount(); got != 2 {
		t.Fatalf("cooldown did not bound manual diagnose: %d probes", got)
	}
}

func TestManualDiagnoseOnlyInTargetedMode(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "example.com:80")

	// Targeted is allowed with or without TUN: this layer never consults TUN,
	// so the same targeted mode must pass in both host states.
	if _, err := h.m.Diagnose(context.Background(), dst); err != nil {
		t.Fatalf("manual diagnose in targeted: %v", err)
	}

	for _, mode := range []contract.Mode{contract.ModeDirectAll, contract.ModeProxyAll} {
		*h.mode = mode
		_, err := h.m.Diagnose(context.Background(), dst)
		var f *contract.Failure
		if !errors.As(err, &f) || f.Kind != contract.PolicyDenied {
			t.Fatalf("diagnose in %s error = %v, want policy_denied", mode, err)
		}
	}

	// A denied diagnosis must not probe, store evidence or create a proposal.
	callsBefore := h.prober.callCount()
	proposalsBefore := len(h.store.all())
	*h.mode = contract.ModeProxyAll
	if _, err := h.m.Diagnose(context.Background(), hostPort(t, "other.example.com:443")); err == nil {
		t.Fatal("diagnose in all-proxy was accepted")
	}
	if h.prober.callCount() != callsBefore || len(h.store.all()) != proposalsBefore {
		t.Fatalf("a denied diagnosis ran %d probes and stored %d proposals",
			h.prober.callCount()-callsBefore, len(h.store.all())-proposalsBefore)
	}

	*h.mode = contract.ModeStopped
	_, err := h.m.Diagnose(context.Background(), dst)
	var f *contract.Failure
	if !errors.As(err, &f) || f.Kind != contract.Stopped {
		t.Fatalf("stopped diagnose error = %v, want stopped", err)
	}
}

func TestRecheckOnlyInTargetedMode(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "example.com:80")
	id := fakeID(dst)
	h.store.byID[id] = contract.Proposal{
		ID: id, Destination: dst, Status: contract.ProposalPending,
		CreatedAt: h.clock.now(), ExpiresAt: h.clock.now().Add(contract.ProposalRetention),
	}

	for _, mode := range []contract.Mode{contract.ModeDirectAll, contract.ModeProxyAll} {
		*h.mode = mode
		_, err := h.m.Recheck(context.Background(), id)
		var f *contract.Failure
		if !errors.As(err, &f) || f.Kind != contract.PolicyDenied {
			t.Fatalf("recheck in %s error = %v, want policy_denied", mode, err)
		}
	}
	if h.prober.callCount() != 0 {
		t.Fatalf("a denied recheck ran %d probes", h.prober.callCount())
	}

	// Targeted remains allowed and appends evidence.
	*h.mode = contract.ModeTargeted
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		return contract.ProbeResult{
			Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(),
			Outcome: contract.OutcomeRefused, Failure: contract.ConnectRefused, Eligible: true,
		}, nil
	}
	if _, err := h.m.Recheck(context.Background(), id); err != nil {
		t.Fatalf("recheck in targeted: %v", err)
	}
}

func TestManualTLSStallProducesProposal(t *testing.T) {
	h := newHarness(t)
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		res := contract.ProbeResult{
			Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(),
			Outcome: contract.OutcomeSuccess,
		}
		if req.Kind == contract.ProbeDirectTLS {
			res.Outcome = contract.OutcomeTimeout
			res.Failure = contract.Timeout
			res.Eligible = true
		}
		return res, nil
	}
	res, err := h.m.Diagnose(context.Background(), hostPort(t, "example.com:443"))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Eligible || res.ProposalID == "" || h.store.count() != 1 {
		t.Fatalf("TLS stall did not produce a proposal: %#v", res)
	}
	p := h.store.all()[0]
	if p.Evidence[0].ProbeKind != contract.ProbeDirectTLS || !strings.Contains(p.Note, "did not complete within the probe deadline") {
		t.Fatalf("TLS stall evidence = %#v note=%q", p.Evidence[0], p.Note)
	}
}

func TestManualInvalidTLSProducesNoProposal(t *testing.T) {
	h := newHarness(t)
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		res := contract.ProbeResult{Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(), Outcome: contract.OutcomeSuccess}
		if req.Kind == contract.ProbeDirectTLS {
			res.Outcome = contract.OutcomeTLSFailure
			res.Failure = contract.TLSFailure
		}
		return res, nil
	}
	res, err := h.m.Diagnose(context.Background(), hostPort(t, "example.com:443"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Eligible || res.ProposalID != "" || h.store.count() != 0 {
		t.Fatalf("invalid TLS produced a proposal: %#v", res)
	}
}

func TestRecheckRejectedProposalKeepsRejected(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "example.com:80")
	h.store.byID[fakeID(dst)] = contract.Proposal{
		ID: fakeID(dst), Destination: dst, Status: contract.ProposalRejected,
		CreatedAt: h.clock.now(), ExpiresAt: h.clock.now().Add(contract.ProposalRetention),
	}
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		return contract.ProbeResult{
			Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(),
			Outcome: contract.OutcomeRefused, Failure: contract.ConnectRefused, Eligible: true,
		}, nil
	}
	res, err := h.m.Recheck(context.Background(), fakeID(dst))
	if err != nil {
		t.Fatal(err)
	}
	if !res.EvidenceAdded || res.Proposal.Status != contract.ProposalRejected {
		t.Fatalf("recheck = %#v", res)
	}
	if len(res.Proposal.Evidence) != 1 {
		t.Fatalf("evidence = %#v", res.Proposal.Evidence)
	}
}

func TestRecheckPoolEndpointStaysIneligibleWithoutEvidence(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "pool.example.com:443")
	h.m.opts.IsPoolEndpoint = func(candidate contract.Destination) bool { return candidate == dst }
	id := fakeID(dst)
	h.store.byID[id] = contract.Proposal{
		ID: id, Destination: dst, Status: contract.ProposalPending,
		CreatedAt: h.clock.now(), ExpiresAt: h.clock.now().Add(contract.ProposalRetention),
	}
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		return contract.ProbeResult{
			Kind: req.Kind, Destination: req.Destination, StartedAt: time.Now(),
			Outcome: contract.OutcomeRefused, Failure: contract.ConnectRefused, Eligible: true,
		}, nil
	}

	res, err := h.m.Recheck(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if res.Eligible || res.EvidenceAdded || res.Reason != ReasonPoolEndpoint {
		t.Fatalf("pool endpoint recheck = %#v, want ineligible with %q and no evidence", res, ReasonPoolEndpoint)
	}
	if got := h.prober.callCount(); got == 0 {
		t.Fatal("pool endpoint recheck skipped the manual probe")
	}
	p, ok := h.store.Get(id)
	if !ok {
		t.Fatal("recheck target disappeared")
	}
	if len(p.Evidence) != 0 {
		t.Fatalf("pool endpoint recheck appended evidence: %#v", p.Evidence)
	}
	if p.Status != contract.ProposalPending {
		t.Fatalf("pool endpoint recheck changed status to %s", p.Status)
	}
}

func TestAcceptReturnsExactChosenDestination(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "api.example.com:8443")
	h.store.byID[fakeID(dst)] = contract.Proposal{
		ID: fakeID(dst), Destination: dst, Status: contract.ProposalPending,
		CreatedAt: h.clock.now(), ExpiresAt: h.clock.now().Add(contract.ProposalRetention),
	}
	got, err := h.m.Accept(fakeID(dst))
	if err != nil {
		t.Fatal(err)
	}
	if got != dst {
		t.Fatalf("accept returned %#v, want %#v", got, dst)
	}
	p, _ := h.store.Get(fakeID(dst))
	if p.Status != contract.ProposalAccepted {
		t.Fatalf("status = %s", p.Status)
	}
	if len(h.store.all()) != 1 {
		t.Fatalf("accept touched other state: %#v", h.store.all())
	}
}

func TestStatsReportsDisabled(t *testing.T) {
	h := newHarness(t)
	h.m.Disable(context.Background())
	if s := h.m.Stats(); !s.Disabled {
		t.Fatalf("stats = %#v", s)
	}
	h.m.Enable()
	if s := h.m.Stats(); s.Disabled {
		t.Fatalf("stats after enable = %#v", s)
	}
}

func TestModeChangeDropsQueuedCandidateBeforeProbe(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		select {
		case <-ctx.Done():
			return contract.ProbeResult{}, ctx.Err()
		case <-release:
			return contract.ProbeResult{Kind: req.Kind, Destination: req.Destination, Outcome: contract.OutcomeSuccess}, nil
		}
	}
	ctx := context.Background()
	if _, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, hostPort(t, "a.example:80"))}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "in-flight", func() bool { return h.m.Stats().InFlight == 1 })
	if _, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, hostPort(t, "b.example:80"))}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "queued", func() bool { return h.m.Stats().Queued == 1 })
	*h.mode = contract.ModeProxyAll
	close(release)
	waitFor(t, "idle", func() bool { s := h.m.Stats(); return s.Queued == 0 && s.InFlight == 0 })
	if got := h.prober.callCount(); got != 1 {
		t.Fatalf("queued candidate probed after mode change: %d calls", got)
	}
}

// TestAutomaticRetryReproducesIntermittentTimeout covers D81: an automatic
// failure-triggered job retries the bounded independent probe rounds and stops
// at the first reproduced failure.
func TestAutomaticRetryReproducesIntermittentTimeout(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "slow.example:443")
	var tlsCalls int32
	var waits int
	h.m.opts.RetryWait = func(_ context.Context, d time.Duration) bool {
		if d != contract.DiagnosticProbeRetryDelay {
			t.Errorf("retry delay = %s, want %s", d, contract.DiagnosticProbeRetryDelay)
		}
		waits++
		return true
	}
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		res := contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: time.Now(), Outcome: contract.OutcomeSuccess,
		}
		if req.Kind == contract.ProbeDirectTLS && atomic.AddInt32(&tlsCalls, 1) == 2 {
			res.Outcome = contract.OutcomeTimeout
			res.Failure = contract.Timeout
			res.Eligible = true
		}
		return res, nil
	}
	res, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)})
	if err != nil || !res.Accepted {
		t.Fatalf("submit = %#v err=%v", res, err)
	}
	waitFor(t, "proposal", func() bool { return h.store.count() == 1 })
	waitFor(t, "idle", func() bool { s := h.m.Stats(); return s.Queued == 0 && s.InFlight == 0 })
	if waits != 1 {
		t.Fatalf("retry waits = %d, want 1", waits)
	}
	reqs := h.prober.requests()
	if len(reqs) != 4 {
		t.Fatalf("probe calls = %d, want 2 rounds x TCP+TLS", len(reqs))
	}
	for _, req := range reqs {
		if req.Trigger != contract.TriggerFailure {
			t.Fatalf("automatic probe trigger = %s, want failure", req.Trigger)
		}
	}
	p := h.store.all()[0]
	if len(p.Evidence) != 1 || p.Evidence[0].Kind != contract.EvidenceDirectTimeout ||
		p.Evidence[0].ProbeKind != contract.ProbeDirectTLS {
		t.Fatalf("evidence = %#v, want reproduced direct TLS timeout", p.Evidence)
	}
}

// TestRepeatedObservedTimeoutsCreateObservedProposal covers D81 when the
// bounded probe retries succeed: two coalesced timeout observations within the
// window become observation evidence, not fabricated probe evidence.
func TestRepeatedObservedTimeoutsCreateObservedProposal(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "slow.example:443")
	var waits int
	h.m.opts.RetryWait = func(context.Context, time.Duration) bool { waits++; return true }

	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "clean probe rounds", func() bool {
		return h.prober.callCount() == 6 && h.m.Stats().Queued == 0 && h.m.Stats().InFlight == 0
	})
	if waits != 2 {
		t.Fatalf("retry waits = %d, want 2 for one 3-round job", waits)
	}
	if h.store.count() != 0 {
		t.Fatalf("first observation produced %d proposals", h.store.count())
	}

	h.clock.advance(contract.ObservedFailureCoalesce + time.Second)
	res, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted || res.Reason != ReasonCooldown {
		t.Fatalf("second submit = %#v, want cooldown refusal after observation", res)
	}
	if h.prober.callCount() != 6 {
		t.Fatalf("second observation ran %d probes, want no new probe inside cooldown", h.prober.callCount())
	}
	if h.store.count() != 1 {
		t.Fatalf("observed timeout proposals = %d, want 1", h.store.count())
	}
	p := h.store.all()[0]
	if len(p.Evidence) != 1 {
		t.Fatalf("evidence = %#v", p.Evidence)
	}
	ev := p.Evidence[0]
	if ev.Kind != contract.EvidenceObservedDirectTimeout || ev.ProbeKind != "" ||
		ev.Outcome != contract.OutcomeTimeout || ev.Address != "slow.example:443" {
		t.Fatalf("observed evidence = %#v", ev)
	}
	if !strings.Contains(p.Note, "repeated observed direct timeout") ||
		!strings.Contains(p.Note, "did not reproduce") {
		t.Fatalf("observed note = %q", p.Note)
	}
	raw, err := json.Marshal(h.store.all())
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"http", "token", "Cookie", "secret", "?q=", "/path"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("serialized observed evidence contains %q: %s", forbidden, raw)
		}
	}
}

func TestObservedTimeoutCoalescesBurstsWithinWindow(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "burst.example:443")
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first clean job", func() bool {
		return h.prober.callCount() == 6 && h.m.Stats().InFlight == 0 && h.m.Stats().Queued == 0
	})
	h.clock.advance(contract.ObservedFailureCoalesce - time.Second)
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	if h.store.count() != 0 {
		t.Fatalf("coalesced trigger created a proposal: %d", h.store.count())
	}
	h.clock.advance(2 * time.Second)
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	if h.store.count() != 1 {
		t.Fatalf("second uncoalesced observation proposals = %d, want 1", h.store.count())
	}
}

func TestObservedTimeoutThresholdDeferredUntilProbeFinishes(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "pending.example:443")
	release := make(chan struct{})
	var started int32
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if atomic.AddInt32(&started, 1) == 1 {
			select {
			case <-ctx.Done():
				return contract.ProbeResult{}, ctx.Err()
			case <-release:
			}
		}
		return contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: time.Now(), Outcome: contract.OutcomeSuccess,
		}, nil
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "in-flight", func() bool { return h.m.Stats().InFlight == 1 })
	h.clock.advance(contract.ObservedFailureCoalesce + time.Second)
	if res, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil || !res.Duplicate {
		t.Fatalf("duplicate submit = %#v err=%v", res, err)
	}
	if h.store.count() != 0 {
		t.Fatalf("observed evidence recorded before probe finished: %d", h.store.count())
	}
	close(release)
	waitFor(t, "observed proposal", func() bool { return h.store.count() == 1 })
	waitFor(t, "idle", func() bool { s := h.m.Stats(); return s.Queued == 0 && s.InFlight == 0 })
	p := h.store.all()[0]
	if len(p.Evidence) != 1 || p.Evidence[0].Kind != contract.EvidenceObservedDirectTimeout {
		t.Fatalf("evidence = %#v, want one observation evidence", p.Evidence)
	}
}

func TestObservedTimeoutWindowExpiresAndDisableClearsState(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "window.example:443")
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first job", func() bool {
		return h.prober.callCount() == 6 && h.m.Stats().InFlight == 0
	})

	h.clock.advance(contract.ObservedFailureWindow + time.Second)
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second job", func() bool {
		return h.prober.callCount() == 12 && h.m.Stats().InFlight == 0
	})
	if h.store.count() != 0 {
		t.Fatalf("expired observation produced %d proposals", h.store.count())
	}
	h.clock.advance(contract.ObservedFailureCoalesce + time.Second)
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	if h.store.count() != 1 {
		t.Fatalf("fresh second observation proposals = %d, want 1", h.store.count())
	}

	// Disable clears a pending ledger entry (not only an already-promoted
	// one): stage one counted observation, then disable, enable and add
	// another. Without the clear the pair would append a second evidence.
	h.clock.advance(contract.ObservedFailureCoalesce + time.Second)
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	key := targetKey(dst)
	h.m.mu.Lock()
	staged := len(h.m.observations[key].stamps)
	h.m.mu.Unlock()
	if staged != 1 || h.store.count() != 1 {
		t.Fatalf("staged observation stamps=%d store=%d, want 1/1", staged, h.store.count())
	}
	h.m.Disable(context.Background())
	h.m.mu.Lock()
	entries := len(h.m.observations)
	h.m.mu.Unlock()
	if entries != 0 {
		t.Fatalf("disable left %d observation entries", entries)
	}
	h.m.Enable()
	h.clock.advance(contract.ObservedFailureCoalesce + time.Second)
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	if h.store.count() != 1 {
		t.Fatalf("post-disable observation appended evidence: %d", h.store.count())
	}
	h.m.mu.Lock()
	stamps := len(h.m.observations[key].stamps)
	h.m.mu.Unlock()
	if stamps != 1 {
		t.Fatalf("post-disable observation stamps = %d, want one fresh stamp", stamps)
	}
}

func TestObservedTimeoutKeepsEligibilityMatrix(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	ipDst := hostPort(t, "192.0.2.20:443")
	for _, ev := range []FailureEvent{
		{Failure: failure(contract.Timeout, ipDst)},
		{Failure: failure(contract.Timeout, hostPort(t, "blocked.example:443")), HTTPStatus: 503},
		{Failure: failure(contract.Timeout, hostPort(t, "challenge.example:443")), Challenge: true},
		{Failure: failure(contract.Timeout, hostPort(t, "limited.example:443")), RateLimited: true},
	} {
		res, err := h.m.Submit(ctx, ev)
		if err != nil || res.Accepted {
			t.Fatalf("ineligible observation accepted: %#v err=%v reason=%q", res, err, res.Reason)
		}
	}
	if h.store.count() != 0 || h.prober.callCount() != 0 {
		t.Fatalf("ineligible observations produced proposals=%d probes=%d", h.store.count(), h.prober.callCount())
	}
}

func TestObservedTimeoutMaxEntriesIsBounded(t *testing.T) {
	h := newHarness(t)
	h.prober.started = make(chan contract.ProbeRequest, 1024)
	h.prober.finished = make(chan contract.ProbeRequest, 1024)
	ctx := context.Background()
	for i := 0; i < contract.ObservedFailureMaxEntries+16; i++ {
		dst := hostPort(t, "bounded-"+strconv.Itoa(i)+".example:443")
		if _, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "idle", func() bool { s := h.m.Stats(); return s.Queued == 0 && s.InFlight == 0 })
	h.m.mu.Lock()
	entries := len(h.m.observations)
	h.m.mu.Unlock()
	if entries > contract.ObservedFailureMaxEntries {
		t.Fatalf("observation entries = %d, want <= %d", entries, contract.ObservedFailureMaxEntries)
	}
}

// TestTLSFailureRoundIsNotCleanForObservedEvidence pins review finding 1: a
// probe plan that ends in an ineligible TLS failure is not a clean probe and
// must not feed observed timeout evidence.
func TestTLSFailureRoundIsNotCleanForObservedEvidence(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "tlsfail.example:443")
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		res := contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: time.Now(), Outcome: contract.OutcomeSuccess,
		}
		if req.Kind == contract.ProbeDirectTLS {
			res.Outcome = contract.OutcomeTLSFailure
			res.Failure = contract.TLSFailure
			res.Eligible = false
		}
		return res, nil
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "probe rounds", func() bool {
		return h.prober.callCount() == 6 && h.m.Stats().Queued == 0 && h.m.Stats().InFlight == 0
	})
	key := targetKey(dst)
	h.m.mu.Lock()
	clean := !h.m.observations[key].cleanAt.IsZero()
	h.m.mu.Unlock()
	if clean {
		t.Fatal("TLS verification failure marked the probe clean")
	}
	h.clock.advance(contract.ObservedFailureCoalesce + time.Second)
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	if h.store.count() != 0 {
		t.Fatalf("TLS failure round produced %d observed proposals", h.store.count())
	}
}

// TestModeChangeDuringRetryWaitStopsFurtherRounds pins review finding 2: a
// mode change during the retry wait must stop the next probe round.
func TestModeChangeDuringRetryWaitStopsFurtherRounds(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "retry-mode.example:443")
	var waits int32
	h.m.opts.RetryWait = func(context.Context, time.Duration) bool {
		atomic.AddInt32(&waits, 1)
		*h.mode = contract.ModeProxyAll
		return true
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() >= 2
	})
	if got := h.prober.callCount(); got != 2 {
		t.Fatalf("probe calls after mode change during retry wait = %d, want first round only (2)", got)
	}
	if got := atomic.LoadInt32(&waits); got != 1 {
		t.Fatalf("retry waits = %d, want 1", got)
	}
	if h.store.count() != 0 {
		t.Fatalf("mode change during retry wait produced %d proposals", h.store.count())
	}
	key := targetKey(dst)
	h.m.mu.Lock()
	_, kept := h.m.observations[key]
	h.m.mu.Unlock()
	if kept {
		t.Fatal("ineligible retry left the observation ledger entry behind")
	}
}

// TestDisableDuringRetryWaitStopsFurtherRounds pins the disable path during
// the retry delay: no second round and no proposal.
func TestDisableDuringRetryWaitStopsFurtherRounds(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "retry-disable.example:443")
	h.m.opts.RetryWait = func(ctx context.Context, _ time.Duration) bool {
		_, _ = h.m.Disable(ctx)
		return false
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() >= 2
	})
	if got := h.prober.callCount(); got != 2 {
		t.Fatalf("probe calls after disable during retry wait = %d, want first round only (2)", got)
	}
	if h.store.count() != 0 {
		t.Fatalf("disable during retry wait produced %d proposals", h.store.count())
	}
	h.m.mu.Lock()
	entries := len(h.m.observations)
	h.m.mu.Unlock()
	if entries != 0 {
		t.Fatalf("disable during retry wait left %d ledger entries", entries)
	}
}

// TestModeChangeDuringFinalProbeDiscardsEvidence pins the second half of
// review finding 2: reproduced evidence is not recorded after the destination
// became ineligible while the probe ran.
func TestModeChangeDuringFinalProbeDiscardsEvidence(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "final-mode.example:443")
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		res := contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: time.Now(), Outcome: contract.OutcomeSuccess,
		}
		if req.Kind == contract.ProbeDirectTLS {
			*h.mode = contract.ModeProxyAll
			res.Outcome = contract.OutcomeTimeout
			res.Failure = contract.Timeout
			res.Eligible = true
		}
		return res, nil
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() >= 2
	})
	if h.store.count() != 0 {
		t.Fatalf("evidence recorded after mode change during probe: %d proposals", h.store.count())
	}
}

// TestManualCleanProbeFeedsObservedEvidence pins review finding 3a: a clean
// manual diagnose is the latest independent probe and must let repeated
// observed timeouts reach observation evidence, including inside its cooldown.
func TestManualCleanProbeFeedsObservedEvidence(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "manual-clean.example:443")
	diag, err := h.m.Diagnose(context.Background(), dst)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Eligible || h.store.count() != 0 {
		t.Fatalf("clean diagnose = %#v store=%d", diag, h.store.count())
	}
	key := targetKey(dst)
	h.m.mu.Lock()
	obs := h.m.observations[key]
	clean := obs != nil && !obs.cleanAt.IsZero()
	h.m.mu.Unlock()
	if !clean {
		t.Fatal("clean manual diagnose did not record its clean state")
	}

	h.clock.advance(contract.ObservedFailureCoalesce + time.Second)
	if res, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil || res.Reason != ReasonCooldown {
		t.Fatalf("first observed timeout = %#v err=%v, want cooldown", res, err)
	}
	if h.store.count() != 0 {
		t.Fatalf("one observation produced %d proposals", h.store.count())
	}
	h.clock.advance(contract.ObservedFailureCoalesce + time.Second)
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	if h.store.count() != 1 {
		t.Fatalf("observed proposal after clean manual probe = %d, want 1", h.store.count())
	}
	p := h.store.all()[0]
	if len(p.Evidence) != 1 || p.Evidence[0].Kind != contract.EvidenceObservedDirectTimeout {
		t.Fatalf("evidence = %#v", p.Evidence)
	}
}

// TestManualNonCleanProbeInvalidatesCleanState pins review finding 3b: a
// non-clean manual probe clears older clean state so stale clean probes cannot
// justify later observations.
func TestManualNonCleanProbeInvalidatesCleanState(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "manual-invalid.example:443")
	if _, err := h.m.Diagnose(context.Background(), dst); err != nil {
		t.Fatal(err)
	}
	h.clock.advance(contract.ProbeCooldownBase + time.Second)
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		res := contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: time.Now(), Outcome: contract.OutcomeSuccess,
		}
		if req.Kind == contract.ProbeDirectTLS {
			res.Outcome = contract.OutcomeTLSFailure
			res.Failure = contract.TLSFailure
			res.Eligible = false
		}
		return res, nil
	}
	diag, err := h.m.Diagnose(context.Background(), dst)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Eligible || h.store.count() != 0 {
		t.Fatalf("non-clean diagnose = %#v store=%d", diag, h.store.count())
	}
	key := targetKey(dst)
	h.m.mu.Lock()
	obs := h.m.observations[key]
	clean := obs != nil && !obs.cleanAt.IsZero()
	h.m.mu.Unlock()
	if clean {
		t.Fatal("non-clean manual probe left the old clean state in place")
	}
	h.clock.advance(contract.ObservedFailureCoalesce + time.Second)
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	h.clock.advance(contract.ObservedFailureCoalesce + time.Second)
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	if h.store.count() != 0 {
		t.Fatalf("observed timeouts used stale clean state: %d proposals", h.store.count())
	}
}

// TestManualReproducedEvidenceClearsObservationLedger pins the other half of
// review finding 3: a manual probe that reproduces evidence clears the ledger.
func TestManualReproducedEvidenceClearsObservationLedger(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "manual-reproduced.example:443")
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first job", func() bool {
		return h.prober.callCount() == 6 && h.m.Stats().Queued == 0 && h.m.Stats().InFlight == 0
	})
	h.clock.advance(contract.ProbeCooldownBase + time.Second)
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		res := contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: time.Now(), Outcome: contract.OutcomeSuccess,
		}
		if req.Kind == contract.ProbeDirectTLS {
			res.Outcome = contract.OutcomeTimeout
			res.Failure = contract.Timeout
			res.Eligible = true
		}
		return res, nil
	}
	diag, err := h.m.Diagnose(context.Background(), dst)
	if err != nil {
		t.Fatal(err)
	}
	if !diag.Eligible || h.store.count() != 1 {
		t.Fatalf("manual reproduced diagnose = %#v store=%d", diag, h.store.count())
	}
	key := targetKey(dst)
	h.m.mu.Lock()
	_, kept := h.m.observations[key]
	h.m.mu.Unlock()
	if kept {
		t.Fatal("reproduced manual evidence left the observation ledger entry behind")
	}
}

// TestRollingWindowReappliedWhenRecordingObservedEvidence pins review finding
// 4: a stamp that ages out while a job waits for completion cannot pair with a
// newer stamp to create observation evidence.
func TestRollingWindowReappliedWhenRecordingObservedEvidence(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "rolling.example:443")
	release := make(chan struct{})
	var calls int32
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			select {
			case <-ctx.Done():
				return contract.ProbeResult{}, ctx.Err()
			case <-release:
			}
		}
		return contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: time.Now(), Outcome: contract.OutcomeSuccess,
		}, nil
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "in-flight", func() bool { return h.m.Stats().InFlight == 1 })
	h.clock.advance(contract.ObservedFailureWindow - time.Second)
	if res, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil || !res.Duplicate {
		t.Fatalf("duplicate submit = %#v err=%v", res, err)
	}
	h.clock.advance(2 * time.Second)
	close(release)
	waitFor(t, "clean job", func() bool {
		return h.prober.callCount() == 6 && h.m.Stats().Queued == 0 && h.m.Stats().InFlight == 0
	})
	if h.store.count() != 0 {
		t.Fatalf("expired observation stamp produced %d proposals", h.store.count())
	}
}
