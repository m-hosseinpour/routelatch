package control

import (
	"context"
	"errors"
	"path/filepath"

	"routelatch/internal/contract"
	"routelatch/internal/macrand"
)

// Stable reasons for the MAC surface. They are detail values, not ErrorKinds:
// the frozen error vocabulary stays unchanged.
const (
	ReasonMACUnavailable    = "mac_unavailable"
	ReasonMACRequiresTunOff = "mac_requires_tun_off"
)

// MACController is the narrow seam for the MAC randomization layer. It mirrors
// the operations the service exposes and keeps the journal directory out of
// callers, so tests can inject a fake without nmcli or NetworkManager.
type MACController interface {
	Status(ctx context.Context) (macrand.Status, error)
	Apply(ctx context.Context, mode macrand.Mode) (macrand.Result, error)
	Revert(ctx context.Context) (macrand.Result, error)
	Reset(force bool) (macrand.Discarded, error)
}

// NewMACController is the production factory. It constructs the macrand client
// and fixes the journal/data directory to <StateDir>/mac; macrand itself adds
// its private journal subdirectory there.
func NewMACController(stateDir string) MACController {
	return &macController{
		client: macrand.NewClient(),
		dir:    filepath.Join(stateDir, "mac"),
	}
}

type macController struct {
	client *macrand.Client
	dir    string
}

func (c *macController) Status(ctx context.Context) (macrand.Status, error) {
	return c.client.Status(ctx)
}

func (c *macController) Apply(ctx context.Context, mode macrand.Mode) (macrand.Result, error) {
	return c.client.Apply(ctx, mode, c.dir)
}

func (c *macController) Revert(ctx context.Context) (macrand.Result, error) {
	return c.client.Revert(ctx, c.dir)
}

func (c *macController) Reset(force bool) (macrand.Discarded, error) {
	return c.client.DiscardJournal(c.dir, force)
}

// macControllerOrFailure reports the feature as unavailable when this process
// has no MAC seam. It never falls back to a real client.
func (s *Service) macControllerOrFailure() (MACController, error) {
	if s.mac == nil {
		return nil, &OpError{
			Kind:    contract.Unsupported,
			Message: "MAC randomization is not available in this process",
			Detail:  map[string]any{"reason": ReasonMACUnavailable},
		}
	}
	return s.mac, nil
}

// macStatusOp is always allowed: it is read-only and reports the active
// profile's stored and live addresses.
func (s *Service) macStatusOp(ctx context.Context) (macrand.Status, error) {
	c, err := s.macControllerOrFailure()
	if err != nil {
		return macrand.Status{}, err
	}
	st, err := c.Status(ctx)
	if err != nil {
		return macrand.Status{}, macOperationError("control.mac.status", err)
	}
	return st, nil
}

func (s *Service) macApplyOp(ctx context.Context, raw string) (macrand.Result, error) {
	mode := macrand.Mode(raw)
	if !mode.Valid() {
		return macrand.Result{}, usage("mac_mode must be stable or random")
	}
	if err := s.macRequireTunOff(ctx); err != nil {
		return macrand.Result{}, err
	}
	c, err := s.macControllerOrFailure()
	if err != nil {
		return macrand.Result{}, err
	}
	res, err := c.Apply(ctx, mode)
	if err != nil {
		return macrand.Result{}, macOperationError("control.mac.apply", err)
	}
	return res, nil
}

func (s *Service) macRevertOp(ctx context.Context) (macrand.Result, error) {
	if err := s.macRequireTunOff(ctx); err != nil {
		return macrand.Result{}, err
	}
	c, err := s.macControllerOrFailure()
	if err != nil {
		return macrand.Result{}, err
	}
	res, err := c.Revert(ctx)
	if err != nil {
		return macrand.Result{}, macOperationError("control.mac.revert", err)
	}
	return res, nil
}

// macResetOp discards the journal without contacting NetworkManager, so it is
// allowed while TUN is active. The explicit force acknowledgement is required
// because the journal is the only record of the previous cloned MAC.
func (s *Service) macResetOp(force bool) (macrand.Discarded, error) {
	if !force {
		return macrand.Discarded{}, usage("mac reset requires explicit force: the journal is the only record of the previous cloned MAC")
	}
	c, err := s.macControllerOrFailure()
	if err != nil {
		return macrand.Discarded{}, err
	}
	discarded, err := c.Reset(true)
	if err != nil {
		return macrand.Discarded{}, macOperationError("control.mac.reset", err)
	}
	return discarded, nil
}

// macRequireTunOff enforces the one safety rule that cannot be delegated to the
// MAC layer: switching the cloned MAC reactivates the link, which would tear
// down TUN coverage. A transition is refused too, because its final state is
// not yet known.
func (s *Service) macRequireTunOff(ctx context.Context) error {
	st := s.tunStatusRaw(ctx, s.Snapshot())
	switch st.State {
	case contract.TunOn, contract.TunStarting, contract.TunStopping:
		return &OpError{
			Kind:    contract.Unsupported,
			Message: "MAC randomization requires TUN to be off: changing the MAC reconnects the link and would break TUN",
			Detail: map[string]any{
				"reason":    ReasonMACRequiresTunOff,
				"tun_state": string(st.State),
			},
		}
	}
	return nil
}

// macOperationError keeps the frozen ErrorKind set and reports a fixed message
// per failed step. nmcli detail stays in Cause and is never printed raw.
func macOperationError(op string, err error) error {
	var stepErr *macrand.StepError
	step := ""
	if errors.As(err, &stepErr) {
		step = stepErr.Step
	}
	detail := map[string]any{}
	if step != "" {
		detail["step"] = step
	}
	kind := contract.Unsupported
	switch {
	case errors.Is(err, macrand.ErrInvalidInput):
		return usage("MAC request is invalid")
	case errors.Is(err, macrand.ErrTimeout):
		kind = contract.Timeout
	case errors.Is(err, macrand.ErrJournal):
		kind = contract.StateCorrupt
	case errors.Is(err, macrand.ErrPermission),
		errors.Is(err, macrand.ErrUnsupported),
		errors.Is(err, macrand.ErrUnmanaged),
		errors.Is(err, macrand.ErrNoTarget),
		errors.Is(err, macrand.ErrAmbiguous),
		errors.Is(err, macrand.ErrPending),
		errors.Is(err, macrand.ErrConflict),
		errors.Is(err, macrand.ErrProfileMissing),
		errors.Is(err, macrand.ErrBusy):
		kind = contract.Unsupported
	default:
		kind = contract.Internal
	}
	return &OpError{Kind: kind, Message: macStepMessage(step), Detail: detail, Cause: err}
}

func macStepMessage(step string) string {
	switch step {
	case macrand.StepDiscover:
		return "no active Wi-Fi or Ethernet connection could be selected behind the default route"
	case macrand.StepStatus:
		return "the MAC state could not be read"
	case macrand.StepPerm:
		return "NetworkManager does not allow promptless profile modification; MAC control is unavailable"
	case macrand.StepLock:
		return "another MAC operation is already running"
	case macrand.StepJournal:
		return "the MAC journal is unreadable, unsafe or conflicts with the profile"
	case macrand.StepModify:
		return "NetworkManager refused the cloned-MAC change"
	case macrand.StepActivate:
		return "the connection could not be reactivated after the MAC change"
	case macrand.StepVerify:
		return "the live address could not be verified after the MAC change"
	case macrand.StepRollback:
		return "the previous MAC value could not be restored"
	default:
		return "MAC operation failed"
	}
}
