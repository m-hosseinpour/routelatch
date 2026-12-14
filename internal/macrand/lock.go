package macrand

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const lockName = "journal.lock"

// journalLock serializes every journal read-modify-write across processes. It
// is an flock on a private file inside the 0700 journal directory: the kernel
// releases an flock when the owner exits, so a crash can never leave a stale
// lock that blocks Reconcile.
type journalLock struct {
	f *os.File
}

func acquireJournalLock(dataDir string) (*journalLock, error) {
	dir, err := journalDir(dataDir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, lockName)
	// O_NOFOLLOW stops a pre-created symlink from redirecting the lock; the
	// descriptor checks below reject anything that is not a private regular
	// file owned by this user, so a path race cannot swap the target either.
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		if errors.Is(err, unix.ELOOP) {
			return nil, fmt.Errorf("%w: journal lock is a symbolic link", ErrJournal)
		}
		return nil, fmt.Errorf("%w: open journal lock: %v", ErrJournal, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("%w: inspect journal lock: %v", ErrJournal, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("%w: journal lock is not a regular file", ErrJournal)
	}
	if mode := os.FileMode(st.Mode & 0o777); mode&0o077 != 0 {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("%w: journal lock mode %04o is not 0600", ErrJournal, mode)
	}
	if st.Uid != uint32(os.Geteuid()) {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("%w: journal lock is owned by uid %d, not %d", ErrJournal, st.Uid, os.Geteuid())
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = unix.Close(fd)
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: another RouteLatch MAC operation holds %s", ErrBusy, path)
		}
		return nil, fmt.Errorf("%w: lock journal: %v", ErrJournal, err)
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("%w: wrap journal lock", ErrJournal)
	}
	return &journalLock{f: f}, nil
}

func (l *journalLock) release() {
	if l == nil || l.f == nil {
		return
	}
	_ = unix.Flock(int(l.f.Fd()), unix.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}
