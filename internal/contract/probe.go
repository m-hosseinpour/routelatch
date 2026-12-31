package contract

import (
	"context"
	"time"
)

// ProbeKind is one measurement. The set is deliberately small: a probe either
// measures reachability of an exit or of one destination, and it never sends
// the user's request (D09).
type ProbeKind string

const (
	// ProbeTransport measures the exit endpoint only: TCP connect, then TLS
	// (with verification or configured pin) for TLS-shaped transports. It
	// sends no destination traffic and is the only kind allowed while the
	// service is in all-direct mode.
	ProbeTransport ProbeKind = "transport"
	// ProbeEgress dials one configured ProbeConfig target through the exit and
	// either waits for the first downlink byte (host:port) or completes a TLS
	// handshake (tls://host:port). It is the only honest proof that an exit
	// passed traffic, because a nil pool dial proves nothing (T1).
	ProbeEgress ProbeKind = "egress"
	// ProbeDirectTCP connects directly to the destination. It never sends
	// application bytes and never replays the failed request.
	ProbeDirectTCP ProbeKind = "direct_tcp"
	// ProbeDirectTLS performs a direct TLS handshake with SNI set to the
	// hostname and full certificate verification (D09). It is never used for
	// an IP literal without a name.
	ProbeDirectTLS ProbeKind = "direct_tls"
	// ProbeDirectHTTP performs the same verified direct TLS handshake and then
	// sends fixed minimal GET requests, following at most three eligible
	// HTTPS:443 redirects with fresh TLS per hop (D93). It never replays the
	// user request and carries no cookie, auth, query, fragment or body; the
	// final HTTP status or a TLS-stage transport interruption is measured
	// (D85, D86).
	ProbeDirectHTTP ProbeKind = "direct_http"
	// ProbePoolHTTP sends the same fixed minimal GET requests and bounded
	// redirect chain through the currently selected pool exit to confirm that
	// the destination is accessible there. It is read-only for
	// selection/health/ranking and never cools an exit (D85, D93).
	ProbePoolHTTP ProbeKind = "pool_http"
)

// ProbeTrigger records what caused a probe. Scheduled and failure triggers
// are suppressed in all-direct and while the service is stopped
// (docs/contracts.md §6.3).
type ProbeTrigger string

const (
	TriggerStartup ProbeTrigger = "startup"
	TriggerRotate  ProbeTrigger = "rotation"
	TriggerManual  ProbeTrigger = "manual"
	TriggerFailure ProbeTrigger = "failure" // direct failure -> diagnostics
	TriggerRerank  ProbeTrigger = "rerank"
)

// ProbeOutcome is the measured result. Unconfirmed is not a synonym for
// failure: on a pool path without a destination ack it means only "no
// evidence" (docs/contracts.md §2.3).
type ProbeOutcome string

const (
	OutcomeSuccess     ProbeOutcome = "success" // connected / first byte received
	OutcomeRefused     ProbeOutcome = "refused"
	OutcomeTimeout     ProbeOutcome = "timeout"
	OutcomeDNSFailure  ProbeOutcome = "dns_failure"
	OutcomeTLSFailure  ProbeOutcome = "tls_failure"
	OutcomeRejected    ProbeOutcome = "rejected"    // exit rejected the request/credentials
	OutcomeUnconfirmed ProbeOutcome = "unconfirmed" // no ack, no attributable failure
	OutcomeCanceled    ProbeOutcome = "canceled"
	// OutcomeForbidden is an HTTP 403 or 451 observed by the verified HTTP
	// probe (D85). No other HTTP status maps to this outcome.
	OutcomeForbidden ProbeOutcome = "forbidden"
	// OutcomeAccessible is a verified HTTP response with a status other than
	// 403/451 from the pool confirmation probe (D85).
	OutcomeAccessible ProbeOutcome = "accessible"
	// OutcomeTLSBlocked is a direct TLS handshake after a successful TCP
	// connect that was interrupted by a transport timeout, EOF, reset or
	// premature close before a TLS alert/certificate/protocol failure (D86).
	// It becomes evidence only after the read-only pool HTTP confirmation.
	OutcomeTLSBlocked ProbeOutcome = "tls_blocked"
)

// ProbeRequest is one queued or immediate measurement.
type ProbeRequest struct {
	Kind          ProbeKind
	Exit          ExitID
	Destination   Destination
	Trigger       ProbeTrigger
	PolicyVersion PolicyVersion
}

// ProbeAttribution says what a probe result is evidence about. It is the only
// gate pool health may use: a failure may cool an exit only when this field is
// ProbeAttributionExit (docs/contracts.md §6.2).
type ProbeAttribution string

const (
	// ProbeAttributionNone means there is no exit-level evidence: a direct
	// destination probe, an unconfirmed stream, a first-byte stall, or any
	// result that was not evaluated. It never changes exit health.
	ProbeAttributionNone ProbeAttribution = ""
	// ProbeAttributionExit means the observed success or failure belongs to
	// the exit's own transport.
	ProbeAttributionExit ProbeAttribution = "exit"
	// ProbeAttributionLocalOutage means the machine's own network failed, so
	// the exit is not blamed and must not be cooled.
	ProbeAttributionLocalOutage ProbeAttribution = "local_outage"
)

// ProbeResult is what the prober reports. Eligible is computed from the
// evidence rules in docs/contracts.md §3.5. A raw probe with Eligible false
// creates no proposal; the sole exception is the D86 tls_blocked candidate,
// which still needs an explicit read-only pool HTTP confirmation before the
// manager records direct_tls_blocked evidence. Attribution is the only gate
// pool health may use.
type ProbeResult struct {
	Kind        ProbeKind        `json:"kind"`
	Trigger     ProbeTrigger     `json:"trigger"`
	Exit        ExitID           `json:"exit,omitempty"`
	Destination Destination      `json:"destination"`
	StartedAt   time.Time        `json:"started_at"`
	Duration    time.Duration    `json:"duration_ns"`
	Outcome     ProbeOutcome     `json:"outcome"`
	Failure     ErrorKind        `json:"failure,omitempty"` // zero when Outcome is success
	Attribution ProbeAttribution `json:"attribution,omitempty"`
	Eligible    bool             `json:"eligible"`
	BytesDown   int64            `json:"bytes_down"` // >0 proves the egress path carried data
	// HTTPStatus is set only by the verified HTTP probe kinds (D85). It is the
	// status code of the fixed GET / probe, never a status observed from user
	// traffic.
	HTTPStatus int `json:"http_status,omitempty"`
}

// Prober owns probe concurrency, cooldowns and retention. It is the only
// component that creates background network activity on behalf of diagnostics.
//
// Invariants:
//   - At most MaxConcurrent probes run. Run acquires the same semaphore as
//     queued work, so a caller cannot bypass the concurrency cap. The queue is
//     bounded by QueueLimit and a full queue drops the oldest diagnostic
//     request, never a health sample.
//   - A destination has at most one probe per cooldown window, and one probe in
//     flight regardless of trigger. TriggerFailure destination probes
//     (bounded D81 retry rounds and automatic D85/D86 HTTP stages) are the
//     only per-kind destination-cooldown exception; manual and scheduled
//     probes keep the cooldown. A canceled destination probe records no
//     cooldown, and a recorded window starts at probe start.
//   - CancelQueued cancels queued diagnostic probes and is called when
//     Diagnostics.Enabled becomes false, when the mode changes and when the
//     service stops; it never cancels a probe that is already reporting a
//     health result to the pool (those are bounded by the probe deadline).
//   - No probe runs in all-direct mode or while stopped. There is no hidden
//     direct-versus-pool comparison (D09, §6.3).
//   - Probe results retain only destination, port, kind, timing and outcome;
//     never a URL, header, body, cookie or request byte. The fixed D85 HTTP
//     probe sets only the status code it saw; it never keeps any request or
//     response content.
type Prober interface {
	Enqueue(ctx context.Context, req ProbeRequest) error
	Run(ctx context.Context, req ProbeRequest) (ProbeResult, error)
	CancelQueued(ctx context.Context) (int, error)
}

// ProposalStatus is the review state of a diagnostic suggestion.
type ProposalStatus string

const (
	ProposalPending  ProposalStatus = "pending"
	ProposalAccepted ProposalStatus = "accepted"
	ProposalRejected ProposalStatus = "rejected"
	// ProposalRejectedPermanently marks a route or unroute proposal the user
	// refused forever (D92): the pending entry leaves the registry and a
	// persisted rejection entry suppresses future suggestions.
	ProposalRejectedPermanently ProposalStatus = "rejected_permanently"
	ProposalUnrejected          ProposalStatus = "unrejected"
	ProposalExpired             ProposalStatus = "expired"
)

// EvidenceKind is a failure that may justify a proposal. Only direct-path
// failures are listed, plus the pool-confirmed D85 direct HTTP 403/451 and D86
// direct TLS-stage transport failure evidence; a pool-path failure, other HTTP
// statuses, a CAPTCHA, a rate limit, an invalid certificate, a cancel, a mode
// change and ordinary EOF are explicitly outside this set (D09, D86,
// docs/contracts.md §3.5).
type EvidenceKind string

const (
	EvidenceDirectRefused EvidenceKind = "direct_refused"
	EvidenceDirectTimeout EvidenceKind = "direct_timeout"
	EvidenceDirectDNS     EvidenceKind = "direct_dns_failure"
	// EvidenceObservedDirectTimeout is repeated direct timeout observations
	// (including D61 TLS stalls) that the bounded independent probe retries
	// did not reproduce (D81). ProbeKind is empty because no probe produced
	// this evidence; Outcome is timeout.
	EvidenceObservedDirectTimeout EvidenceKind = "observed_direct_timeout"
	// EvidenceDirectHTTPForbidden is a verified direct HTTP probe that
	// returned 403 or 451 and was confirmed accessible (a non-403/451
	// response) through the pool (D85). HTTPStatus is 403 or 451.
	EvidenceDirectHTTPForbidden EvidenceKind = "direct_http_forbidden"
	// EvidenceDirectTLSBlocked is a direct TLS handshake that connected at
	// TCP but was interrupted by a transport timeout, EOF, reset or premature
	// close, and was confirmed accessible through the pool HTTP probe (D86).
	// Alert, certificate, protocol, version and malformed-record failures stay
	// ineligible. Outcome is tls_blocked; HTTPStatus stays zero because the
	// direct probe never received an HTTP status.
	EvidenceDirectTLSBlocked EvidenceKind = "direct_tls_blocked"
)

// ProposalKind selects what a proposal suggests changing: approving one
// destination, or removing one approved rule. Both kinds share status and
// retention in the in-memory registry only; accepting either still requires an
// explicit user confirmation and the registry itself changes no routing
// (docs/contracts.md §3.5, §7.1, D21). A pending proposal itself is never
// persisted; only the explicit RejectedProposal list is (D92).
type ProposalKind string

const (
	// ProposalRoute suggests adding one destination to the approved list.
	ProposalRoute ProposalKind = "route"
	// ProposalUnroute suggests removing one approved rule. RuleID names it;
	// Destination is what the suggestion is about and Evidence is empty.
	ProposalUnroute ProposalKind = "unroute"
)

// Proposal is a memory-only suggestion to add one destination to the approved
// list or to remove one approved rule. It is not a rule and never changes
// routing by itself. The registry always sets Kind; nothing is read back from
// state and all proposals disappear on restart (D21). RejectedProposal below
// is the explicit persisted exception (D92).
type Proposal struct {
	ID          ProposalID     `json:"id"`
	Kind        ProposalKind   `json:"kind"`
	RuleID      RuleID         `json:"rule_id,omitempty"` // ProposalUnroute only
	Destination Destination    `json:"destination"`
	Evidence    []Evidence     `json:"evidence"`
	Status      ProposalStatus `json:"status"`
	CreatedAt   time.Time      `json:"created_at"`
	DecidedAt   time.Time      `json:"decided_at,omitzero"`
	ExpiresAt   time.Time      `json:"expires_at"`
	Note        string         `json:"note,omitempty"`
}

// ProposalID is stable: a route proposal derives it from the destination, so
// repeated failures update one proposal instead of piling up duplicates; an
// unroute proposal derives it from the rule ID.
type ProposalID string

// RejectedProposal is one permanent user rejection of a diagnostic proposal
// (D92). A route entry suppresses new route proposals for that destination
// operand; an unroute entry suppresses removal suggestions for that rule ID.
// This explicit user list is stored in state.json and backups like Rules and
// Bypass (the D21 exception); it is never written to logs or status and its
// display views keep the D65 pool-endpoint redaction.
type RejectedProposal struct {
	ID          ProposalID   `json:"id"`
	Kind        ProposalKind `json:"kind"`
	RuleID      RuleID       `json:"rule_id,omitempty"`
	Destination Destination  `json:"destination"`
	RejectedAt  time.Time    `json:"rejected_at"`
	Note        string       `json:"note,omitempty"`
}

// Evidence is one in-memory failure with its provenance for a live proposal.
// It keeps the address and port that were tried, the probe kind, and the time;
// nothing else. It is never written to state, config, a backup or a log (D21).
// Observation evidence (D81) has an empty ProbeKind because no probe produced
// it; every probe-reproduced kind carries the probe kind that reproduced it.
// HTTPStatus is set only for the D85 direct_http_forbidden evidence.
type Evidence struct {
	Kind       EvidenceKind `json:"kind"`
	At         time.Time    `json:"at"`
	Address    string       `json:"address"` // destination:port as tried
	ProbeKind  ProbeKind    `json:"probe_kind"`
	Outcome    ProbeOutcome `json:"outcome"`
	HTTPStatus int          `json:"http_status,omitempty"`
}
