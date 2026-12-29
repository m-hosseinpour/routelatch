// Package setup installs and removes the small privileged helper that writes
// the APT/DNF5 proxy drop-ins (D62). It is reached only through the CLI:
// `sudo routelatch env system setup` and `sudo routelatch env system uninstall`.
// The management socket never installs it, and no package ships the units.
//
// The helper is socket-activated with one process per request, runs as root in
// a strict systemd sandbox, reads one root-owned config, and writes only the
// two fixed files owned by internal/systemproxy. It never accepts a path or an
// arbitrary configuration value from the engine.
package setup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/platform"
	"routelatch/internal/systemproxy"
)

const (
	// ServiceUnitName is the socket-activated per-request service template.
	ServiceUnitName = "routelatch-proxy@.service"
	// SocketUnitName is the long-lived listening socket.
	SocketUnitName = "routelatch-proxy.socket"
	// OwnershipMarker is the first-line comment of every unit file setup owns.
	OwnershipMarker = "# Managed by RouteLatch env system setup"

	maxFileBytes = 64 << 10
	unitMode     = 0o644
	binaryMode   = 0o755
	dirMode      = 0o755
	socketWait   = 5 * time.Second
)

const tmpfilesName = "routelatch-proxy.conf"

// Paths are the fixed installed locations. Tests replace every path with a
// private tree so no test writes /etc, /usr or /run.
type Paths struct {
	ServiceUnit string
	SocketUnit  string
	Config      string
	Binary      string
	Tmpfiles    string
	RuntimeDir  string
}

// DefaultPaths is the production layout.
func DefaultPaths() Paths {
	return Paths{
		ServiceUnit: "/etc/systemd/system/" + ServiceUnitName,
		SocketUnit:  "/etc/systemd/system/" + SocketUnitName,
		Config:      systemproxy.DefaultConfigPath,
		Binary:      "/usr/libexec/routelatch/proxy-service",
		Tmpfiles:    "/etc/tmpfiles.d/" + tmpfilesName,
		RuntimeDir:  systemproxy.RuntimeDir,
	}
}

// Status is the JSON payload of setup and uninstall.
type Status struct {
	Unit       string   `json:"unit"`
	SocketUnit string   `json:"socket_unit"`
	Config     string   `json:"config"`
	Binary     string   `json:"binary"`
	Tmpfiles   string   `json:"tmpfiles"`
	AllowedUID int      `json:"allowed_uid"`
	Proxy      string   `json:"proxy,omitempty"`
	Changed    bool     `json:"changed"`
	Managed    bool     `json:"managed"`
	Removed    []string `json:"removed,omitempty"`
	Notice     string   `json:"notice,omitempty"`
}

// Manager owns the privileged install. External capabilities and filesystem
// roots are injectable for tests.
type Manager struct {
	Runner     platform.CommandRunner
	LookPath   func(string) (string, error)
	Getenv     func(string) string
	Euid       func() int
	Getuid     func() int
	Executable func() (string, error)
	Owner      func(string) (int, error)
	SyncDir    func(string) error
	Ready      func(path string, uid int) error

	Paths      Paths
	ProxyPaths systemproxy.Paths
	// Proxy is the single loopback listener fixed in the root-owned config.
	// Empty uses the documented default.
	Proxy string
}

// DefaultProxy is the documented loopback HTTP listener.
const DefaultProxy = "http://127.0.0.1:8317"

type fileState struct {
	Path    string
	Exists  bool
	Safe    bool
	Managed bool
	Content []byte
	Mode    os.FileMode
}

type snapshot struct {
	Path    string
	Exists  bool
	Content []byte
	Mode    os.FileMode
}

// Install converges the helper files and enables the socket. It is idempotent:
// identical files are not rewritten. A foreign file is never overwritten.
func (m *Manager) Install(ctx context.Context) (Status, error) {
	if runtime.GOOS != "linux" {
		return Status{}, unsupported("the system package-manager proxy helper is Linux/systemd-only")
	}
	if m.euid() != 0 {
		return Status{}, denied("env system setup must run as root; use 'sudo routelatch env system setup'")
	}
	uid, err := m.targetUID()
	if err != nil {
		return Status{}, err
	}
	proxy := strings.TrimSpace(m.Proxy)
	if proxy == "" {
		proxy = DefaultProxy
	}
	normalizedProxy, err := systemproxy.ValidateProxy(proxy)
	if err != nil {
		return Status{}, usageFailure("--proxy must be a plain http URL on a loopback IP literal", err)
	}
	proxy = normalizedProxy
	if _, err := m.lookPath("systemctl"); err != nil {
		return Status{}, unsupported("systemd (systemctl) is not available; install the helper on a systemd host")
	}
	if _, err := m.lookPath("systemd-tmpfiles"); err != nil {
		return Status{}, unsupported("systemd-tmpfiles is not available; install the helper on a complete systemd host")
	}
	source, err := m.executable()
	if err != nil {
		return Status{}, internalFailure("cannot locate the running RouteLatch binary", err)
	}

	service, err := m.readState(m.Paths.ServiceUnit)
	if err != nil {
		return Status{}, conflict("cannot inspect the existing system proxy service unit; nothing was changed", err)
	}
	socket, err := m.readState(m.Paths.SocketUnit)
	if err != nil {
		return Status{}, conflict("cannot inspect the existing system proxy socket unit; nothing was changed", err)
	}
	config, err := m.readState(m.Paths.Config)
	if err != nil {
		return Status{}, conflict("cannot inspect the existing system proxy helper config; nothing was changed", err)
	}
	tmpfiles, err := m.readState(m.Paths.Tmpfiles)
	if err != nil {
		return Status{}, conflict("cannot inspect the existing system proxy tmpfiles entry; nothing was changed", err)
	}
	binary, err := m.readState(m.Paths.Binary)
	if err != nil {
		return Status{}, conflict("cannot inspect the installed system proxy helper binary; nothing was changed", err)
	}

	desiredService, err := m.serviceUnit(uid)
	if err != nil {
		return Status{}, internalFailure("cannot build the system proxy service unit", err)
	}
	desiredSocket, err := m.socketUnit(uid)
	if err != nil {
		return Status{}, internalFailure("cannot build the system proxy socket unit", err)
	}
	desiredTmpfiles, err := m.tmpfilesEntry(uid)
	if err != nil {
		return Status{}, internalFailure("cannot build the system proxy tmpfiles entry", err)
	}
	if service.Exists && (!service.Safe || !service.Managed) {
		return Status{}, conflict("the system proxy service unit is a symlink, foreign file or lacks the RouteLatch marker; nothing was changed", nil)
	}
	if socket.Exists && (!socket.Safe || !socket.Managed) {
		return Status{}, conflict("the system proxy socket unit is a symlink, foreign file or lacks the RouteLatch marker; nothing was changed", nil)
	}
	if tmpfiles.Exists && (!tmpfiles.Safe || !tmpfiles.Managed) {
		return Status{}, conflict("the system proxy tmpfiles entry is a symlink, foreign file or lacks the RouteLatch marker; nothing was changed", nil)
	}
	var existingConfig systemproxy.ServiceConfig
	if config.Exists {
		if !config.Safe || json.Unmarshal(config.Content, &existingConfig) != nil ||
			existingConfig.Validate() != nil || existingConfig.AllowedUID != uid {
			return Status{}, conflict("an existing system proxy helper config is not the RouteLatch config for this user; nothing was changed", nil)
		}
		// An upgrade rerun without --proxy keeps the listener fixed by the
		// earlier root setup instead of silently resetting it to the default.
		if strings.TrimSpace(m.Proxy) == "" {
			if normalized, err := systemproxy.ValidateProxy(existingConfig.Proxy); err == nil {
				proxy = normalized
			}
		}
	}

	desiredConfig, err := json.Marshal(systemproxy.ServiceConfig{
		ManagedBy: systemproxy.ConfigManagedBy, AllowedUID: uid, Proxy: proxy,
	})
	if err != nil {
		return Status{}, internalFailure("cannot build the system proxy helper config", err)
	}
	desiredConfig = append(desiredConfig, '\n')

	serviceChanged := fileChanged(service, desiredService, unitMode)
	socketChanged := fileChanged(socket, desiredSocket, unitMode)
	configChanged := fileChanged(config, desiredConfig, unitMode)
	tmpfilesChanged := fileChanged(tmpfiles, desiredTmpfiles, unitMode)
	binaryChanged := true
	if binary.Exists {
		if !binary.Safe {
			return Status{}, conflict("the system proxy helper binary path is a symlink or not a regular file; nothing was changed", nil)
		}
		same, cmpErr := sameFile(m.Paths.Binary, source)
		if cmpErr != nil {
			return Status{}, conflict("cannot compare the existing system proxy helper binary; nothing was changed", cmpErr)
		}
		binaryChanged = !same || binary.Mode.Perm() != binaryMode
	}
	changed := serviceChanged || socketChanged || configChanged || tmpfilesChanged || binaryChanged
	snaps, err := m.beginInstall(
		field{path: m.Paths.Binary, changed: binaryChanged},
		field{path: m.Paths.Config, changed: configChanged},
		field{path: m.Paths.Tmpfiles, changed: tmpfilesChanged},
		field{path: m.Paths.SocketUnit, changed: socketChanged},
		field{path: m.Paths.ServiceUnit, changed: serviceChanged},
	)
	if err != nil {
		return Status{}, err
	}
	activated := false
	fail := func(cause error) (Status, error) {
		if rbErr := m.rollback(ctx, snaps, changed, activated); rbErr != nil {
			return Status{}, internalFailure("the system proxy helper install failed and its rollback was incomplete", errors.Join(cause, rbErr))
		}
		return Status{}, cause
	}
	if binaryChanged {
		if err := copyBinary(source, m.Paths.Binary); err != nil {
			return fail(err)
		}
	}
	if configChanged {
		if err := writeFile(m.Paths.Config, desiredConfig, unitMode); err != nil {
			return fail(err)
		}
	}
	if tmpfilesChanged {
		if err := writeFile(m.Paths.Tmpfiles, desiredTmpfiles, unitMode); err != nil {
			return fail(err)
		}
	}
	if socketChanged {
		if err := writeFile(m.Paths.SocketUnit, desiredSocket, unitMode); err != nil {
			return fail(err)
		}
	}
	if serviceChanged {
		if err := writeFile(m.Paths.ServiceUnit, desiredService, unitMode); err != nil {
			return fail(err)
		}
	}
	if err := os.MkdirAll(m.Paths.RuntimeDir, dirMode); err != nil {
		return fail(internalFailure("cannot create the system proxy runtime directory", err))
	}
	if tmpfilesChanged {
		if _, err := m.tmpfilesCreate(ctx, m.Paths.Tmpfiles); err != nil {
			return fail(err)
		}
	}
	if changed {
		if _, err := m.systemctl(ctx, "daemon-reload"); err != nil {
			return fail(err)
		}
	}
	activated = true
	if _, err := m.systemctl(ctx, "enable", "--now", SocketUnitName); err != nil {
		return fail(err)
	}
	if err := m.ready(filepath.Join(m.Paths.RuntimeDir, "control.sock"), uid); err != nil {
		return fail(err)
	}
	return Status{
		Unit: m.Paths.ServiceUnit, SocketUnit: m.Paths.SocketUnit,
		Config: m.Paths.Config, Binary: m.Paths.Binary, Tmpfiles: m.Paths.Tmpfiles,
		AllowedUID: uid, Proxy: proxy, Changed: changed, Managed: true,
	}, nil
}

// Uninstall stops the socket, removes the helper's package-manager drop-ins and
// then removes only files carrying the RouteLatch ownership marker. The
// engine's own state and unrelated files are never touched.
func (m *Manager) Uninstall(ctx context.Context) (Status, error) {
	if runtime.GOOS != "linux" {
		return Status{}, unsupported("the system package-manager proxy helper is Linux/systemd-only")
	}
	if m.euid() != 0 {
		return Status{}, denied("env system uninstall must run as root; use 'sudo routelatch env system uninstall'")
	}
	service, err := m.readState(m.Paths.ServiceUnit)
	if err != nil {
		return Status{}, conflict("cannot inspect the system proxy service unit; nothing was removed", err)
	}
	socket, err := m.readState(m.Paths.SocketUnit)
	if err != nil {
		return Status{}, conflict("cannot inspect the system proxy socket unit; nothing was removed", err)
	}
	if service.Exists && (!service.Safe || !service.Managed) {
		return Status{}, conflict("the system proxy service unit is a symlink, foreign file or lacks the RouteLatch marker; nothing was removed", nil)
	}
	if socket.Exists && (!socket.Safe || !socket.Managed) {
		return Status{}, conflict("the system proxy socket unit is a symlink, foreign file or lacks the RouteLatch marker; nothing was removed", nil)
	}
	status := Status{
		Unit: m.Paths.ServiceUnit, SocketUnit: m.Paths.SocketUnit,
		Config: m.Paths.Config, Binary: m.Paths.Binary, Tmpfiles: m.Paths.Tmpfiles,
	}
	if !service.Exists && !socket.Exists {
		// No owned unit remains. Still remove the package-manager drop-ins and
		// any managed tmpfiles entry, config, binary and runtime artifact left by
		// an interrupted or manual run.
		if result, err := systemproxy.Revert(m.proxyPaths()); err == nil {
			status.Notice = result.Notice
		} else {
			status.Notice = "the helper units are gone but the package-manager proxy drop-ins could not be reverted"
		}
		if tmpfiles, err := m.readState(m.Paths.Tmpfiles); err == nil && tmpfiles.Exists && tmpfiles.Safe && tmpfiles.Managed {
			if ok, err := m.removeOwned(m.Paths.Tmpfiles); err == nil && ok {
				status.Removed = append(status.Removed, m.Paths.Tmpfiles)
			}
		}
		if config, err := m.readState(m.Paths.Config); err == nil && config.Exists && config.Safe {
			var cfg systemproxy.ServiceConfig
			if json.Unmarshal(config.Content, &cfg) == nil && cfg.Validate() == nil {
				if err := os.Remove(m.Paths.Config); err == nil {
					status.Removed = append(status.Removed, m.Paths.Config)
				}
			}
		}
		if binary, err := m.readState(m.Paths.Binary); err == nil && binary.Exists && binary.Safe {
			if err := os.Remove(m.Paths.Binary); err == nil {
				status.Removed = append(status.Removed, m.Paths.Binary)
			}
		}
		for _, name := range []string{"control.sock"} {
			path := filepath.Join(m.Paths.RuntimeDir, name)
			if _, err := os.Lstat(path); err == nil {
				_ = os.Remove(path)
				status.Removed = append(status.Removed, path)
			}
		}
		_ = os.Remove(m.Paths.RuntimeDir)
		status.Changed = len(status.Removed) > 0
		return status, nil
	}
	status.Managed = true
	if _, err := m.lookPath("systemctl"); err != nil {
		return Status{}, unsupported("systemd (systemctl) is not available; the installed helper was not removed")
	}
	if socket.Exists {
		if _, err := m.systemctl(ctx, "disable", "--now", SocketUnitName); err != nil {
			return Status{}, err
		}
	}
	if service.Exists {
		if _, err := m.systemctl(ctx, "stop", "routelatch-proxy@*.service"); err != nil {
			// Active per-request instances normally exit by themselves; a
			// wildcard stop is best effort and must not block uninstall.
			_ = err
		}
	}
	// Remove the package-manager drop-ins before the helper is gone. A foreign
	// drop-in is left in place and reported, but it does not strand the helper.
	if result, err := systemproxy.Revert(m.proxyPaths()); err == nil {
		if result.Notice != "" {
			status.Notice = result.Notice
		}
	} else {
		status.Notice = "the helper was removed but the package-manager proxy drop-ins could not be reverted"
	}
	if socket.Exists {
		ok, err := m.removeOwned(m.Paths.SocketUnit)
		if err != nil {
			return Status{}, err
		}
		if ok {
			status.Removed = append(status.Removed, m.Paths.SocketUnit)
		}
	}
	if service.Exists {
		ok, err := m.removeOwned(m.Paths.ServiceUnit)
		if err != nil {
			return Status{}, err
		}
		if ok {
			status.Removed = append(status.Removed, m.Paths.ServiceUnit)
		}
	}
	config, _ := m.readState(m.Paths.Config)
	if config.Exists && config.Safe {
		var cfg systemproxy.ServiceConfig
		if json.Unmarshal(config.Content, &cfg) == nil && cfg.Validate() == nil {
			status.Proxy = cfg.Proxy
			if err := os.Remove(m.Paths.Config); err == nil {
				status.Removed = append(status.Removed, m.Paths.Config)
			}
		}
	}
	tmpfiles, _ := m.readState(m.Paths.Tmpfiles)
	if tmpfiles.Exists && tmpfiles.Safe && tmpfiles.Managed {
		if ok, err := m.removeOwned(m.Paths.Tmpfiles); err == nil && ok {
			status.Removed = append(status.Removed, m.Paths.Tmpfiles)
		}
	}
	if binary, statErr := m.readState(m.Paths.Binary); statErr == nil && binary.Exists && binary.Safe {
		if err := os.Remove(m.Paths.Binary); err == nil {
			status.Removed = append(status.Removed, m.Paths.Binary)
		}
	}
	for _, name := range []string{"control.sock"} {
		path := filepath.Join(m.Paths.RuntimeDir, name)
		if _, err := os.Lstat(path); err == nil {
			_ = os.Remove(path)
			status.Removed = append(status.Removed, path)
		}
	}
	_ = os.Remove(m.Paths.RuntimeDir)
	if _, err := m.systemctl(ctx, "daemon-reload"); err != nil {
		return Status{}, err
	}
	status.Changed = len(status.Removed) > 0
	return status, nil
}

// targetUID resolves the invoking user, never root. Under sudo SUDO_UID names
// the caller; under pkexec PKEXEC_UID names the caller.
func (m *Manager) targetUID() (int, error) {
	if raw := strings.TrimSpace(m.getenv("SUDO_UID")); raw != "" {
		uid, err := strconv.Atoi(raw)
		if err != nil || uid <= 0 {
			return 0, denied("SUDO_UID is not a valid non-root user id; run setup with sudo from the user that runs RouteLatch")
		}
		return uid, nil
	}
	if raw := strings.TrimSpace(m.getenv("PKEXEC_UID")); raw != "" {
		uid, err := strconv.Atoi(raw)
		if err != nil || uid <= 0 {
			return 0, denied("PKEXEC_UID is not a valid non-root user id; run setup with pkexec from the user that runs RouteLatch")
		}
		return uid, nil
	}
	uid := m.getuid()
	if uid <= 0 {
		return 0, denied("refusing to install the system proxy helper for root; run 'sudo routelatch env system setup' as the user that runs RouteLatch")
	}
	return uid, nil
}

func (m *Manager) serviceUnit(uid int) ([]byte, error) {
	exe, err := unitArgument(m.Paths.Binary)
	if err != nil {
		return nil, err
	}
	cfg, err := unitArgument(m.Paths.Config)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString(OwnershipMarker + "\n")
	b.WriteString("[Unit]\n")
	b.WriteString("Description=RouteLatch package manager proxy helper\n")
	b.WriteString("After=network.target\n")
	b.WriteString("\n[Service]\n")
	b.WriteString("Type=exec\n")
	b.WriteString("ExecStart=" + exe + " __systemproxy-service --config " + cfg + "\n")
	b.WriteString("StandardInput=socket\n")
	b.WriteString("StandardOutput=socket\n")
	b.WriteString("StandardError=journal\n")
	b.WriteString("User=root\n")
	b.WriteString("Group=root\n")
	b.WriteString("UMask=0022\n")
	b.WriteString("NoNewPrivileges=yes\n")
	b.WriteString("ProtectSystem=strict\n")
	b.WriteString("ReadWritePaths=-/etc/apt/apt.conf.d -/etc/dnf/libdnf5.conf.d\n")
	b.WriteString("ProtectHome=yes\n")
	b.WriteString("PrivateTmp=yes\n")
	b.WriteString("PrivateDevices=yes\n")
	b.WriteString("ProtectKernelTunables=yes\n")
	b.WriteString("ProtectKernelModules=yes\n")
	b.WriteString("ProtectControlGroups=yes\n")
	b.WriteString("ProtectClock=yes\n")
	b.WriteString("ProtectHostname=yes\n")
	b.WriteString("ProtectProc=invisible\n")
	b.WriteString("RestrictNamespaces=yes\n")
	b.WriteString("RestrictRealtime=yes\n")
	b.WriteString("RestrictSUIDSGID=yes\n")
	b.WriteString("LockPersonality=yes\n")
	b.WriteString("SystemCallArchitectures=native\n")
	b.WriteString("RestrictAddressFamilies=AF_UNIX\n")
	b.WriteString("CapabilityBoundingSet=\n")
	b.WriteString("DevicePolicy=closed\n")
	b.WriteString("DeviceAllow=/dev/null rw\n")
	b.WriteString("DeviceAllow=/dev/zero rw\n")
	b.WriteString("DeviceAllow=/dev/random rw\n")
	b.WriteString("DeviceAllow=/dev/urandom rw\n")
	_ = uid
	return []byte(b.String()), nil
}

func (m *Manager) socketUnit(uid int) ([]byte, error) {
	socketPath, err := unitArgument(filepath.Join(m.Paths.RuntimeDir, "control.sock"))
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString(OwnershipMarker + "\n")
	b.WriteString("[Unit]\n")
	b.WriteString("Description=RouteLatch package manager proxy control socket\n")
	b.WriteString("\n[Socket]\n")
	b.WriteString("ListenStream=" + socketPath + "\n")
	b.WriteString("SocketMode=0600\n")
	b.WriteString("SocketUser=" + strconv.Itoa(uid) + "\n")
	b.WriteString("Accept=yes\n")
	b.WriteString("MaxConnections=16\n")
	b.WriteString("DirectoryMode=0755\n")
	b.WriteString("RemoveOnStop=yes\n")
	b.WriteString("\n[Install]\n")
	b.WriteString("WantedBy=sockets.target\n")
	return []byte(b.String()), nil
}

func (m *Manager) tmpfilesEntry(uid int) ([]byte, error) {
	dir, err := tmpfilesPath(m.Paths.RuntimeDir)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString(OwnershipMarker + "\n")
	b.WriteString("# Recreate the system proxy runtime directory after boot for the allowed engine uid.\n")
	b.WriteString("d " + dir + " " + strconv.FormatUint(uint64(dirMode), 8) + " " + strconv.Itoa(uid) + " - -\n")
	return []byte(b.String()), nil
}

func unitArgument(path string) (string, error) {
	if path == "" || strings.ContainsAny(path, "\x00\n\r") {
		return "", errors.New("a system proxy helper path contains a control character")
	}
	if !strings.ContainsAny(path, " \t\"'\\") {
		return path, nil
	}
	escaped := strings.ReplaceAll(path, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`, nil
}

func tmpfilesPath(path string) (string, error) {
	if path == "" || strings.ContainsAny(path, "\x00\n\r") {
		return "", errors.New("the system proxy runtime path contains a control character")
	}
	if !strings.ContainsAny(path, " \t\"'\\") {
		return path, nil
	}
	escaped := strings.ReplaceAll(path, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`, nil
}

type field struct {
	path    string
	changed bool
}

func (m *Manager) beginInstall(fields ...field) ([]snapshot, error) {
	var snaps []snapshot
	for _, item := range fields {
		if !item.changed {
			continue
		}
		snap, err := snapshotFile(item.path)
		if err != nil {
			return nil, conflict("cannot snapshot an existing system proxy helper file; nothing was changed", err)
		}
		snaps = append(snaps, snap)
	}
	return snaps, nil
}

func snapshotFile(path string) (snapshot, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return snapshot{Path: path}, nil
	}
	if err != nil {
		return snapshot{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return snapshot{}, errors.New("the existing system proxy helper path is not a regular file")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return snapshot{}, err
	}
	return snapshot{Path: path, Exists: true, Content: content, Mode: info.Mode().Perm()}, nil
}

func (m *Manager) rollback(ctx context.Context, snaps []snapshot, unitChanged, activated bool) error {
	var errs []error
	if activated {
		if _, err := m.systemctlOutput(ctx, "disable", "--now", SocketUnitName); err != nil {
			errs = append(errs, err)
		}
	}
	for i := len(snaps) - 1; i >= 0; i-- {
		snap := snaps[i]
		if snap.Exists {
			if err := writeFile(snap.Path, snap.Content, snap.Mode.Perm()); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if err := os.Remove(snap.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if unitChanged {
		if _, err := m.systemctlOutput(ctx, "daemon-reload"); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func fileChanged(st fileState, desired []byte, mode os.FileMode) bool {
	return !st.Exists || !bytes.Equal(st.Content, desired) || st.Mode.Perm() != mode
}

func (m *Manager) readState(path string) (fileState, error) {
	state := fileState{Path: path}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return fileState{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		state.Exists = true
		return state, nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return fileState{}, err
	}
	state.Exists = true
	state.Safe = true
	state.Content = content
	state.Mode = info.Mode().Perm()
	state.Managed = hasMarker(string(content))
	return state, nil
}

func hasMarker(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSuffix(line, "\r") == OwnershipMarker {
			return true
		}
	}
	return false
}

func (m *Manager) removeOwned(path string) (bool, error) {
	st, err := m.readState(path)
	if err != nil {
		return false, internalFailure("cannot inspect a system proxy helper file before removing it", err)
	}
	if !st.Exists {
		return false, nil
	}
	if !st.Safe || !st.Managed {
		return false, conflict("a system proxy helper file lost its RouteLatch marker; it was not removed", nil)
	}
	if err := os.Remove(path); err != nil {
		return false, internalFailure("cannot remove a system proxy helper file", err)
	}
	if err := m.syncDir(filepath.Dir(path)); err != nil {
		return false, internalFailure("a system proxy helper file was removed but its directory could not be fsynced", err)
	}
	return true, nil
}

func (m *Manager) ready(path string, uid int) error {
	if m.Ready != nil {
		return m.Ready(path, uid)
	}
	deadline := time.Now().Add(socketWait)
	var last error
	for {
		last = checkControlSocket(path, uid)
		if last == nil {
			return nil
		}
		if !time.Now().Before(deadline) {
			return externalFailure("the system proxy control socket did not become ready", last)
		}
		select {
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func checkControlSocket(path string, uid int) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return errors.New("the system proxy control path is not a socket")
	}
	if info.Mode().Perm() != 0o600 {
		return errors.New("the system proxy control socket is not mode 0600")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != uid {
		return errors.New("the system proxy control socket is not owned by the allowed uid")
	}
	return nil
}

func (m *Manager) tmpfilesCreate(ctx context.Context, path string) (string, error) {
	bin, err := m.lookPath("systemd-tmpfiles")
	if err != nil {
		return "", unsupported("systemd-tmpfiles is not available; install the helper on a complete systemd host")
	}
	out, err := m.runner().Output(ctx, bin, "--create", path)
	if err != nil {
		return out, externalFailure("systemd-tmpfiles --create failed; the system proxy runtime directory is not ready", err)
	}
	return out, nil
}

func (m *Manager) systemctl(ctx context.Context, args ...string) (string, error) {
	return m.systemctlOutput(ctx, args...)
}

func (m *Manager) systemctlOutput(ctx context.Context, args ...string) (string, error) {
	bin, err := m.lookPath("systemctl")
	if err != nil {
		return "", unsupported("systemd (systemctl) is not available")
	}
	out, err := m.runner().Output(ctx, bin, args...)
	if err != nil {
		return out, externalFailure("systemctl failed; the system proxy helper state is not confirmed", err)
	}
	return out, nil
}

func (m *Manager) proxyPaths() systemproxy.Paths {
	if m.ProxyPaths.APT == "" && m.ProxyPaths.DNF5 == "" {
		return systemproxy.DefaultPaths()
	}
	return m.ProxyPaths
}

func (m *Manager) runner() platform.CommandRunner {
	if m.Runner != nil {
		return m.Runner
	}
	return platform.ExecRunner{}
}

func (m *Manager) lookPath(name string) (string, error) {
	if m.LookPath != nil {
		return m.LookPath(name)
	}
	return platform.OSLookPath(name)
}

func (m *Manager) euid() int {
	if m.Euid != nil {
		return m.Euid()
	}
	return os.Geteuid()
}

func (m *Manager) getuid() int {
	if m.Getuid != nil {
		return m.Getuid()
	}
	return os.Getuid()
}

func (m *Manager) getenv(name string) string {
	if m.Getenv != nil {
		return m.Getenv(name)
	}
	return os.Getenv(name)
}

func (m *Manager) executable() (string, error) {
	if m.Executable != nil {
		return m.Executable()
	}
	return os.Executable()
}

func (m *Manager) syncDir(dir string) error {
	if m.SyncDir != nil {
		return m.SyncDir(dir)
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func copyBinary(source, target string) error {
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".routelatch-systemproxy-bin-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(binaryMode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, target)
}

func writeFile(path string, content []byte, mode os.FileMode) error {
	info, err := os.Lstat(path)
	switch {
	case err == nil && info.Mode()&os.ModeSymlink != 0:
		return &systemproxy.ConflictError{Path: path}
	case err == nil && !info.Mode().IsRegular():
		return &systemproxy.ConflictError{Path: path}
	case err == nil:
		// Setup owns these installed paths; always enforce the documented mode
		// instead of silently preserving a permissive or drifted one.
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".routelatch-systemproxy-setup-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	if dirFile, derr := os.Open(dir); derr == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}

func sameFile(a, b string) (bool, error) {
	ah, err := hashFile(a)
	if err != nil {
		return false, err
	}
	bh, err := hashFile(b)
	if err != nil {
		return false, err
	}
	return ah == bh, nil
}

func hashFile(path string) ([32]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return [32]byte{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return [32]byte{}, err
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out, nil
}

func denied(message string) error {
	return &control.OpError{Kind: contract.PolicyDenied, Exit: contract.ExitDenied, Message: message}
}

func usageFailure(message string, cause error) error {
	return &control.OpError{Kind: contract.InvalidDestination, Exit: contract.ExitUsage, Message: message, Cause: cause}
}

func unsupported(message string) error {
	return &control.OpError{Kind: contract.Unsupported, Exit: contract.ExitUnsupported, Message: message}
}

func conflict(message string, cause error) error {
	return &control.OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: message, Cause: cause}
}

func internalFailure(message string, cause error) error {
	return &control.OpError{Kind: contract.Internal, Exit: contract.ExitError, Message: message, Cause: cause}
}

func externalFailure(message string, cause error) error {
	return &control.OpError{Kind: contract.ExternalToolFailed, Exit: contract.ExitError, Message: message, Cause: cause}
}
