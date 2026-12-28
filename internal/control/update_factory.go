package control

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/update"
)

// UpdateChecker is the release-check seam. Production uses the real GitHub
// checker; tests inject a fake so no request leaves the process.
type UpdateChecker interface {
	Check(ctx context.Context, engine update.Engine, current string) update.Status
}

// UpdateInstaller is the verified-install seam. Production writes below
// <state-dir>/engines, the same root the external Xray engine uses.
type UpdateInstaller interface {
	Install(ctx context.Context, release update.Release, platform update.Platform) (update.InstallResult, error)
	Current(engine update.Engine) (string, error)
	CurrentPath(engine update.Engine) (string, error)
	Dir() string
}

// UpdateParts is the pair a factory builds for one service.
type UpdateParts struct {
	Checker   UpdateChecker
	Installer UpdateInstaller
}

// UpdateDial is the service's egress-aware dial function. It binds non-loopback
// dials to the physical interface while TUN is active, exactly like the
// subscription fetcher, so a release check never loops through TUN.
type UpdateDial func(ctx context.Context, network, address string) (net.Conn, error)

// UpdateFactory builds the production checker and installer. The service calls
// it with its egress dial seam; a nil dial keeps ordinary direct dials.
type UpdateFactory func(dial UpdateDial) (UpdateParts, error)

// UpdateFactoryConfig configures the production factory. StateDir is required;
// BaseURL is a test seam for a loopback release endpoint.
type UpdateFactoryConfig struct {
	StateDir string
	BaseURL  string
}

// NewUpdateFactory returns the production factory. The installer root is the
// same <StateDir>/engines the external engine's current pointers live under.
func NewUpdateFactory(cfg UpdateFactoryConfig) UpdateFactory {
	return func(dial UpdateDial) (UpdateParts, error) {
		stateDir := strings.TrimSpace(cfg.StateDir)
		if stateDir == "" {
			return UpdateParts{}, &contract.Failure{
				Kind: contract.Internal, Path: contract.PathLocal, Op: "control.updates",
				Message: "the state directory is unknown, so the engine install root cannot be resolved",
			}
		}
		var dialFn func(context.Context, string, string) (net.Conn, error)
		if dial != nil {
			dialFn = dial
		}
		checker, err := update.NewChecker(update.CheckerConfig{
			BaseURL:     cfg.BaseURL,
			Platform:    update.HostPlatform(),
			DialContext: dialFn,
		})
		if err != nil {
			return UpdateParts{}, err
		}
		installer, err := update.NewInstaller(update.InstallerConfig{
			Dir:         filepath.Join(stateDir, externalEnginesDirName),
			DialContext: dialFn,
		})
		if err != nil {
			return UpdateParts{}, err
		}
		return UpdateParts{Checker: checker, Installer: installer}, nil
	}
}

// updateDial is the egress-aware dial the factory receives. The controller is
// inactive without TUN, so the same seam is safe in every mode.
func (s *Service) updateDial() UpdateDial {
	if s.bypass == nil {
		return nil
	}
	return s.bypass.Dialer(update.DefaultCheckTimeout).DialContext
}

func (s *Service) initUpdates(opts Options) {
	if opts.UpdateChecker != nil {
		s.updateChecker = opts.UpdateChecker
	}
	if opts.UpdateInstaller != nil {
		s.updateInstaller = opts.UpdateInstaller
	}
	if opts.UpdateFactory == nil {
		return
	}
	parts, err := opts.UpdateFactory(s.updateDial())
	if err != nil {
		s.logger.Logf(levelWarning, "updates.init", "automatic update checks are unavailable: %s", err.Error())
		return
	}
	if s.updateChecker == nil {
		s.updateChecker = parts.Checker
	}
	if s.updateInstaller == nil {
		s.updateInstaller = parts.Installer
	}
}

// updateState is the service's in-memory release-check cache. It is never
// persisted: a restart starts with "not checked".
type updateState struct {
	mu         sync.Mutex
	checking   bool
	checkedAt  time.Time
	statuses   map[update.Engine]update.Status
	actionErrs map[update.Engine]string
	// installed records a verified install that the running engine has not
	// picked up yet. Status uses it so the just-installed version is not
	// reported as a newer release than itself.
	installed map[update.Engine]installedEngine
	// engineInstall* is the bounded retry ledger for a missing mandatory Xray
	// binary. It is in-memory only; a restart tries once again at startup.
	engineInstallPending  bool
	engineInstallRunning  bool
	engineInstallAttempts int
	engineInstallNext     time.Time
	engineInstallLastErr  string
}

type installedEngine struct {
	version string
	path    string
	at      time.Time
}
