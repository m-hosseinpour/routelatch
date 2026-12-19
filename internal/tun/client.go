package tun

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"time"

	"routelatch/internal/contract"
)

const (
	// The client must outlive the service's operation budget so a slow but
	// successful enable/disable is not reported as a timeout. The service's
	// own connection deadline is controlTimeout.
	defaultClientTimeout = controlTimeout + 5*time.Second
	maxControlResponse   = 128 * 1024
)

// Client talks to the installed TUN service over its protected Unix socket. It
// is the contract.TunRuntime seam for the engine (R16-D): it never carries a
// destination, interface or route, only one of the three fixed commands.
type Client struct {
	Path    string
	Timeout time.Duration
}

var _ contract.TunRuntime = (*Client)(nil)
var _ contract.TunConfigurer = (*Client)(nil)
var _ contract.TunDNSControl = (*Client)(nil)
var _ contract.TunDNSHintSource = (*Client)(nil)

func (c *Client) Status(ctx context.Context) (contract.TunStatus, error) {
	resp, err := c.exchange(ctx, "status", "", nil)
	return resp.Status, err
}

// Enable omits DNS fields so a phase-one helper keeps working.
func (c *Client) Enable(ctx context.Context) error {
	return c.EnableWithDNS(ctx, nil)
}

// EnableWithDNS enables coverage with optional validated DNS fields. A nil
// dns omits the fields for old-helper phase-one compatibility; any response
// bad_request to a DNS-bearing request maps to unsupported, never direct.
func (c *Client) EnableWithDNS(ctx context.Context, dns *contract.TunDNSSettings) error {
	if dns != nil && !dns.Valid() {
		return &contract.TunError{Kind: contract.Internal}
	}
	_, err := c.exchange(ctx, "enable", "", dns)
	return err
}

func (c *Client) Disable(ctx context.Context) error {
	_, err := c.exchange(ctx, "disable", "", nil)
	return err
}

// Configure performs one live UDP route switch, omitting DNS fields (legacy
// phase-one compatibility).
func (c *Client) Configure(ctx context.Context, mode contract.UDPMode) (contract.TunUDPView, error) {
	return c.ConfigureWithDNS(ctx, mode, nil)
}

// ConfigureWithDNS performs one live UDP route switch with optional validated
// DNS mode/target. An old helper that does not know the command or field
// answers unknown_command/bad_request; both become the documented unsupported
// error, never a claimed apply (R-38, §12.8).
func (c *Client) ConfigureWithDNS(ctx context.Context, mode contract.UDPMode, dns *contract.TunDNSSettings) (contract.TunUDPView, error) {
	if !mode.Valid() {
		return contract.TunUDPView{}, &contract.TunError{Kind: contract.Internal}
	}
	if dns != nil && !dns.Valid() {
		return contract.TunUDPView{}, &contract.TunError{Kind: contract.Internal}
	}
	resp, err := c.exchange(ctx, "configure", mode, dns)
	if err != nil {
		return contract.TunUDPView{}, err
	}
	st := resp.Status
	if st.UDPView == nil {
		// A helper that answered without a route view cannot prove what it
		// applied. Stay unsupported rather than inferring a route.
		return contract.TunUDPView{}, &contract.TunError{Kind: contract.Unsupported, Reason: contract.TunReasonHelperUnavailable}
	}
	return *st.UDPView, nil
}

// DNSHints reads passive DNS hints over the private control socket.
func (c *Client) DNSHints(ctx context.Context) ([]contract.TunDNSHint, error) {
	resp, err := c.exchange(ctx, "dns_hints", "", nil)
	if err != nil {
		return nil, err
	}
	return resp.DNSHints, nil
}

func (c *Client) exchange(ctx context.Context, cmd string, mode contract.UDPMode, dns *contract.TunDNSSettings) (controlResponse, error) {
	if c.Path == "" {
		return controlResponse{}, &contract.TunError{Kind: contract.Internal}
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = defaultClientTimeout
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(dialCtx, "unix", c.Path)
	if err != nil {
		// A missing socket means the helper is not installed/available. Status
		// keeps the documented service_unavailable reason; a refused or broken
		// socket proves nothing about coverage, so callers keep the fail-closed
		// path for it.
		if cmd == "status" {
			return controlResponse{}, &contract.TunError{Kind: contract.Internal, Reason: contract.TunReasonServiceUnavailable, Err: err}
		}
		return controlResponse{}, &contract.TunError{Kind: contract.Unsupported, Reason: contract.TunReasonHelperUnavailable, Err: err}
	}
	defer conn.Close()
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)
	// The whole exchange is bounded by the caller's context as well as the
	// client timeout. A context cancellation must interrupt a read that has
	// already started, not only the dial: otherwise a slow but successful
	// operation can outlive its caller and be reported late (§10.3).
	exchangeDone := make(chan struct{})
	defer close(exchangeDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-exchangeDone:
		}
	}()

	request := controlRequest{Cmd: cmd, UDPMode: string(mode)}
	if dns != nil {
		modeText := string(dns.Mode)
		request.DNSMode = &modeText
		if dns.Target != "" {
			target := dns.Target
			request.DNSTarget = &target
		}
	}
	req, err := json.Marshal(request)
	if err != nil {
		return controlResponse{}, &contract.TunError{Kind: contract.Internal, Err: err}
	}
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return controlResponse{}, &contract.TunError{Kind: contract.Internal, Err: err}
	}
	var resp controlResponse
	dec := json.NewDecoder(io.LimitReader(conn, maxControlResponse))
	if err := dec.Decode(&resp); err != nil {
		return controlResponse{}, &contract.TunError{Kind: contract.Internal, Err: err}
	}
	if resp.SocksAddress != "" {
		resp.Status.SocksAddress = resp.SocksAddress
	}
	resp.Status.UDPView = resp.UDP
	if resp.DNSCapability == contract.TunHelperCapabilityDNSV1 {
		resp.Status.DNSCapability = resp.DNSCapability
	}
	if !resp.OK {
		// An older helper rejects the configure or dns_hints command (unknown
		// command) or a new field (bad_request). Both are incompatibility, not
		// a failed route: report unsupported so the caller never mistakes it
		// for a successful empty result.
		oldHelperRejection := (resp.Error == "unknown_command" || resp.Error == "bad_request") &&
			(cmd == "configure" || cmd == "dns_hints" || (cmd == "enable" && dns != nil))
		if oldHelperRejection {
			return resp, &contract.TunError{Kind: contract.Unsupported, Reason: contract.TunReasonHelperUnavailable}
		}
		return resp, serviceFailure(resp.Error, resp.Reason)
	}
	return resp, nil
}

// serviceFailure turns the private socket's error code into a contract error.
// A code or reason outside the documented set becomes internal; no runtime text
// is passed through.
func serviceFailure(code string, reason contract.TunReason) error {
	kind := contract.Internal
	switch code {
	case "unsupported":
		kind = contract.Unsupported
	case "state_locked":
		kind = contract.StateLocked
	}
	if !validTunReason(reason) {
		reason = ""
	}
	if (kind == contract.Unsupported || kind == contract.StateLocked) && reason == "" {
		kind = contract.Internal
	}
	return &contract.TunError{Kind: kind, Reason: reason}
}
