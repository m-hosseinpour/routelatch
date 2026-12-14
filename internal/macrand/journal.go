package macrand

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const journalVersion = 1

// Journal phases. "activated" is the only completed state; the others are
// recoverable crash points that Reconcile rolls back.
const (
	phaseWritten   = "written"   // journal is durable, modify may be in flight
	phaseModified  = "modified"  // profile write landed, activation may be in flight
	phaseActivated = "activated" // change applied, verified and live
	phaseReverted  = "reverted"  // restore completed, journal cleanup pending
)

// journal records the exact pre-change state. It is the only source of truth
// for Revert, so it is written and synced before the profile is touched.
type journal struct {
	Version       int    `json:"version"`
	UUID          string `json:"uuid"`
	Name          string `json:"name"`
	Type          string `json:"type"`
	Kind          Kind   `json:"kind"`
	Device        string `json:"device"`
	Property      string `json:"property"`
	PreviousValue string `json:"previous_value"`
	AppliedValue  string `json:"applied_value"`
	LiveBefore    string `json:"live_before,omitempty"`
	// ActiveAtApply records that the profile was the active connection when
	// the journal was written. A restore only reactivates such a profile, and
	// only while NetworkManager still reports it active; an older journal
	// without the field is treated as inactive and never brought up.
	ActiveAtApply bool      `json:"active_at_apply,omitempty"`
	Phase         string    `json:"phase"`
	CreatedAt     time.Time `json:"created_at"`
}

func journalDir(dataDir string) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", fmt.Errorf("%w: data directory is empty", ErrInvalidInput)
	}
	if !filepath.IsAbs(dataDir) {
		return "", fmt.Errorf("%w: data directory must be absolute", ErrInvalidInput)
	}
	dir := filepath.Join(dataDir, journalDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("%w: create journal directory: %v", ErrJournal, err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(dir, &st); err != nil {
		return "", fmt.Errorf("%w: inspect journal directory: %v", ErrJournal, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return "", fmt.Errorf("%w: journal path %s is not a plain directory", ErrJournal, dir)
	}
	if mode := os.FileMode(st.Mode & 0o777); mode&0o077 != 0 {
		return "", fmt.Errorf("%w: journal directory %s is not private (mode %04o)", ErrJournal, dir, mode)
	}
	if st.Uid != uint32(os.Geteuid()) {
		return "", fmt.Errorf("%w: journal directory %s is owned by uid %d, not %d", ErrJournal, dir, st.Uid, os.Geteuid())
	}
	return dir, nil
}

func journalPath(dataDir string) (string, error) {
	dir, err := journalDir(dataDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, journalName), nil
}

func loadJournal(dataDir string) (*journal, error) {
	dir, err := journalDir(dataDir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, journalName)
	raw, ok, err := readJournalFile(path)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	var j journal
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, fmt.Errorf("%w: parse journal: %v", ErrJournal, err)
	}
	if err := j.validate(); err != nil {
		return nil, err
	}
	return &j, nil
}

// journalFileUnsafeReason returns why an inspected journal file is not a
// private regular file owned by this user, or "" when it is safe. The same
// check applies to load and explicit discard.
func journalFileUnsafeReason(st *unix.Stat_t) string {
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return "journal is not a regular file"
	}
	if mode := os.FileMode(st.Mode & 0o777); mode&0o077 != 0 {
		return fmt.Sprintf("journal mode %04o is not 0600", mode)
	}
	if st.Uid != uint32(os.Geteuid()) {
		return fmt.Sprintf("journal is owned by uid %d, not %d", st.Uid, os.Geteuid())
	}
	return ""
}

// readJournalFile opens the journal without following a symlink and refuses a
// file that is not a regular 0600 file owned by this user. The checks are made
// on the opened descriptor, so they cannot be bypassed by a path race.
func readJournalFile(path string) ([]byte, bool, error) {
	// O_NONBLOCK keeps a planted FIFO from blocking the open; the descriptor
	// type is checked below before anything is read.
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if errors.Is(err, unix.ELOOP) {
		return nil, false, fmt.Errorf("%w: journal is a symbolic link", ErrJournal)
	}
	if err != nil {
		return nil, false, fmt.Errorf("%w: open journal: %v", ErrJournal, err)
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, false, fmt.Errorf("%w: inspect journal: %v", ErrJournal, err)
	}
	if reason := journalFileUnsafeReason(&st); reason != "" {
		return nil, false, fmt.Errorf("%w: %s", ErrJournal, reason)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxOutputBytes+1))
	if err != nil {
		return nil, false, fmt.Errorf("%w: read journal: %v", ErrJournal, err)
	}
	if len(raw) > maxOutputBytes {
		return nil, false, fmt.Errorf("%w: journal is too large", ErrJournal)
	}
	return raw, true, nil
}

func (j *journal) validate() error {
	if j.Version != journalVersion {
		return fmt.Errorf("%w: unsupported journal version %d", ErrJournal, j.Version)
	}
	if !validUUID(j.UUID) || !validDevice(j.Device) {
		return fmt.Errorf("%w: unsafe identity in journal", ErrJournal)
	}
	kind, ok := kindForType(j.Type)
	if !ok || kind != j.Kind || j.Property != (Target{Kind: kind}).Property() {
		return fmt.Errorf("%w: journal property does not match its connection type", ErrJournal)
	}
	switch j.Phase {
	case phaseWritten, phaseModified, phaseActivated, phaseReverted:
	default:
		return fmt.Errorf("%w: unknown journal phase %q", ErrJournal, j.Phase)
	}
	// Only values this package itself accepts may be replayed to nmcli.
	if !validClonedMACValue(j.PreviousValue) {
		return fmt.Errorf("%w: previous value is not a value this package writes", ErrJournal)
	}
	if !validAppliedMACValue(j.AppliedValue) {
		return fmt.Errorf("%w: applied value is not a value this package writes", ErrJournal)
	}
	if len(j.PreviousValue) > 64 || len(j.AppliedValue) > 64 || sanitize(j.Name) != j.Name {
		return fmt.Errorf("%w: unsafe value in journal", ErrJournal)
	}
	if j.LiveBefore != "" && normalizeMAC(j.LiveBefore) == "" {
		return fmt.Errorf("%w: unsafe live address in journal", ErrJournal)
	}
	return nil
}

func saveJournal(dataDir string, j *journal) error {
	path, err := journalPath(dataDir)
	if err != nil {
		return err
	}
	j.Version = journalVersion
	raw, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: encode journal: %v", ErrJournal, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".journal-*.tmp")
	if err != nil {
		return fmt.Errorf("%w: create journal: %v", ErrJournal, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("%w: protect journal: %v", ErrJournal, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("%w: write journal: %v", ErrJournal, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("%w: sync journal: %v", ErrJournal, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("%w: close journal: %v", ErrJournal, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("%w: replace journal: %v", ErrJournal, err)
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

func removeJournal(dataDir string) error {
	path, err := journalPath(dataDir)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove journal: %v", ErrJournal, err)
	}
	return nil
}

// Discarded reports what an explicit journal reset removed. Present is false
// when there was no journal to discard. Unsafe reports a journal that could not
// be trusted, either because it failed the file checks or because it could not
// be read or parsed; UnsafeReason carries the specific reason.
type Discarded struct {
	Present       bool      `json:"present"`
	Unsafe        bool      `json:"unsafe,omitempty"`
	UnsafeReason  string    `json:"unsafe_reason,omitempty"`
	UUID          string    `json:"uuid,omitempty"`
	Name          string    `json:"name,omitempty"`
	Phase         string    `json:"phase,omitempty"`
	PreviousValue string    `json:"previous_value,omitempty"`
	AppliedValue  string    `json:"applied_value,omitempty"`
	CreatedAt     time.Time `json:"created_at,omitempty"`
}

// DiscardJournal deletes a pending journal after an explicit acknowledgement.
// It is the escape hatch for a profile that was deleted or edited outside
// RouteLatch and for an unsafe journal that cannot be read. force must be true:
// the caller is stating that the recorded previous value is intentionally
// abandoned. The call never contacts NetworkManager, so it also works offline,
// and it reports the identity and values it discarded. With no journal it
// reports Present=false and does nothing.
func (c *Client) DiscardJournal(dataDir string, force bool) (Discarded, error) {
	if !force {
		return Discarded{}, fmt.Errorf("%w: discarding a pending journal requires explicit force", ErrInvalidInput)
	}
	lock, err := acquireJournalLock(dataDir)
	if err != nil {
		return Discarded{}, err
	}
	defer lock.release()

	dir, err := journalDir(dataDir)
	if err != nil {
		return Discarded{}, err
	}
	path := filepath.Join(dir, journalName)
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return Discarded{}, nil
		}
		return Discarded{}, fmt.Errorf("%w: inspect journal: %v", ErrJournal, err)
	}

	out := Discarded{Present: true}
	if reason := journalFileUnsafeReason(&st); reason != "" {
		out.Unsafe = true
		out.UnsafeReason = sanitize(reason)
	} else {
		raw, ok, err := readJournalFile(path)
		switch {
		case err != nil:
			// A journal that cannot be read is still removable by an explicit
			// discard, but the report must say why it could not be trusted.
			out.Unsafe = true
			out.UnsafeReason = sanitize(err.Error())
		case !ok:
			// It vanished between the Lstat and the open: nothing was there.
			return Discarded{}, nil
		default:
			var j journal
			if err := json.Unmarshal(raw, &j); err != nil {
				out.Unsafe = true
				out.UnsafeReason = sanitize(fmt.Sprintf("parse journal: %v", err))
			} else {
				out.UUID = sanitize(j.UUID)
				out.Name = sanitize(j.Name)
				out.Phase = sanitize(j.Phase)
				out.PreviousValue = sanitize(j.PreviousValue)
				out.AppliedValue = sanitize(j.AppliedValue)
				out.CreatedAt = j.CreatedAt
			}
		}
	}
	// os.Remove deletes a symlink itself, never the file it points to.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return out, fmt.Errorf("%w: remove journal: %v", ErrJournal, err)
	}
	return out, nil
}
