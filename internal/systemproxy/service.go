package systemproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

const (
	// DefaultConfigPath is the root-owned helper configuration written by
	// `sudo routelatch env system setup`.
	DefaultConfigPath = "/etc/routelatch/proxy.json"
	// ControlSocketPath is the root-owned socket published to the engine user.
	ControlSocketPath = "/run/routelatch-proxy/control.sock"
	// RuntimeDir is recreated after boot by a root-owned tmpfiles.d entry.
	RuntimeDir = "/run/routelatch-proxy"

	maxRequestBytes  = 4 << 10
	maxResponseBytes = 64 << 10
)

// ServiceConfig is the whole root-owned helper configuration. The helper has no
// other input: paths and accepted values are compiled in.
type ServiceConfig struct {
	ManagedBy  string `json:"managed_by"`
	AllowedUID int    `json:"allowed_uid"`
	// Proxy is the single listener the root helper will point package managers
	// at. It is fixed at setup time so a later same-uid process cannot redirect
	// root package-manager traffic to a different loopback port.
	Proxy string `json:"proxy"`
}

// ConfigManagedBy is the only accepted ownership value.
const ConfigManagedBy = "routelatch"

func (c ServiceConfig) Validate() error {
	if c.ManagedBy != ConfigManagedBy {
		return errors.New("the system proxy helper config is not managed by RouteLatch")
	}
	if c.AllowedUID <= 0 {
		return errors.New("allowed_uid must be a non-root user id")
	}
	if _, err := ValidateProxy(c.Proxy); err != nil {
		return errors.New("the system proxy helper config has no valid loopback proxy")
	}
	return nil
}

// LoadServiceConfig reads the fixed-shape root-owned configuration.
func LoadServiceConfig(path string) (ServiceConfig, error) {
	f, err := os.Open(path)
	if err != nil {
		return ServiceConfig{}, fmt.Errorf("read the system proxy helper config: %w", err)
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, 64<<10))
	dec.DisallowUnknownFields()
	var cfg ServiceConfig
	if err := dec.Decode(&cfg); err != nil {
		return ServiceConfig{}, fmt.Errorf("decode the system proxy helper config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return ServiceConfig{}, err
	}
	normalized, err := ValidateProxy(cfg.Proxy)
	if err != nil {
		return ServiceConfig{}, err
	}
	cfg.Proxy = normalized
	return cfg, nil
}

// Request is one helper call. Apply carries the loopback proxy URL; Revert and
// Status take no value. Status may carry the current proxy only to report drift.
type Request struct {
	Op    string `json:"op"`
	Proxy string `json:"proxy,omitempty"`
}

// Response is one helper result. It never contains a proxy value.
type Response struct {
	OK      bool        `json:"ok"`
	Applied bool        `json:"applied,omitempty"`
	Changed bool        `json:"changed,omitempty"`
	Files   []FileState `json:"files,omitempty"`
	Notice  string      `json:"notice,omitempty"`
	Error   string      `json:"error,omitempty"`
}

// RemoteError is a validated helper refusal. Its message is intentionally
// limited to the helper's fixed safe text.
type RemoteError struct{ Message string }

func (e *RemoteError) Error() string { return e.Message }

// Run is the hidden `__systemproxy-service` entrypoint. It reads one request
// from the socket-activated stdin, verifies the connecting uid against the
// root-owned config, and exits. StandardInput/StandardOutput are the accepted
// connection; no network listener is opened by this process.
func Run(ctx context.Context, configPath string, paths Paths, stdin *os.File, stdout io.Writer) error {
	cfg, err := LoadServiceConfig(configPath)
	if err != nil {
		return err
	}
	uid, err := peerUID(stdin)
	if err != nil {
		return fmt.Errorf("read the system proxy helper peer credentials: %w", err)
	}
	return Handle(ctx, stdin, stdout, uid, cfg.AllowedUID, cfg.Proxy, paths)
}

func peerUID(file *os.File) (int, error) {
	if file == nil {
		return 0, errors.New("no socket stdin")
	}
	cred, err := syscall.GetsockoptUcred(int(file.Fd()), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	if err != nil {
		return 0, err
	}
	return int(cred.Uid), nil
}

// Handle serves one request. It is exported for tests and for the service
// entrypoint; callers must pass the authenticated peer uid.
func Handle(ctx context.Context, r io.Reader, w io.Writer, peerUID, allowedUID int, configuredProxy string, paths Paths) error {
	if peerUID != allowedUID {
		_ = writeResponse(w, Response{Error: "the system proxy helper is not available to this user"})
		return &RemoteError{Message: "peer uid is not allowed"}
	}
	dec := json.NewDecoder(io.LimitReader(r, maxRequestBytes))
	dec.DisallowUnknownFields()
	var req Request
	if err := dec.Decode(&req); err != nil {
		_ = writeResponse(w, Response{Error: "invalid system proxy helper request"})
		return &RemoteError{Message: "invalid request"}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var result Result
	var err error
	switch req.Op {
	case "apply":
		if req.Proxy != "" {
			normalized, validateErr := ValidateProxy(req.Proxy)
			if validateErr != nil || normalized != configuredProxy {
				err = &RemoteError{Message: "the system proxy helper is configured for a different listener; rerun 'sudo routelatch env system setup'"}
			}
		}
		if err == nil {
			result, err = Apply(paths, configuredProxy)
		}
	case "revert":
		result, err = Revert(paths)
	case "status":
		statusProxy := configuredProxy
		if req.Proxy != "" {
			statusProxy = req.Proxy
		}
		result, err = Inspect(paths, statusProxy)
	default:
		err = &RemoteError{Message: "unknown system proxy helper operation"}
	}
	if err != nil {
		message := safeErrorMessage(err)
		_ = writeResponse(w, Response{Error: message})
		return err
	}
	return writeResponse(w, Response{
		OK: true, Applied: result.Applied, Changed: result.Changed,
		Files: result.Files, Notice: result.Notice,
	})
}

func safeErrorMessage(err error) string {
	var conflict *ConflictError
	var remote *RemoteError
	switch {
	case errors.As(err, &conflict):
		return conflict.Error()
	case errors.As(err, &remote):
		return remote.Message
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "the system proxy helper request was cancelled"
	default:
		return "the system proxy helper could not complete the request"
	}
}

func writeResponse(w io.Writer, resp Response) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	_, err = w.Write(raw)
	return err
}
