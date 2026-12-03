package systemproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// ErrUnavailable means the installed helper socket is absent or refused the
// connection. It is a normal "helper not installed or not started" state, not a
// routing failure.
var ErrUnavailable = errors.New("the system package-manager proxy helper is not available")

// Client is the engine-side caller. Path and Timeout are injectable for tests.
type Client struct {
	Path    string
	Timeout time.Duration
}

// NewClient is the production client for the fixed socket.
func NewClient() *Client {
	return &Client{Path: ControlSocketPath, Timeout: 3 * time.Second}
}

// Apply asks the helper to write the managed APT/DNF5 drop-ins.
func (c *Client) Apply(ctx context.Context, proxy string) (Result, error) {
	return c.call(ctx, Request{Op: "apply", Proxy: proxy})
}

// Revert asks the helper to remove only its owned drop-ins.
func (c *Client) Revert(ctx context.Context) (Result, error) {
	return c.call(ctx, Request{Op: "revert"})
}

// Status asks the helper to inspect its drop-ins. proxy may be empty when no
// listener is running; the helper then reports ownership without drift.
func (c *Client) Status(ctx context.Context, proxy string) (Result, error) {
	return c.call(ctx, Request{Op: "status", Proxy: proxy})
}

func (c *Client) call(ctx context.Context, req Request) (Result, error) {
	path := c.Path
	if path == "" {
		path = ControlSocketPath
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return Result{}, err
	}
	raw = append(raw, '\n')
	if _, err := conn.Write(raw); err != nil {
		return Result{}, err
	}
	var resp Response
	dec := json.NewDecoder(io.LimitReader(conn, maxResponseBytes))
	if err := dec.Decode(&resp); err != nil {
		return Result{}, fmt.Errorf("read the system proxy helper response: %w", err)
	}
	if !resp.OK {
		if resp.Error == "" {
			resp.Error = "the system proxy helper refused the request"
		}
		return Result{}, &RemoteError{Message: resp.Error}
	}
	return Result{Applied: resp.Applied, Changed: resp.Changed, Files: resp.Files, Notice: resp.Notice}, nil
}
