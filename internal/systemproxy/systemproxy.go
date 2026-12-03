// Package systemproxy owns the small, root-only package-manager proxy layer
// (D62). It writes only two fixed drop-in files that carry the RouteLatch
// ownership marker: one for APT and one for DNF5. The package itself does not
// decide when the proxy is wanted; the engine asks the installed helper over a
// 0600 Unix socket owned by the engine user, and the helper validates every
// value before writing.
//
// No user text reaches a file. The only accepted value is an HTTP URL whose
// host is a loopback IP literal, so the helper cannot be used to point a
// package manager at an arbitrary proxy or to write arbitrary configuration.
package systemproxy

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// FileMarker is the first line of every whole file this package owns.
	FileMarker = "# RouteLatch package manager proxy (managed file; do not edit)"

	// APTFile is read by every APT tool before its main configuration file.
	APTFile = "/etc/apt/apt.conf.d/95-routelatch-proxy.conf"
	// DNF5File is a libdnf5 drop-in. DNF4 has no equivalent drop-in, so that
	// generation intentionally keeps the environment-variable path.
	DNF5File = "/etc/dnf/libdnf5.conf.d/95-routelatch-proxy.conf"

	// ScopeAPT and ScopeDNF5 are the stable status names for the two files.
	ScopeAPT  = "system-apt"
	ScopeDNF5 = "system-dnf5"
)

// Paths is the fixed set of files the helper may touch. Tests replace the
// entries with a private tree; production always uses DefaultPaths.
type Paths struct {
	APT  string
	DNF5 string
}

// DefaultPaths is the installed layout.
func DefaultPaths() Paths {
	return Paths{APT: APTFile, DNF5: DNF5File}
}

// FileState is the truthful per-file view. Present means the path exists,
// Managed means its first line is FileMarker, and Drifted means a managed file
// no longer matches the expected values.
type FileState struct {
	Path    string `json:"path"`
	Scope   string `json:"scope"`
	Present bool   `json:"present"`
	Managed bool   `json:"managed"`
	Drifted bool   `json:"drifted"`
}

// Result is shared by apply, revert and status.
type Result struct {
	Applied bool        `json:"applied"`
	Changed bool        `json:"changed,omitempty"`
	Files   []FileState `json:"files"`
	Notice  string      `json:"notice,omitempty"`
}

// ConflictError means a target exists without the ownership marker. Callers
// report it as a notice; the helper never overwrites or removes that path.
type ConflictError struct{ Path string }

func (e *ConflictError) Error() string {
	return "path exists without RouteLatch ownership markers: " + e.Path
}

// ValidateProxy accepts only the URL shape the engine builds: http, a loopback
// IP literal, a real port, and no user information, path, query or fragment.
// The value is still rendered into quoted APT syntax, so it must not contain a
// quote, backslash or control character.
func ValidateProxy(raw string) (string, error) {
	if raw == "" || len(raw) > 256 {
		return "", errors.New("proxy must be a short non-empty URL")
	}
	if strings.ContainsAny(raw, "\"'\\\r\n\t ") {
		return "", errors.New("proxy must not contain quotes, backslashes, spaces or line breaks")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("proxy is not a valid URL")
	}
	if u.Scheme != "http" || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("proxy must be a plain http URL without credentials, query or fragment")
	}
	if u.Path != "" && u.Path != "/" {
		return "", errors.New("proxy must not carry a path")
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", errors.New("proxy host must be a loopback IP literal")
	}
	portText := u.Port()
	if portText == "" {
		return "", errors.New("proxy must name a port")
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return "", errors.New("proxy port must be a valid non-zero port")
	}
	return "http://" + net.JoinHostPort(ip.String(), strconv.FormatUint(port, 10)), nil
}

// renderAPT is the exact drop-in content. APT accepts the same HTTP proxy for
// HTTPS sources through CONNECT; the trailing slash is the documented form.
func renderAPT(proxy string) string {
	value := strings.TrimSuffix(proxy, "/") + "/"
	var b strings.Builder
	b.WriteString(FileMarker + "\n")
	b.WriteString("# APT package downloads use the RouteLatch HTTP listener.\n")
	b.WriteString("Acquire::http::Proxy \"" + value + "\";\n")
	b.WriteString("Acquire::https::Proxy \"" + value + "\";\n")
	return b.String()
}

// renderDNF5 is the exact libdnf5 drop-in content. The main /etc/dnf/dnf.conf
// is read after drop-ins, so a user value there still wins; RouteLatch never
// edits that file.
func renderDNF5(proxy string) string {
	var b strings.Builder
	b.WriteString(FileMarker + "\n")
	b.WriteString("# DNF5 package downloads use the RouteLatch HTTP listener.\n")
	b.WriteString("[main]\n")
	b.WriteString("proxy=" + strings.TrimSuffix(proxy, "/") + "\n")
	return b.String()
}

type manager struct {
	path  string
	scope string
	// present reports whether the parent directory exists. A package manager
	// that is not installed is skipped instead of creating its directory.
	present func() (bool, error)
	render  func(string) string
}

func managers(paths Paths) []manager {
	return []manager{
		{path: paths.APT, scope: ScopeAPT, present: dirExists(filepath.Dir(paths.APT)), render: renderAPT},
		{path: paths.DNF5, scope: ScopeDNF5, present: dirExists(filepath.Dir(paths.DNF5)), render: renderDNF5},
	}
}

func dirExists(dir string) func() (bool, error) {
	return func() (bool, error) {
		info, err := os.Stat(dir)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !info.IsDir() {
			return false, fmt.Errorf("%s is not a directory", dir)
		}
		return true, nil
	}
}

// ManagedFilesPresent reports whether either fixed path exists with the
// RouteLatch marker. It is a read-only check the engine can use when the helper
// socket is unavailable, so a revert can warn about a drop-in that may remain.
func ManagedFilesPresent() bool {
	return ManagedFilesPresentAt(DefaultPaths())
}

// ManagedFilesPresentAt is ManagedFilesPresent with injectable paths for tests.
func ManagedFilesPresentAt(paths Paths) bool {
	result, err := Inspect(paths, "")
	if err != nil {
		return false
	}
	for _, file := range result.Files {
		if file.Present && file.Managed {
			return true
		}
	}
	return false
}

// Inspect reads the two fixed paths without changing anything. proxy may be
// empty when the caller has no current listener; in that case drift cannot be
// computed and is left false.
func Inspect(paths Paths, proxy string) (Result, error) {
	out := Result{Files: []FileState{}}
	supported := 0
	for _, mgr := range managers(paths) {
		ok, err := mgr.present()
		if err != nil {
			return Result{}, err
		}
		if !ok {
			continue
		}
		supported++
		state, err := inspectFile(mgr.path, mgr.scope, proxy, mgr.render)
		if err != nil {
			return Result{}, err
		}
		out.Files = append(out.Files, state)
	}
	if supported == 0 {
		out.Notice = "no supported system package-manager configuration directory was found (APT, DNF5)"
		return out, nil
	}
	out.Applied = true
	for _, file := range out.Files {
		if !file.Managed {
			out.Applied = false
		}
	}
	return out, nil
}

func inspectFile(path, scope, proxy string, render func(string) string) (FileState, error) {
	state := FileState{Path: path, Scope: scope}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return FileState{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		state.Present = true
		return state, nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return FileState{}, err
	}
	state.Present = true
	state.Managed = hasMarker(string(content))
	if state.Managed && proxy != "" {
		normalized, err := ValidateProxy(proxy)
		if err != nil {
			return FileState{}, err
		}
		state.Drifted = string(content) != render(normalized)
	}
	return state, nil
}

func hasMarker(content string) bool {
	line := content
	if i := strings.IndexByte(content, '\n'); i >= 0 {
		line = content[:i]
	}
	return line == FileMarker
}

// Apply preflights every supported target, then writes only files that need to
// change. A write failure restores the files this call already replaced. A
// foreign target aborts the whole call, so the helper never leaves one package
// manager pointing at a proxy while the other is silently skipped.
func Apply(paths Paths, proxy string) (Result, error) {
	normalized, err := ValidateProxy(proxy)
	if err != nil {
		return Result{}, err
	}
	type target struct {
		path    string
		content string
		state   FileState
	}
	var targets []target
	supported := 0
	for _, mgr := range managers(paths) {
		ok, err := mgr.present()
		if err != nil {
			return Result{}, err
		}
		if !ok {
			continue
		}
		supported++
		state, err := inspectFile(mgr.path, mgr.scope, normalized, mgr.render)
		if err != nil {
			return Result{}, err
		}
		if state.Present && !state.Managed {
			return Result{}, &ConflictError{Path: mgr.path}
		}
		targets = append(targets, target{path: mgr.path, content: mgr.render(normalized), state: state})
	}
	out := Result{Files: []FileState{}}
	if supported == 0 {
		out.Notice = "no supported system package-manager configuration directory was found (APT, DNF5)"
		return out, nil
	}
	var written []struct {
		path     string
		previous []byte
		existed  bool
	}
	rollback := func() error {
		var errs []error
		for i := len(written) - 1; i >= 0; i-- {
			w := written[i]
			if w.existed {
				if err := writeFile(w.path, w.previous, 0o644); err != nil {
					errs = append(errs, err)
				}
				continue
			}
			if err := os.Remove(w.path); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}
	changed := false
	for _, target := range targets {
		if target.state.Present && !target.state.Drifted {
			continue
		}
		previous, existed, err := readOptional(target.path)
		if err != nil {
			return Result{}, errors.Join(err, rollback())
		}
		written = append(written, struct {
			path     string
			previous []byte
			existed  bool
		}{path: target.path, previous: previous, existed: existed})
		if err := writeFile(target.path, []byte(target.content), 0o644); err != nil {
			return Result{}, errors.Join(err, rollback())
		}
		changed = true
	}
	out, err = Inspect(paths, normalized)
	if err != nil {
		return Result{}, errors.Join(err, rollback())
	}
	out.Changed = changed
	return out, nil
}

// Revert removes only files carrying the ownership marker. A foreign file is
// left byte-identical and named in the notice.
func Revert(paths Paths) (Result, error) {
	var notices []string
	out := Result{Files: []FileState{}}
	changed := false
	supported := 0
	for _, mgr := range managers(paths) {
		ok, err := mgr.present()
		if err != nil {
			return Result{}, err
		}
		if !ok {
			continue
		}
		supported++
		state, err := inspectFile(mgr.path, mgr.scope, "", mgr.render)
		if err != nil {
			return Result{}, err
		}
		out.Files = append(out.Files, state)
		if !state.Present {
			continue
		}
		if !state.Managed {
			notices = append(notices, filepath.Base(state.Path)+" was left untouched because it is not managed by RouteLatch")
			continue
		}
		if err := os.Remove(state.Path); err != nil {
			return Result{}, err
		}
		changed = true
	}
	if supported == 0 {
		out.Notice = "no supported system package-manager configuration directory was found (APT, DNF5)"
	} else {
		out.Applied = false
	}
	out.Changed = changed
	out.Notice = strings.Join(notices, "; ")
	return out, nil
}

func readOptional(path string) ([]byte, bool, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return content, true, nil
}

// writeFile replaces one fixed file atomically. The target must not be a
// symlink; a new file is created with mode and an existing file keeps its
// permission bits.
func writeFile(path string, content []byte, mode os.FileMode) error {
	info, err := os.Lstat(path)
	switch {
	case err == nil && info.Mode()&os.ModeSymlink != 0:
		return &ConflictError{Path: path}
	case err == nil && !info.Mode().IsRegular():
		return &ConflictError{Path: path}
	case err == nil:
		mode = info.Mode().Perm()
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".routelatch-systemproxy-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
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
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	if dirFile, derr := os.Open(dir); derr == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}
