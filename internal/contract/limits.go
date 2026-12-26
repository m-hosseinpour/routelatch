package contract

import "time"

// Numeric contract. Every value here is derivable from the T1 measurements or
// is an explicit product bound; docs/contracts.md §3.4, §5.6, §6.4 and §11.8
// cite the same numbers, and a change here is a contract change.
//
// T1 reference points (spike/xray/FINDINGS.md, spike/frontend/FINDINGS.md):
//   - core.Dial returns nil in 22.7–33.8µs; a live destination is contacted
//     ~502ms later (VLESS) or ~103ms later (Trojan); a dead exit also returns
//     nil, so a dial return is not readiness.
//   - Our close/cancel unblocks the caller in 2.4–3.0ms (pending dial 2.34ms,
//     working conn 2.98ms).
//   - The destination observes EOF ~1.001s after close under the exit's
//     default policy and 2.5–3.0ms when the exit has a fast policy; the exit's
//     policy is outside our control for public exits.
//   - Transport failures surface through the tracked-error channel (exit
//     refused at 2.006s, caller deadline at 401ms); destination failures on
//     VLESS/Trojan collapse to EOF and are not attributable.
const (
	// ConnectFailoverExits is the total number of exits one HTTP CONNECT may
	// try before the destination's first byte decides the tunnel. It is two
	// retries after the first exit (docs/contracts.md §2.2, §3.4).
	ConnectFailoverExits = 3
	// ConnectReplayBufferBytes bounds the client bytes kept for replay while a
	// CONNECT waits for the destination's first byte. At the cap, replay stops
	// and the current exit is committed: retrying would require dropping bytes
	// the client already sent (docs/contracts.md §2.2).
	ConnectReplayBufferBytes = 64 << 10

	// PoolDialDeadline bounds one blocking pool dial. It is a real handshake
	// bound only for the owned SOCKS5 adapter, which must finish greeting,
	// authentication and CONNECT before returning. The pinned core has no
	// observable dial phase: core.Dial returns before the exit is contacted, so
	// a stuck core session is classified later, in the tunnel stage, as Timeout
	// or DestinationUnconfirmed (docs/contracts.md §2.1, §3).
	PoolDialDeadline = 10 * time.Second
	// DirectDialDeadline bounds one direct dial.
	DirectDialDeadline = 10 * time.Second
	// DirectTLSStallWindow is how long a direct HTTPS tunnel may stay without a
	// destination byte after the client's TLS record before the frontend
	// submits a diagnostic candidate. It is an observation only: it never
	// closes, delays or writes to the user's tunnel (docs/contracts.md §2.2,
	// §3.5, D61).
	DirectTLSStallWindow = 10 * time.Second
	// DiagnosticProbeAttempts bounds the independent probe rounds one
	// automatic failure-triggered diagnostic job may run before deciding the
	// trigger was not reproduced (D81).
	DiagnosticProbeAttempts = 3
	// DiagnosticProbeRetryDelay is the pause between those bounded rounds.
	DiagnosticProbeRetryDelay = 1 * time.Second
	// ObservedFailureCoalesce merges a burst of user-observed direct timeouts
	// for one destination into one observation (D81).
	ObservedFailureCoalesce = 5 * time.Second
	// ObservedFailureWindow is the rolling window for repeated observations.
	ObservedFailureWindow = 10 * time.Minute
	// ObservedFailureThreshold is the number of separate observed timeout
	// episodes that becomes observation evidence when independent probes do
	// not reproduce the failure (D81).
	ObservedFailureThreshold = 2
	// ObservedFailureMaxEntries bounds the in-memory observation table (D21).
	ObservedFailureMaxEntries = 64
	// LocalCloseDeadline is the acceptance bound for our own side of a mode
	// switch: client conn closed, upstream conn closed, dial context canceled.
	// Measured 2.4–3.0ms; the bound leaves an order of magnitude of headroom.
	LocalCloseDeadline = 50 * time.Millisecond
	// PendingDialCancelDeadline is the acceptance bound for canceling a dial
	// that never completed. Measured 2.34–2.80ms.
	PendingDialCancelDeadline = 50 * time.Millisecond
	// ExitObserveDefaultPolicy is the observed upper bound at which a
	// destination sees the exit-side EOF after our close, when the exit keeps
	// its default policy. It is a documented expectation, not a guarantee we
	// can enforce on a public exit.
	ExitObserveDefaultPolicy = 1500 * time.Millisecond
	// ExitObserveFastPolicy is the acceptance bound used in tests when the
	// exit policy is fast; the measurement was 2.46–3.07ms, and this bound is
	// deliberately loose because it is informational only.
	ExitObserveFastPolicy = 20 * time.Millisecond

	// ProbeTimeout bounds one probe overall, including a pool dial and the
	// first-byte wait.
	ProbeTimeout = 20 * time.Second
	// ProbeFirstByte bounds the wait for the first downlink byte, or for a
	// tls:// target for the handshake to finish, after a probe dial succeeded.
	// It applies only to egress probes; it is never a read deadline on a user
	// tunnel, so idle SSH/WebSocket sessions are not cut.
	ProbeFirstByte = 8 * time.Second
	// HealthProbeInterval is the automatic health sweep in targeted and
	// all-proxy modes. With an egress target the sweep is egress-first and may
	// contact only the configured targets; without one it keeps the previous
	// transport-only rotation.
	HealthProbeInterval = 10 * time.Minute
	// HealthReverifyInterval is the minimum age of the last positive egress
	// sample before an already-healthy exit is checked again. Fresh positive
	// evidence (a probe or real usage) resets the age.
	HealthReverifyInterval = 15 * time.Minute
	// HealthVerificationFailures is the number of consecutive automatic
	// egress checks that produced no positive evidence before a healthy exit
	// is demoted to unknown. It is deliberately not a cooling failure: a
	// destination-side TLS/stream error is not exit-transport evidence. An
	// attributable exit failure still cools through the existing rules.
	HealthVerificationFailures = 2
	// HealthUrgentBatch bounds one fast-replenish batch. Healthy has no cap:
	// the periodic sweep continues promoting every probeable record and the
	// 30s loop adds a small batch whenever a non-healthy record is available.
	// It uses the shared health semaphore, so it cannot add concurrency.
	HealthUrgentBatch = 4
	// HealthCycleBudget bounds how long one rotation cycle starts new probes.
	// Half the interval leaves a full ProbeTimeout for the last in-flight
	// probe, so a slow cycle cannot overrun and stack the next one.
	HealthCycleBudget = 5 * time.Minute
	// HealthProbeBatch bounds one automatic transport-probe rotation. It is
	// deliberately larger than the manual pool-test cap so a new or changed
	// pool is seen within one or two cycles; unseen and least-recently checked
	// exits are selected first (docs/contracts.md §6.3, §6.4).
	HealthProbeBatch = 100
	// PoolScanBatch bounds one `pool.scan` management call. The tray's full
	// check calls it repeatedly with the returned cursor until every exit has
	// been checked; a single call may stop earlier at PoolScanBudget.
	PoolScanBatch = 100
	// PoolScanBudget bounds the probe work in one `pool.scan` call so a large
	// pool cannot exceed the management socket deadline.
	PoolScanBudget = 8 * time.Minute
	// PoolTestBudget bounds one resumable `pool test` slice. `pool test` has no
	// exit cap, so a slice stops before the 10-minute request deadline, commits
	// its completed measurements with a still-valid context. Cursors are
	// encoded as NextCursor tokens; callers resume from the returned token
	// until the batch completes.
	PoolTestBudget = 8 * time.Minute
	// ProbeCooldownBase is the first cooldown after a transport-level failure.
	ProbeCooldownBase = 60 * time.Second
	// ProbeCooldownMax caps exponential cooldown.
	ProbeCooldownMax = 15 * time.Minute
	// ProbeCooldownFailures is the consecutive-failure count that reaches the
	// cap; a success resets the counter.
	ProbeCooldownFailures = 4
	// HealthSamplesPerExit and HealthRetention bound the prober's in-memory
	// sample ring, not the persisted state: ExitHealth is the only health
	// summary that survives a restart (docs/contracts.md §6.4).
	HealthSamplesPerExit = 200
	HealthRetention      = 7 * 24 * time.Hour
	// ProposalRetention bounds how long an unanswered proposal stays visible
	// in the in-memory registry; proposals are never persisted (D21).
	ProposalRetention = 30 * 24 * time.Hour
	// SwitchMinDwell prevents flapping between near-equal exits (D16).
	SwitchMinDwell = 5 * time.Minute
	// SwitchMinImprovement is the relative latency gain a candidate must show
	// over the current exit before a switch is allowed.
	SwitchMinImprovement = 0.20
	// SwitchMinSamples is the number of successful samples a candidate needs.
	SwitchMinSamples = 2
	// EWMAAlpha weights the newest latency sample.
	EWMAAlpha = 0.30
	// PoolTestQuickExits is the fixed quick batch the tray offers next to the
	// full test. `pool test` without --limit checks every usable exit; the
	// caller asks for a smaller batch explicitly.
	PoolTestQuickExits = 20

	// Subscription limits (§5.6).
	MaxSourceBytes       = 4 << 20 // 4 MiB
	SourceConnectTimeout = 10 * time.Second
	SourceTotalTimeout   = 30 * time.Second
	SourceMaxRedirects   = 3
	MaxRecordsPerSource  = 2000

	// Management surface limits (§4.6).
	MaxManagementRequest  = 64 << 10 // one JSON request line
	MaxManagementResponse = 4 << 20  // one JSON response line; a 2000-record list fits
	MaxNodeNameRunes      = 120

	// UDP pilot limits (§11.8). These are default product bounds; changing one
	// needs a contract change and matching evidence. A larger datagram than the
	// pool-path payload cap is retried directly in on-fallback (bounded by the
	// direct MTU) and dropped with blocked_payload in on-block.
	UDPPayloadIPv4 = 1472 // MTU 1500 minus IPv4/UDP headers
	UDPPayloadIPv6 = 1452 // MTU 1500 minus IPv6/UDP headers
	// UDPFlowQueueDepth is the per-flow datagram queue. Overflow drops and is
	// counted without a destination.
	UDPFlowQueueDepth = 64
	// MaxUDPFlows bounds the engine's in-memory flow table.
	MaxUDPFlows = 2048
	// MaxUDPFlowsPerAssociation bounds flows under one SOCKS UDP association.
	MaxUDPFlowsPerAssociation = 256
	// MaxUDPAssociationsPerPeer bounds associations from one TCP peer. There is
	// deliberately no per-IP cap that would throttle the TUN path.
	MaxUDPAssociationsPerPeer = 512
	// UDPFlowIdleTimeout expires an idle flow.
	UDPFlowIdleTimeout = 120 * time.Second
	// UDPCapabilityCacheEntries and UDPCapabilityCacheTTL bound the in-memory
	// per-exit capability cache keyed by exit+port. Only definitive
	// protocol/feature rejection creates an entry; ambiguous timeouts do not.
	UDPCapabilityCacheEntries = 256
	UDPCapabilityCacheTTL     = 30 * time.Minute
)
