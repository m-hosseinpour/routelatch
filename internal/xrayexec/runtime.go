package xrayexec

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"routelatch/internal/contract"
)

const (
	defaultStartTimeout   = 10 * time.Second
	defaultStopTimeout    = 5 * time.Second
	defaultVersionTimeout = 5 * time.Second
	dialProbeTimeout      = 150 * time.Millisecond
	readyPollInterval     = 25 * time.Millisecond
	configFileName        = "xray.json"
	// stagingConfigFileName is used only while a replacement process is being
	// prepared before TUN bypass switching; it is atomically promoted to the
	// canonical config after readiness and never remains during steady state.
	stagingConfigFileName = ".xray-next.json"
	socksVersion          = 0x05
	socksUserPassMethod   = 0x02
)

// Options names the one executable RouteLatch is allowed to run and a private
// directory for the generated config. Both are supplied by the caller: the
// package never searches PATH for a binary or invents a machine-specific path.
type Options struct {
	Executable string
	ConfigDir  string
	LogLevel   string
	// BypassInterface is set by RouteLatch only while TUN coverage is active;
	// it becomes streamSettings.sockopt.interface on every supplied outbound
	// and is never read from an import.
	BypassInterface string
}

// Status is a small, credential-free view of the runtime.
type Status struct {
	Healthy   bool
	Running   bool
	Exits     int
	PID       int
	StartedAt time.Time
}

// Runtime is one managed Xray process. It owns no process-global state and
// publishes a handoff only after the process accepts a TCP connection on every
// generated loopback inbound.
// configDirLocks serializes every config file mutation and cleanup for one
// ConfigDir across all Runtime instances in this process. Replacement starts a
// second Runtime while the old one can still supervise a crashed child, so
// hash-checked unlink and promotion must be atomic with respect to each other.
var configDirLocks sync.Map // map[string]*sync.Mutex

func configDirLock(dir string) *sync.Mutex {
	key := filepath.Clean(dir)
	saved, _ := configDirLocks.LoadOrStore(key, &sync.Mutex{})
	return saved.(*sync.Mutex)
}

type Runtime struct {
	mu       sync.Mutex
	opts     Options
	proc     *process
	stopCh   chan struct{}
	handoffs map[string]contract.SidecarHandoff
	byID     map[string]string
	healthy  bool
	started  time.Time
	exits    int
	startSeq uint64
	// configPath/configHash identify the credential file this runtime owns.
	// Cleanup only removes a file whose bytes still match configHash, so stopping
	// an old runtime can never delete the config of its replacement.
	configPath string
	configHash [sha256.Size]byte

	// Test-only hooks; production leaves them nil.
	testBeforePromote    func()
	testAfterConfigMatch func()

	startTimeout time.Duration
	stopTimeout  time.Duration
}

// process is one started executable and the signal that its Wait call
// returned. err is written before done is closed, so a receiver after <-done
// observes it safely.
type process struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

// New validates the caller-supplied paths. A missing executable is not an
// error here: Sync then fails closed and Healthy stays false. A non-absolute
// executable is refused because exec.Command would otherwise search PATH.
func New(opts Options) (*Runtime, error) {
	if strings.TrimSpace(opts.ConfigDir) == "" {
		return nil, &contract.Failure{
			Kind:    contract.ImportInvalid,
			Path:    contract.PathLocal,
			Op:      "xrayexec.new",
			Message: "an Xray config directory is required",
		}
	}
	if executable := strings.TrimSpace(opts.Executable); executable != "" && !filepath.IsAbs(executable) {
		return nil, &contract.Failure{
			Kind:    contract.ImportInvalid,
			Path:    contract.PathLocal,
			Op:      "xrayexec.new",
			Message: "the Xray executable must be an absolute path",
		}
	}
	if info, err := os.Lstat(opts.ConfigDir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, &contract.Failure{
			Kind:    contract.ImportInvalid,
			Path:    contract.PathLocal,
			Op:      "xrayexec.new",
			Message: "the Xray config directory must not be a symbolic link",
		}
	}
	return &Runtime{
		opts:         opts,
		startTimeout: defaultStartTimeout,
		stopTimeout:  defaultStopTimeout,
	}, nil
}

// Sync regenerates the whole config and restarts the process. There is no
// add/remove-outbound RPC, so even one changed exit rebuilds everything. Any
// failure leaves no published handoff and Healthy false.
func (r *Runtime) Sync(ctx context.Context, exits []Exit) error {
	return r.sync(ctx, exits, false)
}

// SyncReplacing starts a new process for a replacement while preserving the
// previous runtime's canonical config until the new process is ready. The new
// config is staged privately, then atomically promoted to xray.json before
// publishing; a failure removes only the staging file. This keeps an old
// runtime's required config intact while TUN bypass switching starts the new
// process before stopping the old one.
func (r *Runtime) SyncReplacing(ctx context.Context, exits []Exit) error {
	return r.sync(ctx, exits, true)
}

func (r *Runtime) sync(ctx context.Context, exits []Exit, replacing bool) error {
	r.mu.Lock()
	// A newer Sync or a Stop closes the previous stop channel, which makes the
	// earlier start fail closed instead of publishing over newer state.
	if r.stopCh != nil {
		close(r.stopCh)
	}
	stopCh := make(chan struct{})
	r.stopCh = stopCh
	r.startSeq++
	startSeq := r.startSeq
	stopCtx, cancel := context.WithTimeout(context.Background(), r.stopTimeout)
	r.stopLocked(stopCtx)
	cancel()
	r.mu.Unlock()

	if len(exits) == 0 {
		r.abandonStart(startSeq)
		return nil
	}
	gen, err := Generate(exits, GenerateOptions{
		LogLevel:        r.opts.LogLevel,
		BypassInterface: r.opts.BypassInterface,
	})
	if err != nil {
		r.abandonStart(startSeq)
		return err
	}
	fileName := configFileName
	if replacing {
		fileName = stagingConfigFileName
	}
	path, err := writeConfigNamed(r.opts.ConfigDir, fileName, gen.Raw)
	if err != nil {
		r.abandonStart(startSeq)
		return runtimeFailure("the Xray config could not be written", err)
	}
	hash := sha256.Sum256(gen.Raw)
	r.mu.Lock()
	if r.startSeq != startSeq || r.stopCh != stopCh {
		r.mu.Unlock()
		removeConfigFile(path, hash, nil)
		return &contract.Failure{
			Kind:    contract.Canceled,
			Path:    contract.PathLocal,
			Op:      "xrayexec.sync",
			Message: "the Xray start was stopped before it was published",
		}
	}
	r.configPath = path
	r.configHash = hash
	r.mu.Unlock()
	executable := strings.TrimSpace(r.opts.Executable)
	if executable == "" {
		r.abandonStart(startSeq)
		return runtimeFailure("the Xray executable is not configured", nil)
	}

	// exec.Command (not CommandContext): the process must outlive the Sync
	// call. ctx bounds only the readiness wait; the engine cancels it as soon
	// as Sync returns, and the process is stopped explicitly by Stop/Sync.
	proc, err := startProcess(executable, "run", "-c", path)
	if err != nil {
		r.abandonStart(startSeq)
		return runtimeFailure("the Xray process could not be started", err)
	}

	// The mutex is intentionally not held across the readiness wait, so Stop
	// can interrupt a start that has not published anything yet.
	if err := waitReady(ctx, stopCh, gen.Handoffs, proc, r.startTimeout); err != nil {
		stopProcess(proc, r.stopTimeout)
		r.abandonStart(startSeq)
		return err
	}
	byID := make(map[string]string, len(exits))
	for _, exit := range exits {
		byID[exit.ID] = exit.Tag
	}
	r.mu.Lock()
	if r.stopCh != stopCh {
		r.mu.Unlock()
		stopProcess(proc, r.stopTimeout)
		r.abandonStart(startSeq)
		return &contract.Failure{
			Kind:    contract.Canceled,
			Path:    contract.PathLocal,
			Op:      "xrayexec.sync",
			Message: "the Xray start was stopped before it was published",
		}
	}
	if replacing {
		if r.testBeforePromote != nil {
			r.testBeforePromote()
		}
		canonical := filepath.Join(r.opts.ConfigDir, configFileName)
		lock := configDirLock(r.opts.ConfigDir)
		lock.Lock()
		renameErr := os.Rename(path, canonical)
		if renameErr == nil {
			// The rename is already visible and belongs to the process about to be
			// published; a directory sync failure must not strand that active config.
			_ = syncDir(r.opts.ConfigDir)
		}
		lock.Unlock()
		if renameErr != nil {
			r.mu.Unlock()
			stopProcess(proc, r.stopTimeout)
			r.abandonStart(startSeq)
			return runtimeFailure("the Xray replacement config could not be installed", renameErr)
		}
		r.configPath = canonical
	}
	r.stopCh = nil
	r.proc = proc
	r.handoffs = gen.Handoffs
	r.byID = byID
	r.healthy = true
	r.started = time.Now()
	r.exits = len(exits)
	r.mu.Unlock()
	go r.supervise(proc)
	return nil
}

// abandonStart releases the in-flight marker and removes the credential-bearing
// config, but only when no newer Sync has taken ownership of the directory. A
// Stop does not supersede the sequence, so a start stopped mid-flight still
// cleans up after itself.
func (r *Runtime) abandonStart(startSeq uint64) bool {
	r.mu.Lock()
	owned := r.startSeq == startSeq
	if owned {
		r.stopCh = nil
		r.clearOwnedConfigLocked()
	}
	r.mu.Unlock()
	return owned
}

// Handoff returns the endpoint of one explicit outbound tag. An unknown tag is
// never a cue to pick another exit, and an unhealthy runtime publishes nothing.
func (r *Runtime) Handoff(tag string) (contract.SidecarHandoff, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.healthy {
		return contract.SidecarHandoff{}, false
	}
	handoff, ok := r.handoffs[tag]
	if !ok {
		return contract.SidecarHandoff{}, false
	}
	return handoff, true
}

// HandoffByID returns the endpoint of the exit with one stable application ID.
// It is the same handoff as Handoff(tag); the ID is the identity the caller used
// when it built the exit list.
func (r *Runtime) HandoffByID(id string) (contract.SidecarHandoff, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.healthy {
		return contract.SidecarHandoff{}, false
	}
	tag, ok := r.byID[id]
	if !ok {
		return contract.SidecarHandoff{}, false
	}
	handoff, ok := r.handoffs[tag]
	if !ok {
		return contract.SidecarHandoff{}, false
	}
	return handoff, true
}

func (r *Runtime) Healthy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.healthy
}

// Status reports whether the process is running and how many exits it was
// generated for. It never returns credentials or destinations.
func (r *Runtime) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	status := Status{
		Healthy:   r.healthy,
		Running:   r.proc != nil,
		Exits:     r.exits,
		StartedAt: r.started,
	}
	if r.proc != nil && r.proc.cmd.Process != nil {
		status.PID = r.proc.cmd.Process.Pid
	}
	return status
}

// Stop terminates the process and withdraws every handoff. It is idempotent.
func (r *Runtime) Stop(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopCh != nil {
		close(r.stopCh)
		r.stopCh = nil
	}
	waitCtx := ctx
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, r.stopTimeout)
		defer cancel()
	}
	r.stopLocked(waitCtx)
	r.clearOwnedConfigLocked()
	if err := waitCtx.Err(); err != nil {
		return &contract.Failure{
			Kind:    contract.Canceled,
			Path:    contract.PathLocal,
			Op:      "xrayexec.stop",
			Message: "the Xray stop did not finish before the caller's deadline",
			Err:     err,
		}
	}
	return nil
}

func (r *Runtime) stopLocked(ctx context.Context) {
	proc := r.proc
	r.proc = nil
	r.handoffs = nil
	r.byID = nil
	r.healthy = false
	r.started = time.Time{}
	r.exits = 0
	if proc != nil {
		kill(proc)
		select {
		case <-proc.done:
		case <-ctx.Done():
		}
	}
}

// supervise handles a process that exits after Sync published the handoffs. It
// withdraws every handoff, because one process serves all exits and a partial
// publication would route around a dead exit.
func (r *Runtime) supervise(proc *process) {
	<-proc.done
	r.mu.Lock()
	if r.proc == proc {
		r.proc = nil
		r.handoffs = nil
		r.byID = nil
		r.healthy = false
		r.started = time.Time{}
		r.exits = 0
		// The process is gone, so its credential config must not remain on disk.
		// Ownership matching prevents an old runtime from removing a replacement's
		// canonical config.
		r.clearOwnedConfigLocked()
	}
	r.mu.Unlock()
}

func startProcess(executable string, args ...string) (*process, error) {
	cmd := exec.Command(executable, args...)
	// The child leads its own process group so Stop can signal every helper it
	// spawns, not only the direct child. Pdeathsig kills the child if RouteLatch
	// dies abruptly, so an external process cannot outlive a crashed parent.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	// Discard both sinks: Xray log lines can name destinations or credentials,
	// which D21 forbids recording anywhere.
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	proc := &process{cmd: cmd, done: make(chan struct{})}
	go func() {
		proc.err = cmd.Wait()
		close(proc.done)
	}()
	return proc, nil
}

// kill signals the child's whole process group. Setpgid makes the group ID
// equal to the leader's PID; the direct kill is a fallback for a process that
// already left the group.
func kill(proc *process) {
	if proc == nil || proc.cmd == nil || proc.cmd.Process == nil {
		return
	}
	pid := proc.cmd.Process.Pid
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		_ = proc.cmd.Process.Kill()
	}
}

func stopProcess(proc *process, timeout time.Duration) {
	kill(proc)
	waitOrTimeout(proc, timeout)
}

func waitOrTimeout(proc *process, timeout time.Duration) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-proc.done:
	case <-timer.C:
	}
}

// waitReady proves that every generated loopback inbound accepts a TCP
// connection and completes an authenticated SOCKS5 handshake with that
// inbound's credentials. It never sends a CONNECT, so it does not reach any
// destination; a non-SOCKS process or a squatter on the port fails closed.
func waitReady(ctx context.Context, stopCh <-chan struct{}, handoffs map[string]contract.SidecarHandoff, proc *process, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	for {
		select {
		case <-proc.done:
			return runtimeFailure("the Xray process exited before it was ready", proc.err)
		case <-ctx.Done():
			return &contract.Failure{
				Kind:    contract.Canceled,
				Path:    contract.PathLocal,
				Op:      "xrayexec.sync",
				Message: "the Xray start was canceled",
				Err:     ctx.Err(),
			}
		case <-stopCh:
			return &contract.Failure{
				Kind:    contract.Canceled,
				Path:    contract.PathLocal,
				Op:      "xrayexec.sync",
				Message: "the Xray start was stopped",
			}
		default:
		}
		all := true
		for _, handoff := range handoffs {
			if !time.Now().Before(deadline) {
				all = false
				break
			}
			if err := probeSOCKS(handoff); err != nil {
				all = false
				break
			}
		}
		if all {
			return nil
		}
		if !time.Now().Before(deadline) {
			return runtimeFailure("the Xray process did not become ready in time", nil)
		}
		time.Sleep(readyPollInterval)
	}
}

// probeSOCKS authenticates to one inbound with its generated username and
// password. The exchange stops after the auth reply: no CONNECT and no
// destination is ever sent.
func probeSOCKS(handoff contract.SidecarHandoff) error {
	if len(handoff.Username) > 255 || len(handoff.Password) > 255 {
		return fmt.Errorf("handoff credentials are too long")
	}
	conn, err := net.DialTimeout("tcp", handoff.Address, dialProbeTimeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(dialProbeTimeout))

	if _, err := conn.Write([]byte{socksVersion, 0x01, socksUserPassMethod}); err != nil {
		return err
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return err
	}
	if reply[0] != socksVersion || reply[1] != socksUserPassMethod {
		return fmt.Errorf("inbound did not select username/password authentication")
	}

	auth := make([]byte, 0, 3+len(handoff.Username)+len(handoff.Password))
	auth = append(auth, 0x01, byte(len(handoff.Username)))
	auth = append(auth, handoff.Username...)
	auth = append(auth, byte(len(handoff.Password)))
	auth = append(auth, handoff.Password...)
	if _, err := conn.Write(auth); err != nil {
		return err
	}
	if _, err := io.ReadFull(conn, reply); err != nil {
		return err
	}
	if reply[0] != 0x01 || reply[1] != 0x00 {
		return fmt.Errorf("inbound rejected the generated handoff credentials")
	}
	return nil
}

// writeConfig writes the canonical config atomically and keeps the credentials
// in it readable only by the owner. A partial document is never handed to exec.
func writeConfig(dir string, raw []byte) (string, error) {
	return writeConfigNamed(dir, configFileName, raw)
}

func writeConfigNamed(dir, fileName string, raw []byte) (string, error) {
	lock := configDirLock(dir)
	lock.Lock()
	defer lock.Unlock()
	if err := prepareDir(dir); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".xray-*.json")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	final := filepath.Join(dir, fileName)
	if err := os.Rename(tmpName, final); err != nil {
		return "", err
	}
	if err := syncDir(dir); err != nil {
		_ = os.Remove(final)
		return "", err
	}
	ok = true
	return final, nil
}

// prepareDir refuses a symlinked config directory and forces owner-only access.
func prepareDir(dir string) error {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("config directory is a symbolic link")
	}
	if !info.IsDir() {
		return fmt.Errorf("config path is not a directory")
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func syncDir(dir string) error {
	handle, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer handle.Close()
	return handle.Sync()
}

// removeConfigFile removes path only while it still contains the exact bytes
// this runtime wrote. That ownership check keeps overwriting replacement configs
// safe when the old runtime later stops or fails.
func removeConfigFile(path string, hash [sha256.Size]byte, afterMatch func()) {
	if strings.TrimSpace(path) == "" {
		return
	}
	lock := configDirLock(filepath.Dir(path))
	lock.Lock()
	defer lock.Unlock()
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if sha256.Sum256(raw) != hash {
		return
	}
	if afterMatch != nil {
		afterMatch()
	}
	_ = os.Remove(path)
}

func (r *Runtime) clearOwnedConfigLocked() {
	path, hash := r.configPath, r.configHash
	r.configPath = ""
	r.configHash = [sha256.Size]byte{}
	removeConfigFile(path, hash, r.testAfterConfigMatch)
}

// ClearStaleConfig removes credential-bearing config files left behind by an
// abrupt process death. It only acts on a real (non-symlink) config directory
// and names this package owns; a live service calls it at startup before
// constructing a fresh runtime.
func ClearStaleConfig(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	lock := configDirLock(dir)
	lock.Lock()
	defer lock.Unlock()
	info, err := os.Lstat(dir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == configFileName || name == stagingConfigFileName ||
			(strings.HasPrefix(name, ".xray-") && strings.HasSuffix(name, ".json")) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

func runtimeFailure(message string, cause error) error {
	return &contract.Failure{
		Kind:    contract.Internal,
		Path:    contract.PathLocal,
		Op:      "xrayexec.runtime",
		Message: message,
		Err:     cause,
	}
}
