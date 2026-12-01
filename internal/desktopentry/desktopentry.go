// Package desktopentry manages the per-user application-menu entry that starts
// the RouteLatch app and its tray (D52). It owns one file under
// `$XDG_DATA_HOME/applications` and never starts the app itself.
//
// It is deliberately separate from internal/autostart: that package writes the
// XDG login entry (NoDisplay=true), while this one writes the visible menu
// entry a desktop launcher reads. Neither package is authoritative for the
// other's file.
package desktopentry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

const (
	// Filename is the desktop entry RouteLatch owns.
	Filename = "routelatch.desktop"
	// MarkerKey marks the file as managed by RouteLatch. A file without this
	// exact line is foreign and is never overwritten or removed.
	MarkerKey = "X-RouteLatch-DesktopEntry=true"

	entryMode    = 0o644
	dirMode      = 0o755
	maxEntrySize = 64 << 10
)

// Status is the documented `desktop entry ...` payload. Exec is the absolute
// path of the running executable that install would write.
type Status struct {
	Path    string `json:"path"`
	Present bool   `json:"present"`
	Managed bool   `json:"managed"`
	Exec    string `json:"exec"`
}

// Manager owns one user menu entry. Executable and Euid are injected so tests
// never depend on the running binary or write outside a temporary tree.
type Manager struct {
	// DataBase is the XDG data base, for example $XDG_DATA_HOME or
	// ~/.local/share. The entry lives in its applications subdirectory.
	DataBase   string
	Executable string
	Euid       func() int
}

// DataBase resolves the XDG data base. A relative XDG_DATA_HOME is ignored per
// the XDG base directory specification.
func DataBase(getenv func(string) string, home string) (string, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if v := getenv("XDG_DATA_HOME"); filepath.IsAbs(v) {
		return filepath.Clean(v), nil
	}
	if home == "" {
		return "", errors.New("cannot determine the applications directory; set XDG_DATA_HOME or HOME")
	}
	return filepath.Join(home, ".local", "share"), nil
}

// DesktopEntry renders the managed file. The keys mirror
// packaging/routelatch.desktop, but the executable is always the current
// binary so a user install never points at a packaged path that may not exist.
func DesktopEntry(executable string) ([]byte, error) {
	if executable == "" || !filepath.IsAbs(executable) {
		return nil, errors.New("the RouteLatch binary path is not absolute; refusing to write a desktop entry")
	}
	quoted, err := quoteExecArgument(executable)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("[Desktop Entry]\n")
	b.WriteString("Type=Application\n")
	b.WriteString("Name=RouteLatch\n")
	b.WriteString("GenericName=Targeted Proxy Client\n")
	b.WriteString("Comment=Send approved destinations through a proxy pool\n")
	b.WriteString("Exec=" + quoted + " run\n")
	b.WriteString("Icon=routelatch\n")
	b.WriteString("Terminal=false\n")
	b.WriteString("StartupNotify=false\n")
	b.WriteString("Categories=Network;\n")
	b.WriteString("Keywords=proxy;routing;tunnel;xray;sing-box;\n")
	b.WriteString(MarkerKey + "\n")
	return []byte(b.String()), nil
}

// quoteExecArgument applies the desktop-entry string escaping before the Exec
// quoting rule: in a quoted argument a literal backslash needs four
// backslashes, and `"`, "`", "$` are backslash-escaped. Control characters
// cannot be represented on one key line, so they are rejected.
func quoteExecArgument(s string) (string, error) {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			return "", errors.New("the RouteLatch binary path contains a control character that a desktop entry cannot represent")
		case r == '\\':
			b.WriteString(`\\\\`)
		case r == '"':
			b.WriteString(`\"`)
		case r == '`':
			b.WriteString("\\`")
		case r == '$':
			b.WriteString(`\$`)
		case r == '%':
			b.WriteString("%%")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

// Path is the managed file location.
func (m *Manager) Path() string {
	return filepath.Join(m.DataBase, "applications", Filename)
}

func (m *Manager) dir() string {
	return filepath.Join(m.DataBase, "applications")
}

func (m *Manager) euid() int {
	if m.Euid != nil {
		return m.Euid()
	}
	return os.Geteuid()
}

func (m *Manager) validate() error {
	if m == nil || m.DataBase == "" || !filepath.IsAbs(m.DataBase) {
		return internalFailure("the user data directory is not an absolute path", nil)
	}
	return nil
}

// Status reports the entry without writing. A path RouteLatch cannot safely
// manage (symlink, non-regular, foreign owner) is an error, never reported as
// ours. A foreign regular file without the marker stays present/unmanaged.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	if err := m.validate(); err != nil {
		return Status{}, err
	}
	state, err := m.inspect()
	if err != nil {
		return Status{}, conflictFailure("cannot inspect the desktop entry", err)
	}
	if state.unsafe != "" {
		return Status{}, conflictFailure(unsafeMessage(state.unsafe), nil)
	}
	return Status{Path: m.Path(), Present: state.exists, Managed: state.managed, Exec: m.Executable}, nil
}

// Install writes the managed entry. It is idempotent, refuses a foreign or
// unsafe path, and never starts the app.
func (m *Manager) Install(ctx context.Context) (Status, error) {
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	if err := m.validate(); err != nil {
		return Status{}, err
	}
	desired, err := DesktopEntry(m.Executable)
	if err != nil {
		return Status{}, internalFailure(err.Error(), err)
	}
	state, err := m.inspect()
	if err != nil {
		return Status{}, conflictFailure("cannot inspect the existing desktop entry; it was not changed", err)
	}
	if state.unsafe != "" {
		return Status{}, conflictFailure(unsafeMessage(state.unsafe), nil)
	}
	if state.exists && !state.managed {
		return Status{}, conflictFailure("a desktop entry that RouteLatch does not manage already exists; it was not overwritten", nil)
	}
	st := Status{Path: m.Path(), Present: true, Managed: true, Exec: m.Executable}
	if state.exists && bytes.Equal(state.content, desired) {
		if state.mode.Perm() != entryMode {
			if err := os.Chmod(m.Path(), entryMode); err != nil {
				return Status{}, internalFailure("cannot set the desktop entry permissions", err)
			}
		}
		return st, nil
	}
	if err := m.write(desired); err != nil {
		return Status{}, err
	}
	return st, nil
}

// Remove deletes only the managed file. A missing entry is a successful no-op;
// a foreign or unsafe path is refused untouched.
func (m *Manager) Remove(ctx context.Context) (Status, error) {
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	if err := m.validate(); err != nil {
		return Status{}, err
	}
	state, err := m.inspect()
	if err != nil {
		return Status{}, conflictFailure("cannot inspect the existing desktop entry; it was not changed", err)
	}
	if state.unsafe != "" {
		return Status{}, conflictFailure(unsafeMessage(state.unsafe), nil)
	}
	st := Status{Path: m.Path(), Exec: m.Executable}
	if !state.exists {
		return st, nil
	}
	if !state.managed {
		return Status{}, conflictFailure("a desktop entry that RouteLatch does not manage exists; it was not removed", nil)
	}
	return st, m.remove(state)
}

type entryState struct {
	exists  bool
	managed bool
	unsafe  string
	content []byte
	mode    os.FileMode
	info    os.FileInfo
}

// inspect applies the managed-path rule to the applications directory and the
// entry: no symlink, a regular file, the current uid, and the expected size. It
// never creates anything and never follows a final symlink.
func (m *Manager) inspect() (entryState, error) {
	dir := m.dir()
	dirInfo, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return entryState{}, nil
	}
	if err != nil {
		return entryState{}, err
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 {
		return entryState{unsafe: "applications_directory_symlink"}, nil
	}
	if !dirInfo.IsDir() {
		return entryState{unsafe: "applications_directory_not_directory"}, nil
	}
	if st, ok := dirInfo.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != m.euid() {
		return entryState{unsafe: "applications_directory_foreign_owner"}, nil
	}
	path := m.Path()
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return entryState{}, nil
	}
	if err != nil {
		return entryState{}, err
	}
	state := entryState{exists: true, info: info}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		state.unsafe = "symlink"
		return state, nil
	case !info.Mode().IsRegular():
		state.unsafe = "not_regular"
		return state, nil
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != m.euid() {
		state.unsafe = "foreign_owner"
		return state, nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		state.unsafe = "unreadable"
		return state, nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxEntrySize+1))
	if err != nil {
		state.unsafe = "unreadable"
		return state, nil
	}
	if len(raw) > maxEntrySize {
		// Too large to be the file RouteLatch writes; never adopt it.
		return state, nil
	}
	state.content = raw
	state.mode = info.Mode()
	state.managed = hasMarker(string(raw))
	return state, nil
}

func hasMarker(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSuffix(line, "\r") == MarkerKey {
			return true
		}
	}
	return false
}

// ensureDir creates the applications directory and re-applies the managed-path
// rule after creation so a path swapped for a symlink is not written through.
// Only a directory RouteLatch creates is set to 0755: an existing directory
// belongs to the user's XDG data tree, so its mode is left alone.
func (m *Manager) ensureDir() error {
	dir := m.dir()
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, dirMode); err != nil {
			return internalFailure("cannot create the applications directory", err)
		}
		f, openErr := os.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
		if openErr != nil {
			if errors.Is(openErr, syscall.ELOOP) || errors.Is(openErr, syscall.ENOTDIR) {
				return conflictFailure("the applications directory is a symlink or not a directory; refusing to write through it", nil)
			}
			return internalFailure("cannot open the new applications directory", openErr)
		}
		chmodErr := f.Chmod(dirMode)
		closeErr := f.Close()
		if chmodErr != nil {
			return internalFailure("cannot set the applications directory permissions", chmodErr)
		}
		if closeErr != nil {
			return internalFailure("cannot close the applications directory", closeErr)
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return internalFailure("cannot inspect the applications directory", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return conflictFailure("the applications directory is a symlink or not a directory; refusing to write through it", nil)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != m.euid() {
		return conflictFailure("the applications directory is not owned by the current uid; refusing to write into it", nil)
	}
	return nil
}

func (m *Manager) write(content []byte) error {
	if err := m.ensureDir(); err != nil {
		return err
	}
	state, err := m.inspect()
	if err != nil {
		return conflictFailure("cannot inspect the desktop entry before writing; it was not changed", err)
	}
	if state.unsafe != "" || (state.exists && !state.managed) {
		return conflictFailure("the desktop entry changed while installing; it was not overwritten", nil)
	}
	// The re-inspect above is a safety check, not a lock: the directory entry
	// can change between it and Rename. That TOCTOU window is accepted; the
	// rename replaces the path atomically and never follows a final symlink.
	tmp, err := os.CreateTemp(m.dir(), "."+Filename+".tmp-*")
	if err != nil {
		return internalFailure("cannot create a temporary desktop file", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = tmp.Close(); _ = os.Remove(tmpPath) }
	if err := tmp.Chmod(entryMode); err != nil {
		cleanup()
		return internalFailure("cannot set the desktop file permissions", err)
	}
	if _, err := tmp.Write(content); err != nil {
		cleanup()
		return internalFailure("cannot write the desktop file", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return internalFailure("cannot fsync the desktop file", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return internalFailure("cannot close the desktop file", err)
	}
	if err := os.Rename(tmpPath, m.Path()); err != nil {
		_ = os.Remove(tmpPath)
		return internalFailure("cannot atomically replace the desktop entry", err)
	}
	if err := syncDir(m.dir()); err != nil {
		return internalFailure("the desktop entry was written but its directory could not be fsynced", err)
	}
	return nil
}

// remove rechecks the inode immediately before unlinking so a replacement by
// another file is not deleted as if it were the managed entry.
func (m *Manager) remove(initial entryState) error {
	info, err := os.Lstat(m.Path())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return internalFailure("cannot inspect the desktop entry before removing it", err)
	}
	if initial.info == nil || !os.SameFile(initial.info, info) {
		return conflictFailure("the desktop entry changed while removing it; it was not removed", nil)
	}
	if err := os.Remove(m.Path()); err != nil {
		return internalFailure("cannot remove the desktop entry", err)
	}
	if err := syncDir(m.dir()); err != nil {
		return internalFailure("the desktop entry was removed but its directory could not be fsynced", err)
	}
	return nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func unsafeMessage(reason string) string {
	switch reason {
	case "symlink":
		return "the desktop entry is a symlink; refusing to follow or overwrite it"
	case "not_regular":
		return "the desktop entry is not a regular file; refusing to change it"
	case "foreign_owner":
		return "the desktop entry is not owned by the current uid; refusing to change it"
	case "unreadable":
		return "the desktop entry cannot be read; refusing to overwrite or remove it"
	case "applications_directory_symlink":
		return "the applications directory is a symlink; refusing to use it"
	case "applications_directory_not_directory":
		return "the applications path is not a directory; refusing to use it"
	case "applications_directory_foreign_owner":
		return "the applications directory is not owned by the current uid; refusing to use it"
	default:
		return "the desktop entry is not safe to manage"
	}
}

func conflictFailure(message string, cause error) error {
	return &control.OpError{
		Kind: contract.StateLocked, Exit: contract.ExitConflict,
		Message: message, Cause: cause,
	}
}

func internalFailure(message string, cause error) error {
	return &control.OpError{Kind: contract.Internal, Exit: contract.ExitError, Message: message, Cause: cause}
}
