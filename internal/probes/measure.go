package probes

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"

	"routelatch/internal/contract"
)

func (e *Engine) measure(ctx context.Context, req contract.ProbeRequest, start time.Time) Measurement {
	switch req.Kind {
	case contract.ProbeTransport:
		return e.measureTransport(ctx, req, start)
	case contract.ProbeEgress:
		return e.measureEgress(ctx, req, start)
	case contract.ProbeDirectTCP:
		return e.measureDirectTCP(ctx, req, start)
	case contract.ProbeDirectTLS:
		return e.measureDirectTLS(ctx, req, start)
	case contract.ProbeDirectHTTP:
		return e.measureDirectHTTP(ctx, req, start)
	case contract.ProbePoolHTTP:
		return e.measurePoolHTTP(ctx, req, start)
	default:
		return Measurement{Result: contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Exit: req.Exit,
			Destination: req.Destination, StartedAt: start,
			Outcome: contract.OutcomeRejected, Failure: contract.Unsupported,
			Duration: e.opts.Clock().Sub(start),
		}}
	}
}

func (e *Engine) measureTransport(ctx context.Context, req contract.ProbeRequest, start time.Time) Measurement {
	m := Measurement{Result: contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Exit: req.Exit,
		Destination: req.Destination, StartedAt: start,
	}}
	rec, err := e.record(req.Exit)
	if err != nil {
		m.Result.Outcome = contract.OutcomeRejected
		m.Result.Failure = contract.Unsupported
		m.Result.Duration = e.opts.Clock().Sub(start)
		return m
	}
	// A protocol v1 cannot dial is never probed, including a legacy unknown
	// record for http or an unknown scheme (pool.EffectiveStatus derives it as
	// unsupported) and a stored hysteria2 gecko record with no obfs password.
	// A sidecar protocol (hysteria2) has no TCP endpoint to measure: probing it
	// over TCP would report a healthy QUIC/UDP exit as unreachable and cool it.
	// An empty protocol keeps its previous handling.
	if !transportProbeable(rec) {
		m.Result.Outcome = contract.OutcomeRejected
		m.Result.Failure = contract.Unsupported
		m.Result.Duration = e.opts.Clock().Sub(start)
		return m
	}
	address := net.JoinHostPort(rec.Server, fmt.Sprintf("%d", rec.Port))
	m.Phase = PhaseDial
	conn, err := e.opts.Dial(ctx, "tcp", address)
	if err != nil {
		m.Result.Outcome, m.Result.Failure = classifyDialError(err, true)
		m.Result.Duration = e.opts.Clock().Sub(start)
		return e.attribute(ctx, m)
	}
	defer conn.Close()
	if rec.Security == contract.SecurityTLS {
		m.Phase = PhaseHandshake
		cfg := tlsConfigFor(rec)
		tlsConn, err := e.handshake(ctx, conn, cfg)
		if err != nil {
			m.Result.Outcome = contract.OutcomeTLSFailure
			m.Result.Failure = contract.ExitUnreachable
			if errors.Is(err, context.DeadlineExceeded) {
				m.Result.Outcome, m.Result.Failure = contract.OutcomeTimeout, contract.Timeout
			}
			if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				m.Result.Outcome, m.Result.Failure = contract.OutcomeCanceled, contract.Canceled
			}
			m.Result.Duration = e.opts.Clock().Sub(start)
			return e.attribute(ctx, m)
		}
		_ = tlsConn.Close()
	} else {
		_ = conn.Close()
	}
	m.Phase = PhaseNone
	m.Result.Outcome = contract.OutcomeSuccess
	m.Result.Duration = e.opts.Clock().Sub(start)
	m.Attributable = rec.Status != contract.RecordUnsupported
	return m
}

// probeable reports whether a record can gain health at all, matching the
// guards in the probe paths. Rotation skips the rest so a record that can never
// gain health cannot hold the front of every batch.
func probeable(rec contract.Record) bool {
	if rec.Status == contract.RecordInvalid || rec.Status == contract.RecordUnsupported {
		return false
	}
	if rec.Protocol != "" && !rec.Protocol.Supported() {
		return false
	}
	if rec.InsecureTLS && rec.PinnedPeerCertSHA256 == "" {
		return false
	}
	if rec.Protocol == contract.ProtocolHysteria2 &&
		contract.Hysteria2ObfsPasswordMissing(rec.Hysteria2Obfs, rec.Hysteria2ObfsPassword) {
		return false
	}
	return true
}

// transportProbeable additionally excludes protocols dialed through the
// sidecar over QUIC/UDP: their TCP port is not their transport endpoint, so a
// TCP connect (or TLS handshake) is not evidence about the exit. Their honest
// automatic probe is egress through the pool (docs/contracts.md §5.4, §6.1).
func transportProbeable(rec contract.Record) bool {
	return probeable(rec) && !rec.Protocol.RequiresSidecar()
}

// Probeable reports whether any probe kind can gain health for rec. Callers
// that spend a bounded recovery budget use it to skip records that can never
// become usable again without new data (docs/contracts.md §6.2).
func Probeable(rec contract.Record) bool { return probeable(rec) }

// TransportProbeable reports whether a TCP transport probe is honest evidence
// for rec. A sidecar protocol (hysteria2) is reached over QUIC/UDP and has no
// TCP endpoint, so it is only probeable through an egress target.
func TransportProbeable(rec contract.Record) bool { return transportProbeable(rec) }

func (e *Engine) measureEgress(ctx context.Context, req contract.ProbeRequest, start time.Time) Measurement {
	m := Measurement{Result: contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Exit: req.Exit,
		Destination: req.Destination, StartedAt: start,
	}}
	if e.opts.Pool == nil {
		m.Result.Outcome = contract.OutcomeRejected
		m.Result.Failure = contract.Internal
		m.Result.Duration = e.opts.Clock().Sub(start)
		return m
	}
	version := req.PolicyVersion
	// A manual probe pins its exit and is not a user connection. Resolving the
	// policy version here (after the semaphore, immediately before the dial)
	// keeps a mode change from invalidating the rest of a long manual scan that
	// was started under the previous version. The dial still passes the fence,
	// so a removed exit or a commit during this probe is reported, not retried.
	if e.opts.PolicyVersion != nil && (version == 0 || req.Trigger == contract.TriggerManual) {
		version = e.opts.PolicyVersion()
	}
	m.Phase = PhaseDial
	dialResult, err := e.opts.Pool.DialPool(ctx, contract.PoolDialRequest{
		Destination: req.Destination, PolicyVersion: version, Exit: req.Exit,
	})
	if err != nil {
		m.Result.Outcome, m.Result.Failure = outcomeForPoolError(err)
		m.Result.Duration = e.opts.Clock().Sub(start)
		return e.attribute(ctx, m)
	}
	conn := dialResult.Conn
	if conn == nil {
		m.Result.Outcome = contract.OutcomeRejected
		m.Result.Failure = contract.Internal
		m.Result.Duration = e.opts.Clock().Sub(start)
		return m
	}
	if req.Exit != "" && dialResult.Exit != "" && dialResult.Exit != req.Exit {
		// A dialer may not substitute a different exit. Never attribute this
		// stream to the requested exit.
		_ = conn.Close()
		m.Result.Outcome = contract.OutcomeRejected
		m.Result.Failure = contract.Internal
		m.Result.Duration = e.opts.Clock().Sub(start)
		return m
	}
	if dialResult.Exit != "" {
		m.Result.Exit = dialResult.Exit
	}
	defer conn.Close()
	if req.Destination.TLS {
		return e.measureEgressTLS(ctx, m, conn, req.Destination, start)
	}
	m.Phase = PhaseFirstByte
	// Close on cancellation so a stopped service does not wait for the full
	// first-byte deadline to unblock this read.
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClose()
	_ = conn.SetReadDeadline(time.Now().Add(e.opts.FirstByte))
	var buf [1]byte
	n, readErr := conn.Read(buf[:])
	m.Result.Duration = e.opts.Clock().Sub(start)
	if n > 0 {
		m.Result.Outcome = contract.OutcomeSuccess
		m.Result.BytesDown = int64(n)
		m.Attributable = true
		m.Phase = PhaseNone
		return m
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		// Our own cancellation closed the stream; a closed-conn read must not
		// look like a destination-side unconfirmed result.
		m.Result.Outcome = contract.OutcomeCanceled
		m.Result.Failure = contract.Canceled
		m.Attributable = false
		return m
	}
	var netErr net.Error
	switch {
	case readErr == nil || errors.Is(readErr, io.EOF):
		m.Result.Outcome = contract.OutcomeUnconfirmed
		m.Result.Failure = contract.DestinationUnconfirmed
		m.Attributable = false
	case errors.As(readErr, &netErr) && netErr.Timeout():
		// The contract attributes only a dial-phase timeout to the exit. A
		// first-byte stall is recorded without cooling (R-10, §6.2).
		m.Result.Outcome = contract.OutcomeTimeout
		m.Result.Failure = contract.Timeout
		m.Attributable = false
	case errors.Is(readErr, context.Canceled):
		m.Result.Outcome = contract.OutcomeCanceled
		m.Result.Failure = contract.Canceled
		m.Attributable = false
	default:
		m.Result.Outcome = contract.OutcomeUnconfirmed
		m.Result.Failure = contract.DestinationUnconfirmed
		m.Attributable = false
	}
	return m
}

// measureEgressTLS completes a TLS handshake through an already-dialed pool
// connection. A completed handshake is egress success: the ServerHello and the
// certificate flight are destination bytes that the exit carried. A handshake
// that receives bytes but fails (alert, bad record, untrusted certificate) is
// not egress success and never changes exit health. A timeout stays
// non-attributable exactly like the first-byte path.
func (e *Engine) measureEgressTLS(ctx context.Context, m Measurement, conn net.Conn, dst contract.Destination, start time.Time) Measurement {
	m.Phase = PhaseHandshake
	counted := &countingConn{Conn: conn}
	handshakeCtx, cancel := context.WithTimeout(ctx, e.opts.FirstByte)
	defer cancel()
	tlsConn, err := e.handshake(handshakeCtx, counted, e.egressTLSConfig(dst))
	m.Result.Duration = e.opts.Clock().Sub(start)
	m.Result.BytesDown = counted.read
	if err == nil {
		_ = tlsConn.Close()
		m.Phase = PhaseNone
		m.Result.Outcome = contract.OutcomeSuccess
		m.Attributable = true
		return m
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		m.Result.Outcome = contract.OutcomeCanceled
		m.Result.Failure = contract.Canceled
		return m
	}
	var netErr net.Error
	switch {
	case errors.Is(err, context.Canceled):
		m.Result.Outcome = contract.OutcomeCanceled
		m.Result.Failure = contract.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		m.Result.Outcome = contract.OutcomeTimeout
		m.Result.Failure = contract.Timeout
	case errors.As(err, &netErr) && netErr.Timeout():
		m.Result.Outcome = contract.OutcomeTimeout
		m.Result.Failure = contract.Timeout
	default:
		m.Result.Outcome = contract.OutcomeTLSFailure
		m.Result.Failure = contract.TLSFailure
	}
	return m
}

// countingConn counts downlink bytes so a successful handshake reports real
// evidence instead of an invented byte.
type countingConn struct {
	net.Conn
	read int64
}

func (c *countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.read += int64(n)
	return n, err
}

func (e *Engine) measureDirectTCP(ctx context.Context, req contract.ProbeRequest, start time.Time) Measurement {
	m := Measurement{Result: contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Exit: req.Exit,
		Destination: req.Destination, StartedAt: start,
	}}
	m.Phase = PhaseDial
	address := destinationAddress(req.Destination)
	conn, err := e.opts.Dial(ctx, "tcp", address)
	m.Result.Duration = e.opts.Clock().Sub(start)
	if err != nil {
		m.Result.Outcome, m.Result.Failure = classifyDirectError(err)
		m.Result.Eligible = directEvidenceEligible(m.Result.Failure)
		return e.attribute(ctx, m)
	}
	_ = conn.Close()
	m.Phase = PhaseNone
	m.Result.Outcome = contract.OutcomeSuccess
	return m
}

func (e *Engine) measureDirectTLS(ctx context.Context, req contract.ProbeRequest, start time.Time) Measurement {
	m := Measurement{Result: contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Exit: req.Exit,
		Destination: req.Destination, StartedAt: start,
	}}
	m.Phase = PhaseDial
	rawConn, err := e.opts.Dial(ctx, "tcp", destinationAddress(req.Destination))
	m.Result.Duration = e.opts.Clock().Sub(start)
	if err != nil {
		m.Result.Outcome, m.Result.Failure = classifyDirectError(err)
		m.Result.Eligible = directEvidenceEligible(m.Result.Failure)
		return e.attribute(ctx, m)
	}
	defer rawConn.Close()
	m.Phase = PhaseHandshake
	cfg := &tls.Config{ServerName: req.Destination.Host, MinVersion: tls.VersionTLS12}
	tlsConn, err := e.handshake(ctx, rawConn, cfg)
	m.Result.Duration = e.opts.Clock().Sub(start)
	if err != nil {
		switch classifyTLSHandshakeError(ctx, err) {
		case tlsHandshakeCanceled:
			m.Result.Outcome, m.Result.Failure = contract.OutcomeCanceled, contract.Canceled
		case tlsHandshakeTimeout:
			m.Result.Outcome, m.Result.Failure = contract.OutcomeTimeout, contract.Timeout
		case tlsHandshakeTransport:
			m.Result.Outcome, m.Result.Failure = contract.OutcomeTLSBlocked, contract.TLSFailure
		default:
			// A received TLS failure (alert, version, certificate or malformed
			// record) stays ineligible (docs/contracts.md §3.5, D61).
			m.Result.Outcome, m.Result.Failure = contract.OutcomeTLSFailure, contract.TLSFailure
		}
		m.Result.Eligible = directEvidenceEligible(m.Result.Failure)
		return e.attribute(ctx, m)
	}
	_ = tlsConn.Close()
	m.Phase = PhaseNone
	m.Result.Outcome = contract.OutcomeSuccess
	return m
}

// tlsHandshakeFailure classifies an error from the TLS stage after TCP
// connected. Only positive transport interruptions may become D86 candidates;
// alerts, certificate verification failures, protocol/version errors and
// malformed records stay ordinary tls_failure.
type tlsHandshakeFailure uint8

const (
	tlsHandshakeProtocol tlsHandshakeFailure = iota
	tlsHandshakeCanceled
	tlsHandshakeTimeout
	tlsHandshakeTransport
)

func classifyTLSHandshakeError(ctx context.Context, err error) tlsHandshakeFailure {
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return tlsHandshakeCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return tlsHandshakeTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return tlsHandshakeTimeout
	}
	var alert tls.AlertError
	var certErr *tls.CertificateVerificationError
	var recordErr tls.RecordHeaderError
	if errors.As(err, &alert) || errors.As(err, &certErr) || errors.As(err, &recordErr) {
		return tlsHandshakeProtocol
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.ENETRESET) {
		return tlsHandshakeTransport
	}
	return tlsHandshakeProtocol
}

// measureDirectHTTP performs the D85/D86 direct HTTP probe: verified TLS with
// SNI, a fixed minimal GET /, and at most three bounded HTTPS redirect hops.
// Only a final 403/451 becomes Eligible evidence; a TLS-stage transport
// interruption becomes the D86 tls_blocked candidate that still requires pool
// confirmation. Other final statuses, invalid/disallowed redirect chains, TLS
// alerts/certificate failures, HTTP transport errors and cancel/timeout after
// TLS are not evidence for this probe.
func (e *Engine) measureDirectHTTP(ctx context.Context, req contract.ProbeRequest, start time.Time) Measurement {
	m := Measurement{Result: contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Exit: req.Exit,
		Destination: req.Destination, StartedAt: start,
	}}
	current, path := req.Destination, "/"
	visited := map[string]struct{}{httpProbeVisitKey(current, path): {}}
	redirects := 0
	for {
		m.Phase = PhaseDial
		rawConn, err := e.opts.Dial(ctx, "tcp", destinationAddress(current))
		if err != nil {
			m.Result.Outcome, m.Result.Failure = classifyDirectError(err)
			m.Result.Duration = e.opts.Clock().Sub(start)
			return m
		}
		m.Phase = PhaseHandshake
		status, locations, outcome, failure, handshake, err := e.httpStatusOverTLS(ctx, rawConn, current, path)
		_ = rawConn.Close()
		if err != nil {
			m.Result.Duration = e.opts.Clock().Sub(start)
			switch handshake {
			case tlsHandshakeTimeout:
				m.Result.Outcome, m.Result.Failure = contract.OutcomeTLSBlocked, contract.Timeout
			case tlsHandshakeTransport:
				m.Result.Outcome, m.Result.Failure = contract.OutcomeTLSBlocked, contract.TLSFailure
			default:
				m.Result.Outcome, m.Result.Failure = outcome, failure
			}
			return m
		}
		if isHTTPRedirectStatus(status) {
			next, nextPath, ok := e.nextHTTPRedirect(ctx, current, path, locations, redirects, visited)
			if !ok {
				m.Phase = PhaseNone
				m.Result.Outcome = contract.OutcomeUnconfirmed
				m.Result.Failure = contract.DestinationUnconfirmed
				m.Result.Duration = e.opts.Clock().Sub(start)
				return m
			}
			visited[httpProbeVisitKey(next, nextPath)] = struct{}{}
			redirects++
			current, path = next, nextPath
			continue
		}
		m.Phase = PhaseNone
		m.Result.HTTPStatus = status
		m.Result.Duration = e.opts.Clock().Sub(start)
		switch status {
		case 403, 451:
			m.Result.Outcome = contract.OutcomeForbidden
			m.Result.Eligible = true
		default:
			m.Result.Outcome = contract.OutcomeSuccess
		}
		return m
	}
}

// measurePoolHTTP sends the same fixed minimal GET / and bounded redirect
// chain through the currently selected pool exit, using that one exit for
// every hop. It is a read-only confirmation probe: it never sets Eligible,
// never attributes the result to an exit and never changes health, ranking,
// selection or cooldown state.
func (e *Engine) measurePoolHTTP(ctx context.Context, req contract.ProbeRequest, start time.Time) Measurement {
	m := Measurement{Result: contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Exit: req.Exit,
		Destination: req.Destination, StartedAt: start,
	}}
	if e.opts.Pool == nil {
		m.Result.Outcome = contract.OutcomeRejected
		m.Result.Failure = contract.Internal
		m.Result.Duration = e.opts.Clock().Sub(start)
		return m
	}
	preview, ok := e.opts.Pool.(contract.PreviewPoolDialer)
	if !ok {
		m.Result.Outcome = contract.OutcomeRejected
		m.Result.Failure = contract.Internal
		m.Result.Duration = e.opts.Clock().Sub(start)
		return m
	}
	version := req.PolicyVersion
	if version == 0 && e.opts.PolicyVersion != nil {
		version = e.opts.PolicyVersion()
	}
	current, path := req.Destination, "/"
	visited := map[string]struct{}{httpProbeVisitKey(current, path): {}}
	redirects := 0
	exit := req.Exit
	for {
		m.Phase = PhaseDial
		dialResult, err := preview.PreviewDialPool(ctx, contract.PoolDialRequest{
			Destination: current, PolicyVersion: version, Exit: exit,
		})
		if err != nil {
			m.Result.Outcome, m.Result.Failure = outcomeForPoolError(err)
			m.Result.Duration = e.opts.Clock().Sub(start)
			return m
		}
		conn := dialResult.Conn
		if conn == nil {
			m.Result.Outcome = contract.OutcomeRejected
			m.Result.Failure = contract.Internal
			m.Result.Duration = e.opts.Clock().Sub(start)
			return m
		}
		if exit != "" && dialResult.Exit != "" && dialResult.Exit != exit {
			_ = conn.Close()
			m.Result.Outcome = contract.OutcomeRejected
			m.Result.Failure = contract.Internal
			m.Result.Duration = e.opts.Clock().Sub(start)
			return m
		}
		if dialResult.Exit != "" {
			m.Result.Exit = dialResult.Exit
			if exit == "" {
				exit = dialResult.Exit
			}
		}
		m.Phase = PhaseHandshake
		status, locations, outcome, failure, _, err := e.httpStatusOverTLS(ctx, conn, current, path)
		_ = conn.Close()
		if err != nil {
			m.Result.Outcome, m.Result.Failure = outcome, failure
			m.Result.Duration = e.opts.Clock().Sub(start)
			return m
		}
		if isHTTPRedirectStatus(status) {
			next, nextPath, ok := e.nextHTTPRedirect(ctx, current, path, locations, redirects, visited)
			if !ok {
				m.Phase = PhaseNone
				m.Result.Outcome = contract.OutcomeUnconfirmed
				m.Result.Failure = contract.DestinationUnconfirmed
				m.Result.Duration = e.opts.Clock().Sub(start)
				return m
			}
			visited[httpProbeVisitKey(next, nextPath)] = struct{}{}
			redirects++
			current, path = next, nextPath
			continue
		}
		m.Phase = PhaseNone
		m.Result.HTTPStatus = status
		m.Result.Duration = e.opts.Clock().Sub(start)
		switch status {
		case 403, 451:
			m.Result.Outcome = contract.OutcomeForbidden
		default:
			m.Result.Outcome = contract.OutcomeAccessible
		}
		return m
	}
}

// httpStatusOverTLS completes a verified TLS handshake for one hop destination
// and sends the fixed D85 diagnostic GET request for path. It reads only the
// status line; a followable redirect also reads its bounded headers and returns
// the Location values (never retained by the result). The handshake class
// distinguishes a TLS-stage transport interruption (D86) from alerts,
// certificate/protocol failures and post-TLS HTTP errors.
func (e *Engine) httpStatusOverTLS(ctx context.Context, rawConn net.Conn, dst contract.Destination, path string) (int, []string, contract.ProbeOutcome, contract.ErrorKind, tlsHandshakeFailure, error) {
	stopClose := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	defer stopClose()
	if dl, ok := ctx.Deadline(); ok {
		_ = rawConn.SetDeadline(dl)
	}
	cfg := e.egressTLSConfig(dst)
	cfg.NextProtos = []string{"http/1.1"}
	tlsConn, err := e.handshake(ctx, rawConn, cfg)
	if err != nil {
		class := classifyTLSHandshakeError(ctx, err)
		switch class {
		case tlsHandshakeCanceled:
			return 0, nil, contract.OutcomeCanceled, contract.Canceled, class, err
		case tlsHandshakeTimeout:
			return 0, nil, contract.OutcomeTimeout, contract.Timeout, class, err
		default:
			return 0, nil, contract.OutcomeTLSFailure, contract.TLSFailure, class, err
		}
	}
	defer tlsConn.Close()
	if path == "" {
		path = "/"
	}
	request := "GET " + path + " HTTP/1.1\r\nHost: " + dst.Host + "\r\nUser-Agent: RouteLatch-Diagnostic\r\nAccept: */*\r\nConnection: close\r\n\r\n"
	if _, err := io.WriteString(tlsConn, request); err != nil {
		outcome, failure, cause := classifyHTTPIOError(ctx, err)
		return 0, nil, outcome, failure, tlsHandshakeProtocol, cause
	}
	br := bufio.NewReaderSize(tlsConn, 4096)
	for interim := 0; interim <= 4; interim++ {
		status, err := readHTTPStatusLine(br)
		if err != nil {
			if errors.Is(err, errInvalidHTTPResponse) {
				return 0, nil, contract.OutcomeUnconfirmed, contract.DestinationUnconfirmed, tlsHandshakeProtocol, err
			}
			outcome, failure, cause := classifyHTTPIOError(ctx, err)
			return 0, nil, outcome, failure, tlsHandshakeProtocol, cause
		}
		if status >= 100 && status < 200 && status != 101 {
			if interim == 4 {
				return 0, nil, contract.OutcomeUnconfirmed, contract.DestinationUnconfirmed,
					tlsHandshakeProtocol, fmt.Errorf("%w: too many interim HTTP responses", errInvalidHTTPResponse)
			}
			if err := skipHTTPHeaders(br); err != nil {
				if errors.Is(err, errInvalidHTTPResponse) {
					return 0, nil, contract.OutcomeUnconfirmed, contract.DestinationUnconfirmed, tlsHandshakeProtocol, err
				}
				outcome, failure, cause := classifyHTTPIOError(ctx, err)
				return 0, nil, outcome, failure, tlsHandshakeProtocol, cause
			}
			continue
		}
		if isHTTPRedirectStatus(status) {
			locations, err := readHTTPLocationHeaders(br)
			if err != nil {
				if errors.Is(err, errInvalidHTTPResponse) {
					return 0, nil, contract.OutcomeUnconfirmed, contract.DestinationUnconfirmed, tlsHandshakeProtocol, err
				}
				outcome, failure, cause := classifyHTTPIOError(ctx, err)
				return 0, nil, outcome, failure, tlsHandshakeProtocol, cause
			}
			return status, locations, "", "", tlsHandshakeProtocol, nil
		}
		return status, nil, "", "", tlsHandshakeProtocol, nil
	}
	return 0, nil, contract.OutcomeUnconfirmed, contract.DestinationUnconfirmed,
		tlsHandshakeProtocol, fmt.Errorf("%w: too many interim HTTP responses", errInvalidHTTPResponse)
}

var errInvalidHTTPResponse = errors.New("invalid HTTP response")

// skipHTTPHeaders discards the header block of an interim HTTP response. It
// keeps no header content and bounds both line count and bytes.
func skipHTTPHeaders(br *bufio.Reader) error {
	bytes := 0
	for lines := 0; lines < 64; lines++ {
		line, err := br.ReadSlice('\n')
		if err != nil {
			if errors.Is(err, bufio.ErrBufferFull) {
				return fmt.Errorf("%w: interim HTTP response header line is oversized", errInvalidHTTPResponse)
			}
			return err
		}
		bytes += len(line)
		if bytes > 8192 {
			return fmt.Errorf("%w: interim HTTP response headers are oversized", errInvalidHTTPResponse)
		}
		if len(line) == 1 && line[0] == '\n' ||
			len(line) == 2 && line[0] == '\r' && line[1] == '\n' {
			return nil
		}
	}
	return fmt.Errorf("%w: too many interim HTTP response headers", errInvalidHTTPResponse)
}

func classifyHTTPIOError(ctx context.Context, err error) (contract.ProbeOutcome, contract.ErrorKind, error) {
	var netErr net.Error
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		return contract.OutcomeCanceled, contract.Canceled, err
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded),
		errors.As(err, &netErr) && netErr.Timeout():
		return contract.OutcomeTimeout, contract.Timeout, err
	default:
		return contract.OutcomeUnconfirmed, contract.DestinationUnconfirmed, err
	}
}

// readHTTPStatusLine parses one HTTP/1.x status line without retaining any
// header or body. Lines longer than the bufio buffer are rejected.
func readHTTPStatusLine(br *bufio.Reader) (int, error) {
	line, err := br.ReadSlice('\n')
	if err != nil {
		if errors.Is(err, bufio.ErrBufferFull) {
			return 0, fmt.Errorf("%w: HTTP status line is oversized", errInvalidHTTPResponse)
		}
		return 0, err
	}
	trimmed := strings.TrimRight(string(line), "\r\n")
	fields := strings.Fields(trimmed)
	if len(fields) < 2 || !strings.HasPrefix(fields[0], "HTTP/") {
		return 0, fmt.Errorf("%w: invalid HTTP status line", errInvalidHTTPResponse)
	}
	code, err := strconv.Atoi(fields[1])
	if err != nil || code < 100 || code > 999 {
		return 0, fmt.Errorf("%w: invalid HTTP status code", errInvalidHTTPResponse)
	}
	return code, nil
}

func (e *Engine) record(exit contract.ExitID) (contract.Record, error) {
	if e.opts.Record == nil {
		return contract.Record{}, errors.New("no record source")
	}
	rec, ok := e.opts.Record(exit)
	if !ok {
		return contract.Record{}, fmt.Errorf("exit %s not found", exit)
	}
	return rec, nil
}

func (e *Engine) handshake(ctx context.Context, conn net.Conn, cfg *tls.Config) (net.Conn, error) {
	if e.opts.TLSHandshake != nil {
		return e.opts.TLSHandshake(ctx, conn, cfg)
	}
	tlsConn := tls.Client(conn, cfg)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	return tlsConn, nil
}

// tlsConfigFor applies the record's SNI, ALPN, pin and name constraint while
// keeping verification on. With a pin, Go's default chain check is replaced by
// an equivalent explicit check so a CA pin can substitute the pinned CA as the
// trust anchor, matching the pinned core's semantics (tls/config.go verifyChain).
// A leaf pin is an exact-certificate constraint; it is never a blanket
// skip-verify switch.
// egressTLSConfig verifies the destination with the normal trust store and
// sets SNI to the configured host. RootCAs and TLSNow exist only so offline
// tests can trust a local CA; production never skips verification.
func (e *Engine) egressTLSConfig(dst contract.Destination) *tls.Config {
	serverName := dst.Host
	if dst.Kind == contract.DestIP {
		serverName = dst.Addr.String()
	}
	cfg := &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
	if e.opts.RootCAs != nil {
		cfg.RootCAs = e.opts.RootCAs
	}
	if e.opts.TLSNow != nil {
		cfg.Time = e.opts.TLSNow
	}
	return cfg
}

func tlsConfigFor(rec contract.Record) *tls.Config {
	serverName := rec.SNI
	if serverName == "" {
		serverName = rec.Server
	}
	cfg := &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
	if len(rec.ALPN) > 0 {
		cfg.NextProtos = append([]string(nil), rec.ALPN...)
	}
	pins := parsePins(rec.PinnedPeerCertSHA256)
	names := splitNames(rec.VerifyPeerCertByName)
	if len(pins) == 0 {
		if len(names) > 0 {
			cfg.VerifyConnection = func(cs tls.ConnectionState) error {
				return verifyNames(cs, names)
			}
		}
		return cfg
	}
	cfg.InsecureSkipVerify = true // replaced by verifyPinned below, never skipped
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		return verifyPinned(cs, pins, names, serverName)
	}
	return cfg
}

func verifyNames(cs tls.ConnectionState, names []string) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("no peer certificate")
	}
	leaf := cs.PeerCertificates[0]
	for _, name := range names {
		if leaf.VerifyHostname(name) == nil {
			return nil
		}
	}
	return errors.New("peer certificate name constraint did not match")
}

func verifyPinned(cs tls.ConnectionState, pins [][]byte, names []string, serverName string) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("no peer certificate")
	}
	leaf := cs.PeerCertificates[0]
	leafSum := sha256.Sum256(leaf.Raw)
	leafPinned := false
	for _, pin := range pins {
		if subtle.ConstantTimeCompare(leafSum[:], pin) == 1 {
			leafPinned = true
			break
		}
	}
	if leafPinned {
		if len(names) == 0 {
			return nil
		}
		return verifyNames(cs, names)
	}

	// A non-leaf pin is accepted only when it names a CA in the presented
	// chain; that CA becomes the trust anchor. An unrelated CA certificate that
	// merely appears in the chain cannot satisfy the pin.
	roots := x509.NewCertPool()
	intermediates := x509.NewCertPool()
	for i, cert := range cs.PeerCertificates {
		if i == 0 {
			continue
		}
		intermediates.AddCert(cert)
		if !cert.IsCA {
			continue
		}
		sum := sha256.Sum256(cert.Raw)
		for _, pin := range pins {
			if subtle.ConstantTimeCompare(sum[:], pin) == 1 {
				roots.AddCert(cert)
			}
		}
	}
	if len(roots.Subjects()) == 0 {
		return errors.New("peer certificate pin did not match")
	}
	targets := names
	if len(targets) == 0 {
		targets = []string{serverName}
	}
	for _, target := range targets {
		opts := x509.VerifyOptions{
			Roots: roots, Intermediates: intermediates, DNSName: target,
		}
		if _, err := leaf.Verify(opts); err == nil {
			return nil
		}
	}
	return errors.New("peer certificate did not verify against the pinned CA and name")
}

func parsePins(raw string) [][]byte {
	if raw == "" {
		return nil
	}
	var out [][]byte
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(part)), "sha256:")
		part = strings.ReplaceAll(part, ":", "")
		if len(part) != 64 {
			continue
		}
		if decoded, err := hex.DecodeString(part); err == nil {
			out = append(out, decoded)
		}
	}
	return out
}

func splitNames(raw string) []string {
	if raw == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func destinationAddress(dst contract.Destination) string {
	host := dst.Host
	if dst.Kind == contract.DestIP {
		host = dst.Addr.String()
	}
	return net.JoinHostPort(host, fmt.Sprintf("%d", dst.Port))
}

func classifyDialError(err error, transport bool) (contract.ProbeOutcome, contract.ErrorKind) {
	if errors.Is(err, context.DeadlineExceeded) {
		return contract.OutcomeTimeout, contract.Timeout
	}
	if errors.Is(err, context.Canceled) {
		return contract.OutcomeCanceled, contract.Canceled
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return contract.OutcomeDNSFailure, contract.DNSFailure
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return contract.OutcomeTimeout, contract.Timeout
	}
	if transport {
		return contract.OutcomeRefused, contract.ExitUnreachable
	}
	return contract.OutcomeRefused, contract.ConnectRefused
}

func classifyDirectError(err error) (contract.ProbeOutcome, contract.ErrorKind) {
	return classifyDialError(err, false)
}

func outcomeForPoolError(err error) (contract.ProbeOutcome, contract.ErrorKind) {
	var f *contract.Failure
	if !errors.As(err, &f) {
		if errors.Is(err, context.DeadlineExceeded) {
			return contract.OutcomeTimeout, contract.Timeout
		}
		if errors.Is(err, context.Canceled) {
			return contract.OutcomeCanceled, contract.Canceled
		}
		return contract.OutcomeRejected, contract.Internal
	}
	switch f.Kind {
	case contract.Canceled:
		return contract.OutcomeCanceled, contract.Canceled
	case contract.Timeout:
		return contract.OutcomeTimeout, contract.Timeout
	case contract.DestinationUnconfirmed:
		return contract.OutcomeUnconfirmed, contract.DestinationUnconfirmed
	case contract.DestinationRefused, contract.ConnectRefused:
		return contract.OutcomeRefused, f.Kind
	case contract.HandshakeRejected:
		return contract.OutcomeRejected, contract.HandshakeRejected
	case contract.ExitUnreachable:
		return contract.OutcomeRefused, contract.ExitUnreachable
	case contract.DNSFailure:
		return contract.OutcomeDNSFailure, contract.DNSFailure
	case contract.TLSFailure:
		return contract.OutcomeTLSFailure, contract.TLSFailure
	default:
		return contract.OutcomeRejected, f.Kind
	}
}

func directEvidenceEligible(kind contract.ErrorKind) bool {
	switch kind {
	case contract.ConnectRefused, contract.Timeout, contract.DNSFailure:
		return true
	default:
		return false
	}
}

func transportAttributable(kind contract.ErrorKind, phase Phase) bool {
	if phase != PhaseDial && phase != PhaseHandshake {
		return false
	}
	switch kind {
	case contract.ExitUnreachable, contract.HandshakeRejected, contract.Timeout:
		return true
	default:
		return false
	}
}

func (e *Engine) attribute(ctx context.Context, m Measurement) Measurement {
	if m.Result.Kind == contract.ProbeDirectTCP || m.Result.Kind == contract.ProbeDirectTLS {
		// A direct probe is diagnostic evidence about a destination, never
		// about an exit. It can identify a local outage but never cools pool
		// health (docs/contracts.md §6.2).
		m.Attributable = false
		if e.opts.LocalControl != nil && m.Result.Outcome != contract.OutcomeSuccess &&
			m.Result.Outcome != contract.OutcomeCanceled {
			if err := e.opts.LocalControl(ctx); err != nil && !errors.Is(err, context.Canceled) {
				m.LocalOutage = true
			}
		}
		return m
	}
	if !transportAttributable(m.Result.Failure, m.Phase) {
		m.Attributable = false
		return m
	}
	if e.opts.LocalControl == nil {
		m.Attributable = true
		return m
	}
	if err := e.opts.LocalControl(ctx); err != nil {
		if !errors.Is(err, context.Canceled) {
			m.LocalOutage = true
			m.Attributable = false
			return m
		}
	}
	m.Attributable = true
	return m
}
