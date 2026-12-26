package control

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/diagnostics"
	"routelatch/internal/dnsforwarder"
	"routelatch/internal/pool"
	"routelatch/internal/probes"
)

type httpsReporterProber struct {
	now        func() time.Time
	direct     func(req contract.ProbeRequest) contract.ProbeResult
	pool       func(req contract.ProbeRequest) contract.ProbeResult
	directRuns atomic.Int32
	poolRuns   atomic.Int32
}

func (p *httpsReporterProber) Enqueue(context.Context, contract.ProbeRequest) error { return nil }

func (p *httpsReporterProber) Run(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
	res := contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
		StartedAt: p.now(), Outcome: contract.OutcomeSuccess,
	}
	switch req.Kind {
	case contract.ProbeDirectHTTP:
		p.directRuns.Add(1)
		if p.direct != nil {
			res = p.direct(req)
		}
	case contract.ProbePoolHTTP:
		p.poolRuns.Add(1)
		if p.pool != nil {
			res = p.pool(req)
		}
	}
	return res, nil
}

func (p *httpsReporterProber) CancelQueued(context.Context) (int, error) { return 0, nil }

// blockingHTTPSProber keeps the D85 direct HTTP stage in flight until its
// context is canceled, so tests can verify mode/rule changes cancel the job.
type blockingHTTPSProber struct {
	started chan struct{}
	once    atomic.Bool
	direct  atomic.Int32
	pool    atomic.Int32
}

func (p *blockingHTTPSProber) Enqueue(context.Context, contract.ProbeRequest) error { return nil }
func (p *blockingHTTPSProber) CancelQueued(context.Context) (int, error)            { return 0, nil }
func (p *blockingHTTPSProber) Run(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
	switch req.Kind {
	case contract.ProbeDirectHTTP:
		p.direct.Add(1)
		if p.once.CompareAndSwap(false, true) {
			close(p.started)
		}
		<-ctx.Done()
		return contract.ProbeResult{}, ctx.Err()
	case contract.ProbePoolHTTP:
		p.pool.Add(1)
	}
	return contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
		StartedAt: time.Now(), Outcome: contract.OutcomeSuccess,
	}, nil
}

func TestDirectHTTPSAutoJobCanceledOnPolicyChange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, svc *Service)
	}{
		{"mode change", func(t *testing.T, svc *Service) {
			t.Helper()
			if _, err := svc.setMode(context.Background(), string(contract.ModeDirectAll)); err != nil {
				t.Fatal(err)
			}
		}},
		{"rule change", func(t *testing.T, svc *Service) {
			t.Helper()
			if _, err := svc.addRule(context.Background(), Request{Input: "blocked.example.com"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"bypass change", func(t *testing.T, svc *Service) {
			t.Helper()
			if _, err := svc.addBypass(context.Background(), Request{Input: "blocked.example.com"}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prober := &blockingHTTPSProber{started: make(chan struct{})}
			st, paths := newServiceStore(t)
			svc := newTestService(t, st, paths)
			svc.diag = diagnostics.New(diagnostics.Options{
				Prober: prober, Router: routerView{s: svc}, Store: svc.props,
				Config:        func() contract.DiagnosticsConfig { return svc.Snapshot().Config.Diagnostics },
				ProbeConfig:   func() contract.ProbeConfig { return svc.Snapshot().Config.Probes },
				Mode:          func() contract.Mode { return svc.Snapshot().State.Mode },
				PolicyVersion: func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
				Clock:         svc.now,
			})
			t.Cleanup(func() { svc.diag.Close(context.Background()) })

			dst := contract.Destination{Kind: contract.DestDomain, Host: "blocked.example.com", Port: 443}
			reportDirectHTTPS(svc.diag, dst)
			select {
			case <-prober.started:
			case <-time.After(2 * time.Second):
				t.Fatal("D85 direct HTTP probe did not start")
			}
			tc.change(t, svc)
			waitUntil(t, "canceled D85 job", func() bool {
				s := svc.diag.Stats()
				return s.Queued == 0 && s.InFlight == 0
			})
			if prober.direct.Load() != 1 || prober.pool.Load() != 0 {
				t.Fatalf("probe calls direct=%d pool=%d, want canceled before pool",
					prober.direct.Load(), prober.pool.Load())
			}
			if got := len(svc.props.Pending()); got != 0 {
				t.Fatalf("policy change left %d proposal(s)", got)
			}
		})
	}
}

type previewFuncPool struct {
	preview func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error)
}

func (p *previewFuncPool) DialPool(ctx context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
	return p.preview(ctx, req)
}

func (p *previewFuncPool) PreviewDialPool(ctx context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
	return p.preview(ctx, req)
}

func TestFencedPreviewDialPoolClosesStaleConnection(t *testing.T) {
	t.Run("policy change during in-flight preview dial", func(t *testing.T) {
		st, paths := newServiceStore(t)
		svc := newTestService(t, st, paths)
		version := svc.Snapshot().State.PolicyVersion
		started := make(chan struct{})
		release := make(chan struct{})
		serverSide := make(chan net.Conn, 1)
		inner := &previewFuncPool{preview: func(ctx context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
			close(started)
			<-release
			client, server := net.Pipe()
			serverSide <- server
			return contract.PoolDialResult{Conn: client, Exit: "x-a", Proof: contract.ProofAccepted}, nil
		}}
		fenced := &fencedPool{svc: svc, inner: inner}
		type outcome struct {
			res contract.PoolDialResult
			err error
		}
		done := make(chan outcome, 1)
		go func() {
			res, err := fenced.PreviewDialPool(context.Background(), contract.PoolDialRequest{
				Destination:   contract.Destination{Kind: contract.DestDomain, Host: "blocked.example.com", Port: 443},
				PolicyVersion: version,
			})
			done <- outcome{res, err}
		}()
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("preview dial did not start")
		}
		if _, _, err := svc.mutateAndCommit(context.Background(), func(state *contract.State) error {
			state.PolicyVersion++
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		close(release)
		got := <-done
		var failure *contract.Failure
		if !errors.As(got.err, &failure) || failure.Kind != contract.Canceled || got.res.Conn != nil {
			t.Fatalf("stale preview result=%+v err=%v, want canceled without connection", got.res, got.err)
		}
		server := <-serverSide
		defer server.Close()
		_ = server.SetReadDeadline(time.Now().Add(time.Second))
		var one [1]byte
		if _, err := server.Read(one[:]); err == nil {
			t.Fatal("stale preview connection remained usable after policy change")
		}
	})
	t.Run("policy change after dial before request I/O", func(t *testing.T) {
		st, paths := newServiceStore(t)
		svc := newTestService(t, st, paths)
		version := svc.Snapshot().State.PolicyVersion
		var server net.Conn
		inner := &previewFuncPool{preview: func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
			client, srv := net.Pipe()
			server = srv
			return contract.PoolDialResult{Conn: client, Exit: "x-a", Proof: contract.ProofAccepted}, nil
		}}
		fenced := &fencedPool{svc: svc, inner: inner}
		res, err := fenced.PreviewDialPool(context.Background(), contract.PoolDialRequest{
			Destination:   contract.Destination{Kind: contract.DestDomain, Host: "blocked.example.com", Port: 443},
			PolicyVersion: version,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer server.Close()
		if _, _, err := svc.mutateAndCommit(context.Background(), func(state *contract.State) error {
			state.PolicyVersion++
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := res.Conn.Write([]byte("GET / HTTP/1.1\r\n")); !errors.Is(err, context.Canceled) {
			t.Fatalf("preview write error=%v, want policy-fence canceled", err)
		}
		_ = res.Conn.Close()
	})
}

func TestDirectHTTPSReporterReachesProposal(t *testing.T) {
	prober := &httpsReporterProber{}
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	prober.now = svc.now
	prober.direct = func(req contract.ProbeRequest) contract.ProbeResult {
		return contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: svc.now(), Outcome: contract.OutcomeForbidden, HTTPStatus: 403,
			Eligible: true,
		}
	}
	prober.pool = func(req contract.ProbeRequest) contract.ProbeResult {
		return contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: svc.now(), Outcome: contract.OutcomeAccessible, HTTPStatus: 200,
		}
	}
	svc.diag = diagnostics.New(diagnostics.Options{
		Prober: prober, Router: routerView{s: svc}, Store: svc.props,
		Config:        func() contract.DiagnosticsConfig { return svc.Snapshot().Config.Diagnostics },
		ProbeConfig:   func() contract.ProbeConfig { return svc.Snapshot().Config.Probes },
		Mode:          func() contract.Mode { return svc.Snapshot().State.Mode },
		PolicyVersion: func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
		Clock:         svc.now,
	})
	t.Cleanup(func() { svc.diag.Close(context.Background()) })

	dst := contract.Destination{Kind: contract.DestDomain, Host: "https-blocked.example.com", Port: 443}
	reportDirectHTTPS(svc.diag, dst)
	deadline := time.Now().Add(3 * time.Second)
	for {
		pending := svc.props.Pending()
		if len(pending) == 1 {
			if pending[0].Destination != dst {
				t.Fatalf("proposal destination = %+v, want %+v", pending[0].Destination, dst)
			}
			ev := pending[0].Evidence
			if len(ev) != 1 || ev[0].Kind != contract.EvidenceDirectHTTPForbidden ||
				ev[0].HTTPStatus != 403 || ev[0].ProbeKind != contract.ProbeDirectHTTP || ev[0].Outcome != contract.OutcomeForbidden {
				t.Fatalf("HTTP evidence = %+v", ev)
			}
			if !strings.Contains(pending[0].Note, "HTTP 403") ||
				!strings.Contains(pending[0].Note, "accessible") {
				t.Fatalf("HTTP note = %q", pending[0].Note)
			}
			if prober.directRuns.Load() != 1 || prober.poolRuns.Load() != 1 {
				t.Fatalf("probes direct=%d pool=%d, want one each", prober.directRuns.Load(), prober.poolRuns.Load())
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the direct HTTPS trigger produced %d pending proposals, want 1", len(pending))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDirectHTTPSNoProposalWhenPoolBlocked(t *testing.T) {
	prober := &httpsReporterProber{}
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	prober.now = svc.now
	prober.direct = func(req contract.ProbeRequest) contract.ProbeResult {
		return contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: svc.now(), Outcome: contract.OutcomeForbidden, HTTPStatus: 403,
			Eligible: true,
		}
	}
	prober.pool = func(req contract.ProbeRequest) contract.ProbeResult {
		return contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: svc.now(), Outcome: contract.OutcomeForbidden, HTTPStatus: 403,
		}
	}
	svc.diag = diagnostics.New(diagnostics.Options{
		Prober: prober, Router: routerView{s: svc}, Store: svc.props,
		Config:        func() contract.DiagnosticsConfig { return svc.Snapshot().Config.Diagnostics },
		ProbeConfig:   func() contract.ProbeConfig { return svc.Snapshot().Config.Probes },
		Mode:          func() contract.Mode { return svc.Snapshot().State.Mode },
		PolicyVersion: func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
		Clock:         svc.now,
	})
	t.Cleanup(func() { svc.diag.Close(context.Background()) })

	dst := contract.Destination{Kind: contract.DestDomain, Host: "pool-blocked.example.com", Port: 443}
	reportDirectHTTPS(svc.diag, dst)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if prober.directRuns.Load() == 1 && prober.poolRuns.Load() == 1 &&
			svc.diag.Stats().Queued == 0 && svc.diag.Stats().InFlight == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("probes direct=%d pool=%d stats=%+v", prober.directRuns.Load(), prober.poolRuns.Load(), svc.diag.Stats())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(svc.props.Pending()); got != 0 {
		t.Fatalf("pool-blocked HTTPS trigger produced %d pending proposals", got)
	}
	// The confirmation probe must not change pool health or selection.
	snap := svc.Snapshot()
	if len(snap.State.Health) != 0 {
		t.Fatalf("health changed by pool HTTP confirmation: %+v", snap.State.Health)
	}
	if snap.State.SelectedExit != "" {
		t.Fatalf("selection changed by pool HTTP confirmation: %q", snap.State.SelectedExit)
	}
}

func TestDirectHTTPSReporterWithoutManagerIsNoop(t *testing.T) {
	reportDirectHTTPS(nil, contract.Destination{Kind: contract.DestDomain, Host: "noop.example.com", Port: 443})
}

type d85CoexistProber struct {
	now         func() time.Time
	httpRuns    atomic.Int32
	poolRuns    atomic.Int32
	tcpRuns     atomic.Int32
	tlsRuns     atomic.Int32
	httpResult  contract.ProbeResult // optional override; zero means timeout
	httpStarted chan struct{}
	httpRelease chan struct{}
	tlsTimeout  bool
	poolStatus  int
}

func (p *d85CoexistProber) Enqueue(context.Context, contract.ProbeRequest) error { return nil }
func (p *d85CoexistProber) CancelQueued(context.Context) (int, error)            { return 0, nil }
func (p *d85CoexistProber) Run(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
	res := contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
		StartedAt: p.now(), Outcome: contract.OutcomeSuccess,
	}
	switch req.Kind {
	case contract.ProbeDirectHTTP:
		p.httpRuns.Add(1)
		if p.httpStarted != nil {
			close(p.httpStarted)
		}
		if p.httpRelease != nil {
			<-p.httpRelease
		}
		if p.httpResult.Kind != "" {
			res = p.httpResult
			res.Kind, res.Trigger, res.Destination = req.Kind, req.Trigger, req.Destination
			res.StartedAt = p.now()
			return res, nil
		}
		res.Outcome, res.Failure = contract.OutcomeTimeout, contract.Timeout
	case contract.ProbePoolHTTP:
		p.poolRuns.Add(1)
		if p.poolStatus != 0 {
			res.Outcome, res.HTTPStatus = contract.OutcomeAccessible, p.poolStatus
		}
	case contract.ProbeDirectTCP:
		p.tcpRuns.Add(1)
	case contract.ProbeDirectTLS:
		p.tlsRuns.Add(1)
		if p.tlsTimeout {
			res.Outcome, res.Failure, res.Eligible = contract.OutcomeTimeout, contract.Timeout, true
		}
	}
	return res, nil
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestDirectHTTPSDoesNotSuppressD61ReproductionOrD81CleanLedger is the
// production-reporter regression for finding 3: a D85 HTTP job for a stalled
// TLS destination must not consume the failure job's cooldown, must still let
// the later D61 stall trigger reproduce direct_tls timeout evidence, and must
// not erase a clean observation-ledger state used by D81.
func TestDirectHTTPSDoesNotSuppressD61ReproductionOrD81CleanLedger(t *testing.T) {
	t.Run("D61 reproduction", func(t *testing.T) {
		prober := &d85CoexistProber{
			tlsTimeout:  true,
			httpStarted: make(chan struct{}),
			httpRelease: make(chan struct{}),
		}
		st, paths := newServiceStore(t)
		svc := newTestService(t, st, paths)
		prober.now = svc.now
		svc.diag = diagnostics.New(diagnostics.Options{
			Prober: prober, Router: routerView{s: svc}, Store: svc.props,
			Config:        func() contract.DiagnosticsConfig { return svc.Snapshot().Config.Diagnostics },
			ProbeConfig:   func() contract.ProbeConfig { return svc.Snapshot().Config.Probes },
			Mode:          func() contract.Mode { return svc.Snapshot().State.Mode },
			PolicyVersion: func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
			Clock:         svc.now,
		})
		t.Cleanup(func() { svc.diag.Close(context.Background()) })

		dst := contract.Destination{Kind: contract.DestDomain, Host: "stall.example.com", Port: 443}
		reportDirectHTTPS(svc.diag, dst)
		select {
		case <-prober.httpStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("D85 HTTP job did not start")
		}
		// The stall window can fire while the D85 direct HTTP probe is still in
		// flight. The failure candidate must queue behind it rather than being
		// dropped as a duplicate or blocked by the HTTP job's cooldown.
		reportDirectTLSStall(svc.diag, dst)
		if stats := svc.diag.Stats(); stats.Queued != 1 || stats.InFlight != 1 {
			t.Fatalf("stats while D61 queued behind D85 = %+v, want queued=1 inflight=1", stats)
		}
		close(prober.httpRelease)
		waitUntil(t, "D61 direct_tls proposal", func() bool { return len(svc.props.Pending()) == 1 })
		pending := svc.props.Pending()
		if len(pending) != 1 || pending[0].Destination != dst || len(pending[0].Evidence) != 1 {
			t.Fatalf("pending proposals = %+v", pending)
		}
		ev := pending[0].Evidence[0]
		if ev.Kind != contract.EvidenceDirectTimeout || ev.ProbeKind != contract.ProbeDirectTLS ||
			ev.Outcome != contract.OutcomeTimeout {
			t.Fatalf("evidence = %+v, want direct_tls timeout", ev)
		}
		if prober.httpRuns.Load() != 1 || prober.poolRuns.Load() != 0 ||
			prober.tcpRuns.Load() != 1 || prober.tlsRuns.Load() != 1 {
			t.Fatalf("probe calls http=%d pool=%d tcp=%d tls=%d",
				prober.httpRuns.Load(), prober.poolRuns.Load(),
				prober.tcpRuns.Load(), prober.tlsRuns.Load())
		}
	})
	t.Run("D81 clean ledger", func(t *testing.T) {
		prober := &d85CoexistProber{httpResult: contract.ProbeResult{
			Outcome: contract.OutcomeSuccess, HTTPStatus: 200,
		}}
		st, paths := newServiceStore(t)
		svc := newTestService(t, st, paths)
		base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		now := base
		svc.now = func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}
		advance := func(d time.Duration) {
			mu.Lock()
			now = now.Add(d)
			mu.Unlock()
		}
		prober.now = svc.now
		svc.diag = diagnostics.New(diagnostics.Options{
			Prober: prober, Router: routerView{s: svc}, Store: svc.props,
			Config:        func() contract.DiagnosticsConfig { return svc.Snapshot().Config.Diagnostics },
			ProbeConfig:   func() contract.ProbeConfig { return svc.Snapshot().Config.Probes },
			Mode:          func() contract.Mode { return svc.Snapshot().State.Mode },
			PolicyVersion: func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
			Clock:         svc.now,
			RetryWait:     func(context.Context, time.Duration) bool { return true },
		})
		t.Cleanup(func() { svc.diag.Close(context.Background()) })

		dst := contract.Destination{Kind: contract.DestDomain, Host: "stall.example.com", Port: 443}
		reportDirectTLSStall(svc.diag, dst)
		waitUntil(t, "clean D61 probe", func() bool {
			s := svc.diag.Stats()
			return prober.tcpRuns.Load() == 3 && prober.tlsRuns.Load() == 3 &&
				s.Queued == 0 && s.InFlight == 0
		})
		if len(svc.props.Pending()) != 0 {
			t.Fatalf("one observation produced %d proposals", len(svc.props.Pending()))
		}
		// A D85 direct 200 job in between must not erase the clean ledger.
		reportDirectHTTPS(svc.diag, dst)
		waitUntil(t, "D85 clean HTTP job", func() bool {
			s := svc.diag.Stats()
			return prober.httpRuns.Load() == 1 && s.Queued == 0 && s.InFlight == 0
		})
		advance(contract.ObservedFailureCoalesce + time.Second)
		reportDirectTLSStall(svc.diag, dst)
		waitUntil(t, "D81 observed proposal", func() bool { return len(svc.props.Pending()) == 1 })
		pending := svc.props.Pending()
		if len(pending) != 1 || pending[0].Destination != dst || len(pending[0].Evidence) != 1 {
			t.Fatalf("pending proposals = %+v", pending)
		}
		ev := pending[0].Evidence[0]
		if ev.Kind != contract.EvidenceObservedDirectTimeout || ev.ProbeKind != "" ||
			ev.Outcome != contract.OutcomeTimeout {
			t.Fatalf("evidence = %+v, want observed direct timeout", ev)
		}
		if prober.tcpRuns.Load() != 3 || prober.tlsRuns.Load() != 3 || prober.poolRuns.Load() != 0 {
			t.Fatalf("observed evidence unexpectedly reprobed: http=%d pool=%d tcp=%d tls=%d",
				prober.httpRuns.Load(), prober.poolRuns.Load(),
				prober.tcpRuns.Load(), prober.tlsRuns.Load())
		}
	})
}

// TestPoolHTTPProbeUsesReadOnlyFencedSelector pins the real pool.Dialer and
// fencedPool behind D85: confirmation selects the same automatic exit a normal
// dial would use, but leaves the selector's current exit, hook/DNS state,
// persisted health and policy version untouched.
func TestPoolHTTPProbeUsesReadOnlyFencedSelector(t *testing.T) {
	st, paths := newServiceStore(t)
	if _, err := st.Mutate(context.Background(), func(state *contract.State) error {
		state.Records = []contract.Record{
			{
				ID: "x-a", DedupeKey: "sha256:test-x-a", Protocol: contract.ProtocolVLESS,
				Server: "a.example.com", Port: 443, Transport: contract.TransportRaw,
				Security: contract.SecurityTLS, Status: contract.RecordUnknown, Order: 0,
			},
			{
				ID: "x-b", DedupeKey: "sha256:test-x-b", Protocol: contract.ProtocolVLESS,
				Server: "b.example.com", Port: 443, Transport: contract.TransportRaw,
				Security: contract.SecurityTLS, Status: contract.RecordUnknown, Order: 1,
			},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, st, paths)
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	now := base
	svc.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 512)
				_, _ = c.Read(buf)
				_, _ = c.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
			}(c)
		}
	}()

	inner := pool.NewDialer(
		func() (contract.Snapshot, bool) { return svc.Snapshot(), true },
		func(ctx context.Context, _ contract.ExitID, _ contract.Destination) (net.Conn, contract.ProofClass, string, error) {
			var d net.Dialer
			conn, err := d.DialContext(ctx, "tcp", ln.Addr().String())
			if err != nil {
				return nil, contract.ProofAccepted, "", err
			}
			return conn, contract.ProofAccepted, "tag", nil
		},
		svc.now,
	)
	fenced := &fencedPool{svc: svc, inner: inner}
	svc.pool = fenced
	svc.reranker = inner
	version := svc.Snapshot().State.PolicyVersion
	probeDst := contract.Destination{Kind: contract.DestDomain, Host: "blocked.example.com", Port: 443}

	// Bootstrap the automatic selector on x-a with a normal pool dial.
	res, err := fenced.DialPool(context.Background(), contract.PoolDialRequest{
		Destination: probeDst, PolicyVersion: version,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Conn.Close()
	if res.Exit != "x-a" || inner.Current() != "x-a" {
		t.Fatalf("bootstrap exit=%q current=%q, want x-a", res.Exit, inner.Current())
	}

	// Make x-b the clear ranking winner after the dwell gate.
	if _, _, err := svc.mutateAndCommit(context.Background(), func(state *contract.State) error {
		state.Health = []contract.ExitHealth{
			{Exit: "x-a", Status: contract.HealthHealthy, EWMALatencyMS: 250, Samples: 5},
			{Exit: "x-b", Status: contract.HealthHealthy, EWMALatencyMS: 60, Samples: 5},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	advance(contract.SwitchMinDwell + time.Minute)
	fwd, err := dnsforwarder.NewUnavailable(dnsforwarder.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fwd.Close() })
	svc.dns.mu.Lock()
	svc.dns.fwd = fwd
	svc.dns.lastFail = contract.DNSReason("stale-test")
	svc.dns.mu.Unlock()
	var hooks atomic.Int32
	inner.SetSelectionChangedHook(func() {
		hooks.Add(1)
		svc.invalidateDNSUpstream()
	})

	before := svc.Snapshot()
	e := probes.NewEngine(probes.Options{
		Pool:               fenced,
		Mode:               func() contract.Mode { return svc.Snapshot().State.Mode },
		DiagnosticsEnabled: func() bool { return true },
		PolicyVersion:      func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
		Clock:              svc.now,
		Timeout:            2 * time.Second,
		TLSHandshake: func(_ context.Context, conn net.Conn, _ *tls.Config) (net.Conn, error) {
			return conn, nil
		},
	})
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbePoolHTTP, Trigger: contract.TriggerManual,
		Destination: probeDst, PolicyVersion: version,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeAccessible || m.Result.HTTPStatus != 200 ||
		m.Result.Exit != "x-b" || m.Result.Eligible || m.Attributable ||
		m.Result.Attribution != contract.ProbeAttributionNone {
		t.Fatalf("pool HTTP result=%+v, want read-only accessible 200 through x-b", m.Result)
	}
	if inner.Current() != "x-a" {
		t.Fatalf("pool_http changed selector current to %q, want x-a", inner.Current())
	}
	if hooks.Load() != 0 {
		t.Fatalf("pool_http invoked the selection-changed hook %d time(s)", hooks.Load())
	}
	svc.dns.mu.Lock()
	lastFail := svc.dns.lastFail
	svc.dns.mu.Unlock()
	if lastFail != contract.DNSReason("stale-test") {
		t.Fatalf("pool_http invalidated DNS upstream state (lastFail=%q)", lastFail)
	}
	after := svc.Snapshot()
	if after.State.PolicyVersion != before.State.PolicyVersion ||
		len(after.State.Health) != len(before.State.Health) {
		t.Fatalf("pool_http changed state: before=%+v after=%+v", before.State, after.State)
	}
	for i := range before.State.Health {
		if after.State.Health[i] != before.State.Health[i] ||
			after.State.Health[i].ConsecutiveFailures != before.State.Health[i].ConsecutiveFailures {
			t.Fatalf("pool_http changed health: before=%+v after=%+v", before.State.Health, after.State.Health)
		}
	}
	if after.State.SelectedExit != before.State.SelectedExit {
		t.Fatalf("pool_http changed selected_exit %q -> %q", before.State.SelectedExit, after.State.SelectedExit)
	}
}

// TestDirectHTTPSTLSBlockedReachesProposal wires the D86 TLS transport
// candidate through the production reporter, manager and proposal registry
// while preserving read-only pool confirmation semantics.
func TestDirectHTTPSTLSBlockedReachesProposal(t *testing.T) {
	prober := &httpsReporterProber{}
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	prober.now = svc.now
	prober.direct = func(req contract.ProbeRequest) contract.ProbeResult {
		return contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: svc.now(), Outcome: contract.OutcomeTLSBlocked,
			Failure: contract.TLSFailure, HTTPStatus: 0,
		}
	}
	prober.pool = func(req contract.ProbeRequest) contract.ProbeResult {
		return contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: svc.now(), Outcome: contract.OutcomeAccessible, HTTPStatus: 404,
		}
	}
	svc.diag = diagnostics.New(diagnostics.Options{
		Prober: prober, Router: routerView{s: svc}, Store: svc.props,
		Config:        func() contract.DiagnosticsConfig { return svc.Snapshot().Config.Diagnostics },
		ProbeConfig:   func() contract.ProbeConfig { return svc.Snapshot().Config.Probes },
		Mode:          func() contract.Mode { return svc.Snapshot().State.Mode },
		PolicyVersion: func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
		Clock:         svc.now,
	})
	t.Cleanup(func() { svc.diag.Close(context.Background()) })

	dst := contract.Destination{Kind: contract.DestDomain, Host: "tls-blocked.example.com", Port: 443}
	before := svc.Snapshot()
	reportDirectHTTPS(svc.diag, dst)
	deadline := time.Now().Add(3 * time.Second)
	for {
		pending := svc.props.Pending()
		if len(pending) == 1 {
			if pending[0].Destination != dst {
				t.Fatalf("proposal destination = %+v, want %+v", pending[0].Destination, dst)
			}
			ev := pending[0].Evidence
			if len(ev) != 1 || ev[0].Kind != contract.EvidenceDirectTLSBlocked ||
				ev[0].ProbeKind != contract.ProbeDirectHTTP ||
				ev[0].Outcome != contract.OutcomeTLSBlocked || ev[0].HTTPStatus != 0 {
				t.Fatalf("TLS blocked evidence = %+v", ev)
			}
			if !strings.Contains(pending[0].Note, "direct TLS handshake") ||
				!strings.Contains(pending[0].Note, "accessible response") {
				t.Fatalf("TLS blocked note = %q", pending[0].Note)
			}
			if prober.directRuns.Load() != 1 || prober.poolRuns.Load() != 1 {
				t.Fatalf("probes direct=%d pool=%d, want one each",
					prober.directRuns.Load(), prober.poolRuns.Load())
			}
			after := svc.Snapshot()
			if len(after.State.Health) != 0 || after.State.SelectedExit != before.State.SelectedExit ||
				after.State.PolicyVersion != before.State.PolicyVersion {
				t.Fatalf("pool confirmation changed state: before=%+v after=%+v", before.State, after.State)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("TLS blocked trigger produced %d pending proposals, want 1", len(pending))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestDirectHTTPSTLSBlockedTimeoutCoexistsWithD61 verifies the additive D86
// automatic TLS-timeout evidence does not suppress the preserved D61
// direct_timeout failure job or its reproducer.
func TestDirectHTTPSTLSBlockedTimeoutCoexistsWithD61(t *testing.T) {
	prober := &d85CoexistProber{
		httpResult: contract.ProbeResult{
			Kind: contract.ProbeDirectHTTP, Outcome: contract.OutcomeTLSBlocked,
			Failure: contract.Timeout, HTTPStatus: 0,
		},
		poolStatus: 404,
		tlsTimeout: true,
	}
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	prober.now = svc.now
	svc.diag = diagnostics.New(diagnostics.Options{
		Prober: prober, Router: routerView{s: svc}, Store: svc.props,
		Config:        func() contract.DiagnosticsConfig { return svc.Snapshot().Config.Diagnostics },
		ProbeConfig:   func() contract.ProbeConfig { return svc.Snapshot().Config.Probes },
		Mode:          func() contract.Mode { return svc.Snapshot().State.Mode },
		PolicyVersion: func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
		Clock:         svc.now,
	})
	t.Cleanup(func() { svc.diag.Close(context.Background()) })

	dst := contract.Destination{Kind: contract.DestDomain, Host: "timeout-tls-blocked.example.com", Port: 443}
	reportDirectHTTPS(svc.diag, dst)
	waitUntil(t, "D86 timeout proposal", func() bool { return len(svc.props.Pending()) == 1 })
	pending := svc.props.Pending()
	if len(pending[0].Evidence) != 1 ||
		pending[0].Evidence[0].Kind != contract.EvidenceDirectTLSBlocked {
		t.Fatalf("D86 evidence = %+v", pending[0].Evidence)
	}
	if prober.httpRuns.Load() != 1 || prober.poolRuns.Load() != 1 ||
		prober.tcpRuns.Load() != 0 || prober.tlsRuns.Load() != 0 {
		t.Fatalf("D86 probe calls http=%d pool=%d tcp=%d tls=%d",
			prober.httpRuns.Load(), prober.poolRuns.Load(),
			prober.tcpRuns.Load(), prober.tlsRuns.Load())
	}

	reportDirectTLSStall(svc.diag, dst)
	waitUntil(t, "D61 evidence added alongside D86", func() bool {
		pending := svc.props.Pending()
		return len(pending) == 1 && len(pending[0].Evidence) == 2
	})
	ev := svc.props.Pending()[0].Evidence
	kinds := map[contract.EvidenceKind]int{}
	for _, item := range ev {
		kinds[item.Kind]++
	}
	if kinds[contract.EvidenceDirectTLSBlocked] != 1 ||
		kinds[contract.EvidenceDirectTimeout] != 1 {
		t.Fatalf("coexisting evidence = %+v, want direct_tls_blocked and direct_timeout", ev)
	}
	if prober.tcpRuns.Load() != 1 || prober.tlsRuns.Load() != 1 {
		t.Fatalf("D61 probe calls tcp=%d tls=%d, want one each",
			prober.tcpRuns.Load(), prober.tlsRuns.Load())
	}
}
