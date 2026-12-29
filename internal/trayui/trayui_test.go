package trayui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"routelatch/internal/autostart"
	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/pool"
	"routelatch/internal/update"
)

// ---------- fakes ----------

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type fakeNotifier struct {
	mu    sync.Mutex
	notes []Notification
}

func (n *fakeNotifier) Notify(v Notification) {
	n.mu.Lock()
	n.notes = append(n.notes, v)
	n.mu.Unlock()
}

func (n *fakeNotifier) all() []Notification {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]Notification(nil), n.notes...)
}

// resultNotes drops actionable new-proposal notifications so existing tests
// that assert job/alert outcome notifications stay scoped to those outcomes.
func resultNotes(notes []Notification) []Notification {
	out := make([]Notification, 0, len(notes))
	for _, note := range notes {
		if len(note.Actions) == 0 {
			out = append(out, note)
		}
	}
	return out
}

func proposalNotes(notes []Notification) []Notification {
	out := make([]Notification, 0, len(notes))
	for _, note := range notes {
		if len(note.Actions) > 0 {
			out = append(out, note)
		}
	}
	return out
}

func sameNotification(note Notification, title, body string, persistent bool) bool {
	return note.Title == title && note.Body == body && note.Persistent == persistent && len(note.Actions) == 0
}

type fakeLifecycle struct {
	mu       sync.Mutex
	quits    int
	restarts int
	events   chan LifecycleEvent
	onQuit   func()
}

func newFakeLifecycle() *fakeLifecycle {
	return &fakeLifecycle{events: make(chan LifecycleEvent, 8)}
}

func (l *fakeLifecycle) Quit() error {
	l.mu.Lock()
	l.quits++
	hook := l.onQuit
	l.mu.Unlock()
	if hook != nil {
		hook()
	}
	return nil
}

func (l *fakeLifecycle) RestartEngine() error {
	l.mu.Lock()
	l.restarts++
	l.mu.Unlock()
	return nil
}

func (l *fakeLifecycle) Events() <-chan LifecycleEvent { return l.events }

func (l *fakeLifecycle) counts() (int, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.quits, l.restarts
}

type fakeAutostart struct {
	mu     sync.Mutex
	status autostart.Status
	err    error
}

func (a *fakeAutostart) Status(context.Context) (autostart.Status, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.err != nil {
		return autostart.Status{}, a.err
	}
	return a.status, nil
}

func (a *fakeAutostart) Enable(context.Context) (autostart.Status, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.err != nil {
		return autostart.Status{}, a.err
	}
	a.status.Enabled = true
	a.status.Managed = true
	return a.status, nil
}

func (a *fakeAutostart) Disable(context.Context) (autostart.Status, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.err != nil {
		return autostart.Status{}, a.err
	}
	a.status.Enabled = false
	a.status.Managed = false
	return a.status, nil
}

// ---------- fixture ----------

type fixture struct {
	status      map[string]any
	tun         contract.TunStatus
	tunOpResult *contract.TunStatus
	noTun       bool
	rules       []control.RuleView
	bypass      []control.RuleView
	pool        []pool.Row
	sources     []control.SourceRow
	counts      pool.Counts
	proposals   []control.ProposalView
	rejected    []control.RejectedProposalView
	desktop     control.DesktopData
	proxyEnv    control.EnvStateData
	config      contract.Config
	paths       control.ConfigPathData
	env         control.EnvData
	doctor      control.DoctorData
	backup      string
	// scanBatch caps one fixture pool.scan call so tests can exercise the
	// tray's cursor loop without hundreds of calls.
	scanBatch int
	// scanOutcome makes every fixture pool.scan row report that outcome, so a
	// test can check that an all-canceled page is not claimed as success.
	scanOutcome *contract.ProbeOutcome
	// scanTested overrides the Tested count of a fixture pool.scan page so a
	// test can check that a page making no progress is not claimed as success.
	scanTested *int
	// scanSkipped adds the Skipped count a fixture pool.scan page reports, so a
	// test can check that unverifiable exits are never claimed as checked.
	scanSkipped int
	// scanLegacy makes the fixture behave like an older service: it ignores
	// Cursor and resumes only with legacy Offset/Next and no NextCursor.
	scanLegacy bool
	// scanStuck makes the fixture return the request cursor with no progress on
	// subsequent pool.scan calls, so a test can check incomplete continuations.
	scanStuck bool
	// scanTruncated makes the fixture return a final incomplete scan page.
	scanTruncated bool
	// poolTestBatch caps one fixture pool.test call so tests can exercise the
	// tray's cursor loop without hundreds of calls.
	poolTestBatch int
	// poolTestStuck makes a non-initial fixture pool.test return the request
	// cursor with no results and no truncation, so a test can check stalled
	// continuations are not reported as finished.
	poolTestStuck bool
	// poolTestTruncated makes the fixture pool.test report an incomplete final
	// batch, so the tray's result text can be checked.
	poolTestTruncated bool
	// clearResult overrides the desktop.clear response when set, so tests can
	// cover the service's no-op/user-modified outcomes.
	clearResult *control.DesktopData
	// udpClosed is the close report a fixture udp.mode returns.
	udpClosed control.CloseData
	// dnsResult overrides the response of dns.on/dns.off when set.
	dnsResult *control.DNSStatusData
	// engine/update are the additive status objects; nil omits the key so the
	// parsing tests can distinguish an older payload from a reported one.
	engine map[string]any
	update map[string]any
	// installResult overrides the update.install response so tests can cover
	// the service notices that mark a managed install unused.
	installResult *control.UpdateInstallData
	// macStatus/macResult/macReset drive the MAC management responses.
	macStatus map[string]any
	macResult map[string]any
	macReset  map[string]any
	// addResult overrides pool add/import counts. diagnose overrides the
	// diagnose response. ruleAddNotice/bypassAddNotice override the service
	// duplicate detection notice.
	addResult       *control.AddData
	diagnose        *control.DiagnoseData
	ruleAddNotice   string
	bypassAddNotice string
}

func newFixture() fixture {
	rows, counts := fixturePool(176)
	rules := fixtureRules(117)
	desktop := control.DesktopData{Environment: "GNOME", Supported: true, Applied: false, PreviousSet: false}
	cfg := contract.Config{
		HTTPListen: "127.0.0.1:18080", SOCKSListen: "127.0.0.1:18081", LogLevel: "info",
		Diagnostics: contract.DiagnosticsConfig{Enabled: true},
	}
	return fixture{
		status: map[string]any{
			"ready": true, "listeners_open": true, "mode": string(contract.ModeTargeted),
			"policy_version": 7, "selected_exit": "",
			"udp_mode":    string(contract.UDPModeOnBlock),
			"dns":         map[string]any{"desired": "direct", "actual": "direct", "state": "off", "resolver": "missing"},
			"listeners":   map[string]any{"http": "127.0.0.1:18080", "socks": "127.0.0.1:18081"},
			"pool":        map[string]any{"total": counts.Total, "usable": counts.Usable, "healthy": counts.Healthy, "cooling": counts.Cooling},
			"connections": map[string]any{"open": 3, "dialing": 0, "proofs": map[string]any{"confirmed": 1, "accepted": 2}},
			"diagnostics": map[string]any{"enabled": true, "queued": 1},
			"warnings":    []string{"desktop proxy is not applied"},
		},
		rules: rules,
		pool:  rows, counts: counts,
		proposals: []control.ProposalView{
			{ID: "p-route-1", Kind: contract.ProposalRoute, Destination: contract.Destination{Kind: contract.DestDomain, Host: "routed.example", Port: 443}, Status: contract.ProposalPending, ExpiresAt: time.Date(2026, 11, 25, 13, 0, 0, 0, time.UTC), Suffix: "routed.example"},
			{ID: "p-route-2", Kind: contract.ProposalRoute, Destination: contract.Destination{Kind: contract.DestDomain, Host: "other.example", Port: 443}, Status: contract.ProposalPending, Suffix: "other.example"},
			{ID: "p-unroute-1", Kind: contract.ProposalUnroute, RuleID: "r-000", Destination: contract.Destination{Kind: contract.DestDomain, Host: "rule-000.example", Port: 443}, Status: contract.ProposalPending},
			{ID: "p-accepted", Kind: contract.ProposalRoute, Destination: contract.Destination{Kind: contract.DestDomain, Host: "accepted.example", Port: 443}, Status: contract.ProposalAccepted},
			{ID: "p-expired", Kind: contract.ProposalRoute, Destination: contract.Destination{Kind: contract.DestDomain, Host: "expired.example", Port: 443}, Status: contract.ProposalExpired},
		},
		desktop: desktop,
		proxyEnv: control.EnvStateData{
			Mode: contract.ProxyEnvAuto, FollowDesktop: true,
			Keys: []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"},
			Files: []control.EnvFileData{
				{Path: "/data/env.d/90-routelatch-proxy.conf", Scope: "environment.d"},
				{Path: "/data/routelatch/env.sh", Scope: "shell"},
			},
		},
		config: cfg,
		tun: contract.TunStatus{
			Desired: false, State: contract.TunOff, DNS: contract.TunDNSDirect,
			UDP: contract.TunUDPBlocked, Helper: contract.TunHelperInstalled,
		},
		paths: control.ConfigPathData{Config: "/data/config.json", State: "/data/state.json", Socket: "/data/run/control.sock"},
		env: control.EnvData{
			HTTPProxy: "http://127.0.0.1:18080", HTTPSProxy: "http://127.0.0.1:18080",
			ALLProxy: "socks5://127.0.0.1:18081", NoProxy: "localhost,127.0.0.1,::1",
		},
		doctor: control.DoctorData{Checks: []control.Check{
			{Name: "listeners", Status: "ok", Detail: "both loopback"},
			{Name: "pool", Status: "warn", Detail: "20 cooling records"},
		}},
		backup: "/data/backups/state.json",
	}
}

func fixtureRules(n int) []control.RuleView {
	out := make([]control.RuleView, 0, n)
	// The service stores and returns approved rules newest first: the highest
	// fixture index is the newest rule and comes first.
	for i := n - 1; i >= 0; i-- {
		out = append(out, control.RuleView{
			ID: contract.RuleID(fmt.Sprintf("r-%03d", i)), Kind: contract.RuleDomain,
			Host: fmt.Sprintf("rule-%03d.example", i), Origin: contract.RuleOriginUser,
			AddedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		})
	}
	return out
}

func fixturePool(n int) ([]pool.Row, pool.Counts) {
	rows := make([]pool.Row, 0, n)
	var c pool.Counts
	for i := 0; i < n; i++ {
		status := contract.RecordUnknown
		switch {
		case i < 100:
			status = contract.RecordHealthy
		case i < 140:
			status = contract.RecordUnknown
		case i < 160:
			status = contract.RecordCooling
		case i < 170:
			status = contract.RecordUnsupported
		default:
			status = contract.RecordInvalid
		}
		rows = append(rows, pool.Row{
			ID: contract.RecordID(fmt.Sprintf("x-%036d", i)), Status: status,
			DisplayName: fmt.Sprintf("exit %03d", i), Protocol: contract.ProtocolVLESS,
			Server: "exit.example", Port: 443, Transport: contract.TransportRaw,
		})
		c.Total++
		switch status {
		case contract.RecordHealthy:
			c.Healthy++
			c.Usable++
		case contract.RecordUnknown:
			c.Unknown++
			c.Usable++
		case contract.RecordCooling:
			c.Cooling++
		case contract.RecordUnsupported:
			c.Unsupported++
		case contract.RecordInvalid:
			c.Invalid++
		}
	}
	return rows, c
}

func poolZero() pool.Counts { return pool.Counts{} }

// fixtureCaller serves the fixture over the Caller boundary and records every
// request. gate can hold a chosen op until the test releases it.
type fixtureCaller struct {
	mu        sync.Mutex
	fx        fixture
	calls     []control.Request
	transport bool
	failOp    string
	failKind  contract.ErrorKind
	failMsg   string
	gateOp    string
	gate      chan struct{}
	entered   chan struct{}
	onCall    func(control.Request)
}

func fixtureCursorOffset(cursor string) int {
	if cursor == "" || cursor == "start" {
		return 0
	}
	n := 0
	if _, err := fmt.Sscanf(cursor, "pos-%d", &n); err != nil || n < 0 {
		return 0
	}
	return n
}

func fixtureNextCursor(pos int) string {
	if pos <= 0 {
		return "start"
	}
	return fmt.Sprintf("pos-%d", pos)
}

func newFixtureCaller(fx fixture) *fixtureCaller {
	return &fixtureCaller{fx: fx}
}

func (f *fixtureCaller) Call(ctx context.Context, req control.Request) (contract.Envelope, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	transport, failOp, failKind, failMsg := f.transport, f.failOp, f.failKind, f.failMsg
	gateOp, gate, entered := f.gateOp, f.gate, f.entered
	onCall := f.onCall
	f.mu.Unlock()

	if onCall != nil {
		onCall(req)
	}
	if gate != nil && req.Op == gateOp {
		if entered != nil {
			select {
			case entered <- struct{}{}:
			default:
			}
		}
		select {
		case <-gate:
		case <-ctx.Done():
			return contract.Envelope{}, ctx.Err()
		}
	}
	if transport {
		return contract.Envelope{}, errors.New("socket: connect: no such file")
	}
	if failOp == req.Op {
		return contract.Envelope{SchemaVersion: 1, OK: false, Command: req.Op, Error: &contract.ErrorBody{Kind: failKind, Message: failMsg}}, nil
	}
	return f.serve(req)
}

func (f *fixtureCaller) serve(req control.Request) (contract.Envelope, error) {
	f.mu.Lock()
	fx := f.fx
	f.mu.Unlock()
	ok := func(data any) (contract.Envelope, error) {
		return contract.Envelope{SchemaVersion: 1, OK: true, Command: control.CommandName(req.Op), Data: data}, nil
	}
	switch req.Op {
	case control.OpStatus:
		status := make(map[string]any, len(fx.status)+1)
		for k, v := range fx.status {
			status[k] = v
		}
		if !fx.noTun {
			status["tun"] = fx.tun
		}
		if fx.engine != nil {
			status["engine"] = fx.engine
		}
		if fx.update != nil {
			status["update"] = fx.update
		}
		return ok(status)
	case control.OpTunStatus:
		return ok(fx.tun)
	case control.OpTunEnable, control.OpTunDisable:
		f.mu.Lock()
		st := f.fx.tun
		st.Desired = req.Op == control.OpTunEnable
		if st.Desired {
			st.State = contract.TunOn
		} else {
			st.State = contract.TunOff
		}
		if f.fx.tunOpResult != nil {
			st = *f.fx.tunOpResult
		}
		f.fx.tun = st
		f.mu.Unlock()
		return ok(st)
	case control.OpRulesList:
		return ok(control.RulesListData{Rules: fx.rules})
	case control.OpBypassList:
		return ok(control.BypassListData{Bypass: fx.bypass})
	case control.OpPoolList:
		limit, offset := req.Limit, req.Offset
		if limit <= 0 {
			limit = 100
		}
		if offset < 0 {
			offset = 0
		}
		if offset > len(fx.pool) {
			offset = len(fx.pool)
		}
		end := offset + limit
		if end > len(fx.pool) {
			end = len(fx.pool)
		}
		return ok(control.PoolListData{Records: fx.pool[offset:end], Counts: fx.counts, Truncated: end < len(fx.pool)})
	case control.OpProposalsList:
		return ok(control.ProposalsData{Proposals: fx.proposals, RejectedPermanently: fx.rejected})
	case control.OpPoolSources:
		return ok(control.PoolSourcesData{Sources: fx.sources})
	case control.OpRulesAdd:
		if fx.ruleAddNotice != "" {
			return ok(control.RuleAddData{Notice: fx.ruleAddNotice})
		}
		f.mu.Lock()
		rule := control.RuleView{
			ID: contract.RuleID(fmt.Sprintf("r-new-%d", len(f.fx.rules))), Kind: contract.RuleKind(req.RuleKind),
			Host: req.Input, Origin: contract.RuleOriginUser,
		}
		if rule.Kind == contract.RuleIP {
			rule.Host = ""
			rule.Addr = req.Input
		}
		if rule.Kind == contract.RuleCIDR {
			rule.Host = ""
			rule.Prefix = req.Input
		}
		f.fx.rules = append([]control.RuleView{rule}, f.fx.rules...)
		f.mu.Unlock()
		return ok(control.RuleAddData{Rule: rule, Normalized: req.Input})
	case control.OpBypassAdd:
		if fx.bypassAddNotice != "" {
			return ok(control.BypassAddData{Notice: fx.bypassAddNotice})
		}
		f.mu.Lock()
		rule := control.RuleView{
			ID: contract.RuleID(fmt.Sprintf("b-new-%d", len(f.fx.bypass))), Kind: contract.RuleKind(req.RuleKind),
			Host: req.Input, Origin: contract.RuleOriginUser,
		}
		if rule.Kind == contract.RuleIP {
			rule.Host = ""
			rule.Addr = req.Input
		}
		if rule.Kind == contract.RuleCIDR {
			rule.Host = ""
			rule.Prefix = req.Input
		}
		f.fx.bypass = append([]control.RuleView{rule}, f.fx.bypass...)
		f.mu.Unlock()
		return ok(control.BypassAddData{Bypass: rule, Normalized: req.Input})
	case control.OpPoolAdd:
		if fx.addResult != nil {
			data := *fx.addResult
			data.SourceID = contract.SourceID("s-added")
			return ok(data)
		}
		return ok(control.AddData{SourceID: "s-added", Records: control.RecordCounts{Valid: 2, Invalid: 1}})
	case control.OpImport:
		if fx.addResult != nil {
			data := *fx.addResult
			data.SourceID = contract.SourceID("s-imported")
			return ok(data)
		}
		return ok(control.AddData{SourceID: "s-imported", Records: control.RecordCounts{Valid: 3, Unsupported: 1}})
	case control.OpPoolRepoint:
		return ok(control.PoolRepointData{SourceID: contract.SourceID(req.SourceID), Kind: contract.SourceFile, Records: 4})
	case control.OpPoolRemoveSource:
		return ok(control.PoolSourceRemoveData{Removed: contract.SourceID(req.SourceID), RecordsRemoved: 2})
	case control.OpDiagnose:
		if fx.diagnose != nil {
			return ok(*fx.diagnose)
		}
		return ok(control.DiagnoseData{
			Kind: "direct", Eligible: true,
			Attempts: []control.AttemptView{{Kind: contract.ProbeDirectTLS, Outcome: contract.OutcomeSuccess}, {Kind: contract.ProbeDirectHTTP, Outcome: contract.OutcomeSuccess}},
		})
	case control.OpRestore:
		return ok(control.RestoreData{Mode: contract.ModeTargeted, PolicyVersion: 8})
	case control.OpDesktopStatus:
		return ok(fx.desktop)
	case control.OpConfigGet:
		return ok(control.ConfigData{Path: fx.paths.Config, Values: fx.config})
	case control.OpConfigSet:
		f.mu.Lock()
		cfg := f.fx.config
		switch req.Key {
		case "updates.check":
			enabled := req.Value == "on"
			cfg.Updates.Check = &enabled
		case "updates.auto_install":
			cfg.Updates.AutoInstall = req.Value == "on"
		case "privacy.tls_fragment":
			cfg.TLSFragment = req.Value == "on"
		case "udp_failover":
			cfg.UDPFailover = req.Value == "on"
		case "diagnostics.enabled":
			cfg.Diagnostics.Enabled = req.Value == "true"
		case "diagnostics.queue_limit":
			_, _ = fmt.Sscanf(req.Value, "%d", &cfg.Diagnostics.QueueLimit)
		case "diagnostics.max_concurrent":
			_, _ = fmt.Sscanf(req.Value, "%d", &cfg.Diagnostics.MaxConcurrent)
		case "diagnostics.retention_days":
			_, _ = fmt.Sscanf(req.Value, "%d", &cfg.Diagnostics.RetentionDays)
		case "log_level":
			switch req.Value {
			case "debug", "info", "warning", "error", "none":
				cfg.LogLevel = req.Value
			default:
				f.mu.Unlock()
				return contract.Envelope{SchemaVersion: 1, OK: false, Command: req.Op,
					Error: &contract.ErrorBody{Kind: contract.InvalidDestination, Message: "bad log level"}}, nil
			}
		case "http_listen":
			cfg.HTTPListen = req.Value
		case "socks_listen":
			cfg.SOCKSListen = req.Value
		case "probes.targets":
			cfg.Probes.Targets = nil
			if strings.TrimSpace(req.Value) != "" {
				for _, raw := range strings.Split(req.Value, ",") {
					if t := strings.TrimSpace(raw); t != "" {
						cfg.Probes.Targets = append(cfg.Probes.Targets, t)
					}
				}
			}
		case "probes.timeout_ms":
			_, _ = fmt.Sscanf(req.Value, "%d", &cfg.Probes.TimeoutMS)
		case "probes.cooldown_base":
			_, _ = fmt.Sscanf(req.Value, "%d", &cfg.Probes.CooldownBase)
		case "probes.cooldown_max":
			_, _ = fmt.Sscanf(req.Value, "%d", &cfg.Probes.CooldownMax)
		case "dns.resolver":
			cfg.DNSResolver = req.Value
			if f.fx.status == nil {
				f.fx.status = map[string]any{}
			}
			dns := fixtureDNSStatus(f.fx.status)
			if req.Value != "" {
				dns.Resolver = contract.DNSResolverConfigured
			} else {
				dns.Resolver = contract.DNSResolverMissing
			}
			raw, _ := json.Marshal(dns)
			var obj map[string]any
			_ = json.Unmarshal(raw, &obj)
			f.fx.status["dns"] = obj
		case "dns.resolver_server_name":
			cfg.DNSResolverServerName = req.Value
		default:
			f.mu.Unlock()
			return contract.Envelope{SchemaVersion: 1, OK: false, Command: req.Op,
				Error: &contract.ErrorBody{Kind: contract.Unsupported, Message: "unexpected config key"}}, nil
		}
		f.fx.config = cfg
		f.mu.Unlock()
		return ok(control.ConfigData{Path: fx.paths.Config, Values: cfg})
	case control.OpUpdateCheck:
		f.mu.Lock()
		upd := f.fx.update
		f.mu.Unlock()
		if upd == nil {
			upd = map[string]any{"enabled": true, "auto_install": false, "checking": false}
		}
		raw, _ := json.Marshal(upd)
		var data control.UpdateStatusData
		_ = json.Unmarshal(raw, &data)
		return ok(data)
	case control.OpUpdateInstall:
		eng := updateEngineXray
		if req.ID != "" {
			eng = req.ID
		}
		if fx.installResult != nil {
			return ok(*fx.installResult)
		}
		return ok(control.UpdateInstallData{Engine: update.Engine(eng), Installed: true, Version: "26.12.1", Notice: "restart required"})
	case control.OpMACStatus:
		if fx.macStatus != nil {
			return ok(fx.macStatus)
		}
		return ok(map[string]any{
			"target":             map[string]any{"name": "home", "kind": "ethernet", "device": "eth0"},
			"live_mac":           "02:00:00:00:00:01",
			"permanent_mac":      "00:11:22:33:44:55",
			"can_modify":         true,
			"profile_cloned_mac": "stable",
		})
	case control.OpMACApply, control.OpMACRevert:
		if fx.macResult != nil {
			return ok(fx.macResult)
		}
		return ok(map[string]any{"changed": true, "live_verified": true})
	case control.OpMACReset:
		if fx.macReset != nil {
			return ok(fx.macReset)
		}
		return ok(map[string]any{"present": true})
	case control.OpConfigPath:
		return ok(fx.paths)
	case control.OpEnv:
		return ok(fx.env)
	case control.OpEnvStatus:
		return ok(fx.proxyEnv)
	case control.OpEnvSocks:
		f.mu.Lock()
		f.fx.proxyEnv.SOCKS = req.SOCKS == "on"
		data := f.fx.proxyEnv
		f.mu.Unlock()
		return ok(data)
	case control.OpEnvSet:
		mode, valid := contract.ParseProxyEnvMode(req.Mode)
		if !valid {
			return contract.Envelope{SchemaVersion: 1, OK: false, Command: req.Op,
				Error: &contract.ErrorBody{Kind: contract.InvalidDestination, Message: "env mode must be auto, on or off"}}, nil
		}
		f.mu.Lock()
		f.fx.proxyEnv.Mode = mode
		f.fx.proxyEnv.FollowDesktop = mode == contract.ProxyEnvAuto
		data := f.fx.proxyEnv
		f.mu.Unlock()
		return ok(data)
	case control.OpRulesSetKind:
		kind := contract.RuleKind(req.RuleKind)
		if kind != contract.RuleDomain && kind != contract.RuleDomainSuffix {
			return contract.Envelope{SchemaVersion: 1, OK: false, Command: req.Op,
				Error: &contract.ErrorBody{Kind: contract.InvalidDestination, Message: "rule kind must be exact or suffix"}}, nil
		}
		f.mu.Lock()
		var rule control.RuleView
		for i := range f.fx.rules {
			if string(f.fx.rules[i].ID) == req.ID {
				f.fx.rules[i].Kind = kind
				rule = f.fx.rules[i]
				break
			}
		}
		f.mu.Unlock()
		if rule.ID == "" {
			return contract.Envelope{SchemaVersion: 1, OK: false, Command: req.Op,
				Error: &contract.ErrorBody{Kind: contract.NotFound, Message: "rule not found"}}, nil
		}
		return ok(control.RuleSetKindData{Rule: rule, Normalized: rule.Host})
	case control.OpDoctor:
		return ok(fx.doctor)
	case control.OpMode:
		return ok(control.ModeData{Mode: contract.Mode(req.Mode)})
	case control.OpUDPMode:
		mode, valid := contract.ParseUDPMode(req.Mode)
		if !valid {
			return contract.Envelope{SchemaVersion: 1, OK: false, Command: req.Op,
				Error: &contract.ErrorBody{Kind: contract.InvalidDestination, Message: "udp mode must be off, on-block or on-fallback"}}, nil
		}
		f.mu.Lock()
		if f.fx.status == nil {
			f.fx.status = map[string]any{}
		}
		f.fx.status["udp_mode"] = string(mode)
		closed := f.fx.udpClosed
		f.mu.Unlock()
		return ok(control.UDPModeData{UDPMode: mode, Closed: closed})
	case control.OpDNSStatus:
		f.mu.Lock()
		fx := f.fx
		f.mu.Unlock()
		st := fixtureDNSStatus(fx.status)
		return ok(control.DNSStatusData{DNS: st, Warnings: fixtureDNSWarnings(fx.status, fx.tun, st)})
	case control.OpDNSOn, control.OpDNSOff:
		f.mu.Lock()
		if f.fx.dnsResult != nil {
			data := *f.fx.dnsResult
			f.mu.Unlock()
			return ok(data)
		}
		st := fixtureDNSStatus(f.fx.status)
		if req.Op == control.OpDNSOn {
			st.Desired = contract.DNSModePool
			stopped := f.fx.status["mode"] == string(contract.ModeStopped)
			switch {
			case stopped || f.fx.tun.State != contract.TunOn:
				st.Actual, st.State = contract.DNSActualDirect, contract.DNSStateOff
			case f.fx.tun.DNS == contract.TunDNSPool:
				st.Actual, st.State = contract.DNSActualPool, contract.DNSStateApplied
			default:
				st.Actual, st.State = contract.DNSActualDirect, contract.DNSStateMismatch
			}
		} else {
			st.Desired, st.Actual, st.State = contract.DNSModeDirect, contract.DNSActualDirect, contract.DNSStateOff
		}
		st = contract.NormalizeDNSStatus(st)
		raw, _ := json.Marshal(st)
		var obj map[string]any
		_ = json.Unmarshal(raw, &obj)
		if f.fx.status == nil {
			f.fx.status = map[string]any{}
		}
		f.fx.status["dns"] = obj
		f.fx.tun.DNS = contract.TunDNSModeForActual(st.Actual)
		warntext := fixtureDNSWarnings(f.fx.status, f.fx.tun, st)
		f.mu.Unlock()
		return ok(control.DNSStatusData{DNS: st, Warnings: warntext})
	case control.OpProposalsClear:
		return ok(control.ProposalStatusData{Cleared: 2})
	case control.OpProposalsClearAll:
		return ok(control.ProposalStatusData{Cleared: 5})
	case control.OpRulesRemove:
		return ok(control.RuleRemoveData{Removed: contract.RuleID(req.ID), Closed: 1})
	case control.OpPoolRemove:
		return ok(control.PoolRemoveData{Removed: contract.RecordID(req.ID), Closed: 0})
	case control.OpPoolTest:
		if req.Input != "" {
			return ok(control.PoolTestData{
				Results:   []control.ProbeTestResult{{Exit: "x-target", Outcome: contract.OutcomeSuccess}},
				Truncated: fx.poolTestTruncated,
			})
		}
		if req.ID != "" {
			return ok(control.PoolTestData{
				Results:   []control.ProbeTestResult{{Exit: contract.ExitID(req.ID), Outcome: contract.OutcomeSuccess}},
				Truncated: fx.poolTestTruncated,
			})
		}
		if fx.poolTestStuck && req.Cursor != "" {
			return ok(control.PoolTestData{NextCursor: req.Cursor})
		}
		offset := fixtureCursorOffset(req.Cursor)
		if offset > len(fx.pool) {
			offset = len(fx.pool)
		}
		limit := req.Limit
		if fx.poolTestBatch > 0 && (limit <= 0 || limit > fx.poolTestBatch) {
			limit = fx.poolTestBatch
		}
		end := len(fx.pool)
		if limit > 0 && offset+limit < end {
			end = offset + limit
		}
		var results []control.ProbeTestResult
		for i := offset; i < end; i++ {
			outcome := contract.OutcomeSuccess
			if fx.scanOutcome != nil {
				outcome = *fx.scanOutcome
			}
			results = append(results, control.ProbeTestResult{
				Exit: contract.ExitID(fx.pool[i].ID), Outcome: outcome,
			})
		}
		if fx.poolTestTruncated {
			if len(results) > 1 {
				results = results[:1]
			}
			return ok(control.PoolTestData{Results: results, Truncated: true})
		}
		nextCursor := ""
		if end < len(fx.pool) {
			nextCursor = fixtureNextCursor(end)
		}
		return ok(control.PoolTestData{Results: results, NextCursor: nextCursor, Truncated: nextCursor != ""})
	case control.OpPoolScan:
		if fx.scanStuck {
			return ok(control.PoolScanData{
				Tested: 0, Total: len(fx.pool), Next: 0,
				NextCursor: req.Cursor, Truncated: true,
			})
		}
		limit := req.Limit
		if limit <= 0 || limit > contract.PoolScanBatch {
			limit = contract.PoolScanBatch
		}
		if fx.scanBatch > 0 && limit > fx.scanBatch {
			limit = fx.scanBatch
		}
		offset := fixtureCursorOffset(req.Cursor)
		if fx.scanLegacy {
			offset = req.Offset
			if offset < 0 {
				offset = 0
			}
		}
		if offset > len(fx.pool) {
			offset = len(fx.pool)
		}
		end := offset + limit
		if end > len(fx.pool) {
			end = len(fx.pool)
		}
		next := end
		if next >= len(fx.pool) {
			next = -1
		}
		nextCursor := ""
		if !fx.scanLegacy && next >= 0 {
			nextCursor = fixtureNextCursor(next)
		}
		var results []control.ProbeTestResult
		if fx.scanOutcome != nil {
			for i := offset; i < end; i++ {
				results = append(results, control.ProbeTestResult{
					Exit: contract.ExitID(fx.pool[i].ID), Outcome: *fx.scanOutcome,
				})
			}
		}
		tested := end - offset
		if fx.scanTested != nil {
			tested = *fx.scanTested
		}
		truncated := nextCursor != "" || (fx.scanLegacy && next >= 0)
		if fx.scanTruncated {
			next = -1
			nextCursor = ""
			truncated = true
		}
		return ok(control.PoolScanData{Tested: tested, Skipped: fx.scanSkipped, Total: len(fx.pool), Next: next, NextCursor: nextCursor, Truncated: truncated, Results: results})
	case control.OpDesktopSet, control.OpDesktopRestore:
		data := fx.desktop
		data.Applied = req.Op == control.OpDesktopSet
		return ok(data)
	case control.OpDesktopClear:
		f.mu.Lock()
		if override := f.fx.clearResult; override != nil {
			data := *override
			f.mu.Unlock()
			return ok(data)
		}
		data := f.fx.desktop
		data.Cleared = true
		data.Applied = true
		f.fx.desktop = data
		f.mu.Unlock()
		return ok(data)
	case control.OpBackup:
		return ok(control.BackupData{Ref: contract.BackupRef{Path: fx.backup, SchemaVersion: 1}})
	case control.OpPoolRefresh, control.OpPoolSelect, control.OpPoolRerank,
		control.OpProposalsAccept, control.OpProposalsReject, control.OpProposalsUnreject, control.OpProposalsRecheck:
		return ok(map[string]any{})
	default:
		return contract.Envelope{SchemaVersion: 1, OK: false, Command: req.Op,
			Error: &contract.ErrorBody{Kind: contract.Unsupported, Message: "unexpected test op"}}, nil
	}
}

func fixtureDNSStatus(status map[string]any) contract.DNSStatus {
	if status == nil {
		return contract.DNSStatus{}
	}
	raw, ok := status["dns"]
	if !ok || raw == nil {
		return contract.DNSStatus{}
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return contract.DNSStatus{}
	}
	var st contract.DNSStatus
	if json.Unmarshal(b, &st) != nil {
		return contract.DNSStatus{}
	}
	return st
}

func fixtureDNSWarnings(status map[string]any, tun contract.TunStatus, st contract.DNSStatus) []string {
	set := map[contract.DNSWarning]bool{}
	add := func(list []string) {
		for _, raw := range list {
			if w := contract.DNSWarning(raw); w.Valid() {
				set[w] = true
			}
		}
	}
	if status != nil {
		switch list := status["warnings"].(type) {
		case []string:
			add(list)
		case []any:
			for _, item := range list {
				if raw, ok := item.(string); ok {
					add([]string{raw})
				}
			}
		}
	}
	if st.Desired == contract.DNSModePool {
		stopped := status != nil && status["mode"] == string(contract.ModeStopped)
		if stopped || tun.State != contract.TunOn {
			set[contract.DNSWarningPoolRequiresTun] = true
		} else if st.Actual == contract.DNSActualUnavailable {
			set[contract.DNSWarningPoolUnavailable] = true
		}
		if st.State == contract.DNSStateMismatch {
			set[contract.DNSWarningPoolModeMismatch] = true
		}
	}
	out := []string{}
	for _, w := range contract.DNSWarnings() {
		if set[w] {
			out = append(out, string(w))
		}
	}
	return out
}

func (f *fixtureCaller) requests() []control.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]control.Request(nil), f.calls...)
}

func (f *fixtureCaller) countOp(op string) int {
	n := 0
	for _, req := range f.requests() {
		if req.Op == op {
			n++
		}
	}
	return n
}

func (f *fixtureCaller) setTransport(v bool) {
	f.mu.Lock()
	f.transport = v
	f.mu.Unlock()
}

func (f *fixtureCaller) setFail(op string, kind contract.ErrorKind, msg string) {
	f.mu.Lock()
	f.failOp, f.failKind, f.failMsg = op, kind, msg
	f.mu.Unlock()
}

func (f *fixtureCaller) setDesktop(d control.DesktopData) {
	f.mu.Lock()
	f.fx.desktop = d
	f.mu.Unlock()
}

func (f *fixtureCaller) setTun(st contract.TunStatus) {
	f.mu.Lock()
	f.fx.tun = st
	f.mu.Unlock()
}

func (f *fixtureCaller) setProxyEnv(e control.EnvStateData) {
	f.mu.Lock()
	f.fx.proxyEnv = e
	f.mu.Unlock()
}

func (f *fixtureCaller) setProposals(p []control.ProposalView) {
	f.mu.Lock()
	f.fx.proposals = p
	f.mu.Unlock()
}

func (f *fixtureCaller) setRejected(r []control.RejectedProposalView) {
	f.mu.Lock()
	f.fx.rejected = r
	f.mu.Unlock()
}

// setPendingProposalSignal sets the additive status diagnostics count. Passing
// nil removes the key to model an older service that never reported it.
func (f *fixtureCaller) setPendingProposalSignal(count *int) {
	f.mu.Lock()
	diag := map[string]any{"enabled": true, "queued": 0}
	if count != nil {
		diag["pending_proposals"] = *count
	}
	next := make(map[string]any, len(f.fx.status))
	for k, v := range f.fx.status {
		next[k] = v
	}
	next["diagnostics"] = diag
	f.fx.status = next
	f.mu.Unlock()
}

// setStatusField changes one status key so a test can exercise additive
// status fields (pool.alert, pool.active_exit) without a second fixture.
func (f *fixtureCaller) setStatusField(key string, value any) {
	f.mu.Lock()
	if f.fx.status == nil {
		f.fx.status = map[string]any{}
	}
	f.fx.status[key] = value
	f.mu.Unlock()
}

func (f *fixtureCaller) gateOn(op string) (entered chan struct{}, release func()) {
	gate := make(chan struct{})
	entered = make(chan struct{}, 1)
	f.mu.Lock()
	f.gateOp, f.gate, f.entered = op, gate, entered
	f.mu.Unlock()
	var once sync.Once
	return entered, func() { once.Do(func() { close(gate) }) }
}

type controllerSetup struct {
	ctl      *Controller
	caller   *fixtureCaller
	clock    *fakeClock
	notifier *fakeNotifier
	life     *fakeLifecycle
	auto     *fakeAutostart
}

func newSetup(t *testing.T, fx fixture, mutate func(*Options)) *controllerSetup {
	t.Helper()
	caller := newFixtureCaller(fx)
	clock := newFakeClock()
	notifier := &fakeNotifier{}
	life := newFakeLifecycle()
	auto := &fakeAutostart{status: autostart.Status{Enabled: false, Managed: false, TrayAvailable: true, PIDFDAvailable: true}}
	opts := Options{
		Caller: caller, Lifecycle: life, Notifier: notifier, Autostart: auto,
		Paths: Paths{Config: "/data/config.json", State: "/data/state.json", Socket: "/data/run/control.sock", Log: "/data/log/routelatch.log"},
		Now:   clock.Now,
	}
	if mutate != nil {
		mutate(&opts)
	}
	ctl, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := ctl.RefreshAll(context.Background()); err != nil {
		t.Fatalf("RefreshAll: %v", err)
	}
	return &controllerSetup{ctl: ctl, caller: caller, clock: clock, notifier: notifier, life: life, auto: auto}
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

func walk(n Node, fn func(Node)) {
	fn(n)
	for _, child := range n.Children {
		walk(child, fn)
	}
}

func findNode(root Node, key string) (Node, bool) {
	var found Node
	ok := false
	walk(root, func(n Node) {
		if !ok && n.Key == key {
			found, ok = n, true
		}
	})
	return found, ok
}

func allLabels(root Node) []string {
	var out []string
	walk(root, func(n Node) { out = append(out, n.Label) })
	return out
}

func containsControl(s string) bool {
	for _, r := range s {
		if r == 0x1b || r == 0x9b || r == 0x07 || r == 0x0d || r == 0x0a || r == 0x08 ||
			(r >= 0x00 && r <= 0x1f) || (r >= 0x80 && r <= 0x9f) ||
			(r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) ||
			r == 0x200e || r == 0x200f || r == 0x061c {
			return true
		}
	}
	return false
}

// ---------- in-process management server ----------

type serverHandler struct {
	caller *fixtureCaller
}

func (h serverHandler) Handle(ctx context.Context, req control.Request) (any, error) {
	// Use the same fixture switch but return data or an error for EnvelopeFor.
	env, err := h.caller.Call(ctx, req)
	if err != nil {
		return nil, err
	}
	if !env.OK {
		return nil, &contract.Failure{Kind: env.Error.Kind, Path: contract.PathLocal, Op: req.Op, Message: env.Error.Message}
	}
	return env.Data, nil
}

func startServer(t *testing.T, caller *fixtureCaller) *control.Client {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rlui")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	srv, err := control.NewServer(control.ServerOptions{
		Path: filepath.Join(dir, "control.sock"), Handler: serverHandler{caller: caller}, AllowStale: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return &control.Client{Path: srv.Path()}
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }

func controlStringContains(s, sub string) bool { return strings.Contains(s, sub) }
