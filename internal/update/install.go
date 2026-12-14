package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// DefaultAssetHosts is the exact host allowlist for GitHub release downloads.
// github.com redirects an asset to a time-limited release-assets host.
var DefaultAssetHosts = []string{
	"github.com",
	"api.github.com",
	"objects.githubusercontent.com",
	"release-assets.githubusercontent.com",
}

// InstallerConfig configures a private update directory. All writes happen
// below Dir; there is no global or system location.
type InstallerConfig struct {
	Dir               string
	HTTPClient        *http.Client
	Now               func() time.Time
	DownloadTimeout   time.Duration
	VersionTimeout    time.Duration
	AllowedAssetHosts []string
	// DialContext overrides the direct dialer for a caller that must keep its
	// own dials outside TUN. Proxy environment variables are never used.
	DialContext func(ctx context.Context, network, address string) (net.Conn, error)
}

// Installer downloads, verifies and installs one engine release below Dir.
type Installer struct {
	dir             string
	client          *http.Client
	now             func() time.Time
	downloadTimeout time.Duration
	versionTimeout  time.Duration
	assetHosts      map[string]struct{}
}

// InstallResult describes a completed install.
type InstallResult struct {
	Engine          Engine
	Version         string
	BinaryPath      string
	PreviousVersion string
	VersionOutput   string
	InstalledAt     time.Time
}

// NewInstaller validates the install root and host allowlist.
func NewInstaller(cfg InstallerConfig) (*Installer, error) {
	dir, err := validateInstallRoot(cfg.Dir)
	if err != nil {
		return nil, err
	}
	hosts := cfg.AllowedAssetHosts
	if hosts == nil {
		hosts = DefaultAssetHosts
	}
	allowed, err := newAssetHosts(hosts)
	if err != nil {
		return nil, err
	}
	downloadTimeout := cfg.DownloadTimeout
	if downloadTimeout <= 0 {
		downloadTimeout = DefaultDownloadTimeout
	}
	versionTimeout := cfg.VersionTimeout
	if versionTimeout <= 0 {
		versionTimeout = DefaultVersionTimeout
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Transport: directTransportWith(cfg.DialContext, 30*time.Second)}
	} else {
		copied := *client
		if copied.Transport == nil {
			copied.Transport = directTransportWith(cfg.DialContext, 30*time.Second)
		}
		client = &copied
	}
	if client.Timeout == 0 {
		client.Timeout = downloadTimeout
	}
	installer := &Installer{
		dir:             dir,
		client:          client,
		now:             now,
		downloadTimeout: downloadTimeout,
		versionTimeout:  versionTimeout,
		assetHosts:      allowed,
	}
	client.CheckRedirect = chainRedirectPolicy(client.CheckRedirect, installer.checkRedirect)
	return installer, nil
}

// Dir returns the absolute install root.
func (i *Installer) Dir() string {
	return i.dir
}

// Install verifies release's exact asset for platform and installs it under
// <dir>/<engine>/<version>/, atomically moving the current pointer while
// retaining the previous version for Rollback.
func (i *Installer) Install(ctx context.Context, release Release, platform Platform) (InstallResult, error) {
	if !release.Engine.Valid() {
		return InstallResult{}, fmt.Errorf("%w: release has no valid engine", ErrInvalidInput)
	}
	if !release.Stable() {
		return InstallResult{}, fmt.Errorf("%w: release %q is not stable", ErrInvalidInput, sanitizeText(release.Tag))
	}
	version := release.Version
	if version == "" {
		var err error
		version, err = normalizeVersion(release.Engine, release.Tag)
		if err != nil {
			return InstallResult{}, err
		}
	}
	if isPrereleaseVersion(release.Engine, version) {
		return InstallResult{}, fmt.Errorf("%w: release %q is a prerelease", ErrInvalidInput, sanitizeText(release.Tag))
	}
	if err := validateVersionName(version); err != nil {
		return InstallResult{}, err
	}
	asset, err := SelectAsset(release, platformForEngine(platform, release.Engine))
	if err != nil {
		return InstallResult{}, err
	}
	if err := validateAssetMetadata(asset); err != nil {
		return InstallResult{}, err
	}
	binaryName, ok := release.Engine.binaryName()
	if !ok {
		return InstallResult{}, fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, release.Engine)
	}
	expectedMember, err := ExpectedMember(release.Engine, asset.Name, version)
	if err != nil {
		return InstallResult{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, DefaultInstallTimeout)
	defer cancel()

	engineDir := filepath.Join(i.dir, string(release.Engine))
	versionDir := filepath.Join(engineDir, version)
	if fi, statErr := os.Lstat(versionDir); statErr == nil {
		return InstallResult{}, fmt.Errorf("%w: %s", ErrVersionExists, sanitizeText(fi.Name()))
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return InstallResult{}, fmt.Errorf("inspect version directory: %w", statErr)
	}
	if err := os.MkdirAll(engineDir, 0o755); err != nil {
		return InstallResult{}, fmt.Errorf("create engine directory: %w", err)
	}
	// Revalidate what now exists: creation must not have followed a symlink or
	// inherited a foreign/world-writable directory planted after construction.
	if _, err := validateInstallRoot(i.dir); err != nil {
		return InstallResult{}, err
	}
	if err := validateOwnedDirectory(engineDir); err != nil {
		return InstallResult{}, err
	}
	staging, err := os.MkdirTemp(engineDir, ".staging-")
	if err != nil {
		return InstallResult{}, fmt.Errorf("create staging directory: %w", err)
	}
	stagingDone := false
	defer func() {
		if !stagingDone {
			_ = os.RemoveAll(staging)
		}
	}()
	if err := os.Chmod(staging, 0o755); err != nil {
		return InstallResult{}, fmt.Errorf("set staging permissions: %w", err)
	}

	archivePath := filepath.Join(staging, "asset")
	switch {
	case strings.HasSuffix(asset.Name, ".zip"):
		archivePath += ".zip"
	case strings.HasSuffix(asset.Name, ".tar.gz"):
		archivePath += ".tar.gz"
	default:
		return InstallResult{}, fmt.Errorf("%w: unsupported archive %q", ErrInvalidInput, sanitizeText(asset.Name))
	}
	if err := i.download(ctx, asset, archivePath); err != nil {
		return InstallResult{}, err
	}
	binaryPath := filepath.Join(staging, binaryName)
	switch {
	case strings.HasSuffix(asset.Name, ".zip"):
		err = extractZip(archivePath, expectedMember, binaryPath)
	case strings.HasSuffix(asset.Name, ".tar.gz"):
		err = extractTarGz(archivePath, expectedMember, binaryPath)
	}
	if err != nil {
		return InstallResult{}, err
	}
	if err := os.Chmod(binaryPath, 0o755); err != nil {
		return InstallResult{}, fmt.Errorf("set binary permissions: %w", err)
	}
	if err := syncFile(binaryPath); err != nil {
		return InstallResult{}, fmt.Errorf("sync binary metadata: %w", err)
	}
	output, err := i.probeVersion(ctx, release.Engine, binaryPath)
	if err != nil {
		return InstallResult{}, err
	}
	if err := verifyVersionOutput(release.Engine, version, output); err != nil {
		return InstallResult{}, err
	}
	if err := syncDir(staging); err != nil {
		return InstallResult{}, fmt.Errorf("sync staging directory: %w", err)
	}
	if err := os.Rename(staging, versionDir); err != nil {
		return InstallResult{}, fmt.Errorf("commit version directory: %w", err)
	}
	stagingDone = true
	if err := syncDir(engineDir); err != nil {
		_ = os.RemoveAll(versionDir)
		return InstallResult{}, fmt.Errorf("sync engine directory: %w", err)
	}

	previous, err := i.currentVersion(engineDir)
	if err != nil {
		_ = os.RemoveAll(versionDir)
		return InstallResult{}, err
	}
	oldPrevious, err := readPointer(engineDir, "previous")
	if err != nil {
		_ = os.RemoveAll(versionDir)
		return InstallResult{}, err
	}
	// rollbackCommit undoes every post-rename step, including the current and
	// previous pointers, so a retry never hits ErrVersionExists.
	rollbackCommit := func() {
		if previous == "" {
			_ = restorePointer(engineDir, "current", "")
		} else {
			_ = restorePointer(engineDir, "current", previous)
		}
		_ = restorePointer(engineDir, "previous", oldPrevious)
		_ = os.RemoveAll(versionDir)
		_ = syncDir(engineDir)
	}
	if previous != "" {
		if err := replaceSymlink(engineDir, "previous", previous); err != nil {
			_ = restorePointer(engineDir, "previous", oldPrevious)
			_ = os.RemoveAll(versionDir)
			return InstallResult{}, fmt.Errorf("record previous version: %w", err)
		}
		if err := replaceSymlink(engineDir, "current", version); err != nil {
			rollbackCommit()
			return InstallResult{}, fmt.Errorf("switch current version: %w", err)
		}
	} else {
		if err := replaceSymlink(engineDir, "current", version); err != nil {
			_ = os.RemoveAll(versionDir)
			return InstallResult{}, fmt.Errorf("set current version: %w", err)
		}
	}
	if err := syncDir(engineDir); err != nil {
		rollbackCommit()
		return InstallResult{}, fmt.Errorf("sync engine directory: %w", err)
	}
	return InstallResult{
		Engine:          release.Engine,
		Version:         version,
		BinaryPath:      filepath.Join(versionDir, binaryName),
		PreviousVersion: previous,
		VersionOutput:   output,
		InstalledAt:     i.now().UTC(),
	}, nil
}

// Current returns the version the current pointer selects.
func (i *Installer) Current(engine Engine) (string, error) {
	if !engine.Valid() {
		return "", fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, engine)
	}
	version, err := readPointer(filepath.Join(i.dir, string(engine)), "current")
	if err != nil {
		return "", err
	}
	if version == "" {
		return "", fmt.Errorf("%w: %s", ErrNotInstalled, engine)
	}
	return version, nil
}

// CurrentPath returns the current executable path.
func (i *Installer) CurrentPath(engine Engine) (string, error) {
	version, err := i.Current(engine)
	if err != nil {
		return "", err
	}
	binaryName, ok := engine.binaryName()
	if !ok {
		return "", fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, engine)
	}
	return filepath.Join(i.dir, string(engine), version, binaryName), nil
}

// Rollback switches current back to the retained previous version and keeps the
// replaced version as the new previous, so a second rollback can undo it.
func (i *Installer) Rollback(engine Engine) (string, error) {
	if !engine.Valid() {
		return "", fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, engine)
	}
	engineDir := filepath.Join(i.dir, string(engine))
	current, err := readPointer(engineDir, "current")
	if err != nil {
		return "", err
	}
	if current == "" {
		return "", fmt.Errorf("%w: %s", ErrNotInstalled, engine)
	}
	previous, err := readPointer(engineDir, "previous")
	if err != nil {
		return "", err
	}
	if previous == "" || previous == current {
		return "", ErrNoPreviousVersion
	}
	if err := replaceSymlink(engineDir, "previous", current); err != nil {
		return "", fmt.Errorf("record rollback source: %w", err)
	}
	if err := replaceSymlink(engineDir, "current", previous); err != nil {
		_ = replaceSymlink(engineDir, "previous", previous)
		return "", fmt.Errorf("switch to previous version: %w", err)
	}
	return previous, nil
}

func (i *Installer) currentVersion(engineDir string) (string, error) {
	return readPointer(engineDir, "current")
}

func readPointer(engineDir, name string) (string, error) {
	if err := validateOwnedDirectory(engineDir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	link := filepath.Join(engineDir, name)
	target, err := os.Readlink(link)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s pointer: %w", name, err)
	}
	if err := validateVersionName(target); err != nil {
		return "", fmt.Errorf("%s pointer: %w", name, err)
	}
	targetPath := filepath.Join(engineDir, target)
	if err := validateOwnedDirectory(targetPath); err != nil {
		return "", fmt.Errorf("%s pointer target %q: %w", name, sanitizeText(target), err)
	}
	return target, nil
}

func replaceSymlink(dir, name, target string) error {
	if err := validateVersionName(target); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+name+".tmp-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Remove(tmpName); err != nil {
		return err
	}
	if err := os.Symlink(target, tmpName); err != nil {
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(dir, name)); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return syncDir(dir)
}

func restorePointer(dir, name, target string) error {
	if target == "" {
		return os.Remove(filepath.Join(dir, name))
	}
	return replaceSymlink(dir, name, target)
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func syncFile(name string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func (i *Installer) download(ctx context.Context, asset Asset, dest string) error {
	u, err := url.Parse(asset.URL)
	if err != nil {
		return fmt.Errorf("%w: invalid asset URL", ErrInvalidInput)
	}
	if err := i.validateAssetURL(u); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, i.downloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fmt.Errorf("build asset request: %w", err)
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("User-Agent", "RouteLatch-update/1")
	resp, err := i.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("download asset: %w", ctx.Err())
		}
		return fmt.Errorf("download asset: %w", unwrapURLError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &HTTPStatusError{StatusCode: resp.StatusCode, URL: sanitizeOrigin(u), Status: resp.Status}
	}
	if resp.ContentLength > MaxAssetBytes {
		return fmt.Errorf("%w: %d bytes", ErrAssetTooLarge, resp.ContentLength)
	}
	if resp.ContentLength >= 0 && resp.ContentLength != asset.Size {
		return fmt.Errorf("%w: content length %d, release says %d", ErrSizeMismatch, resp.ContentLength, asset.Size)
	}
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create asset file: %w", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
	}()
	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(resp.Body, MaxAssetBytes+1))
	if err != nil {
		return fmt.Errorf("download asset body: %w", err)
	}
	if n > MaxAssetBytes {
		return fmt.Errorf("%w: more than %d bytes", ErrAssetTooLarge, MaxAssetBytes)
	}
	if n != asset.Size {
		return fmt.Errorf("%w: received %d bytes, release says %d", ErrSizeMismatch, n, asset.Size)
	}
	want, err := parseSHA256Digest(asset.Digest)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(hasher.Sum(nil), want) != 1 {
		return ErrDigestMismatch
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync asset file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close asset file: %w", err)
	}
	closed = true
	return nil
}

func (i *Installer) checkRedirect(req *http.Request, via []*http.Request) error {
	if err := redirectHopLimit(req, via); err != nil {
		return err
	}
	return i.validateAssetURL(req.URL)
}

func (i *Installer) validateAssetURL(u *url.URL) error {
	return validateAllowedURL(u, i.assetHosts)
}

// currentUID is injectable so ownership checks can be exercised without root.
var currentUID = os.Geteuid

func validateInstallRoot(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("%w: install directory is required", ErrInvalidInput)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("%w: install directory: %v", ErrInvalidInput, err)
	}
	clean := filepath.Clean(abs)
	if clean == string(filepath.Separator) {
		return "", fmt.Errorf("%w: install directory cannot be the filesystem root", ErrInvalidInput)
	}
	for _, forbidden := range []string{"/root", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/boot", "/dev", "/proc", "/sys"} {
		if clean == forbidden || strings.HasPrefix(clean, forbidden+string(filepath.Separator)) {
			return "", fmt.Errorf("%w: install directory %q is a system path", ErrInvalidInput, sanitizeText(clean))
		}
	}
	if err := validateRootComponents(clean); err != nil {
		return "", err
	}
	return clean, nil
}

// validateRootComponents rejects a symlinked component anywhere in the path.
// The deepest existing component must be a real directory owned by the current
// user; a future root can be created only below such a directory.
func validateRootComponents(clean string) error {
	parts := strings.Split(strings.TrimPrefix(clean, string(filepath.Separator)), string(filepath.Separator))
	current := string(filepath.Separator)
	existing := current
	for _, part := range parts {
		if part == "" {
			continue
		}
		current = filepath.Join(current, part)
		fi, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			return validateOwnedDirectory(existing)
		}
		if err != nil {
			return fmt.Errorf("inspect install path: %w", err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: install path contains a symlink", ErrInvalidInput)
		}
		if !fi.IsDir() {
			return fmt.Errorf("%w: install path component is not a directory", ErrInvalidInput)
		}
		existing = current
	}
	return validateOwnedDirectory(existing)
}

// validateOwnedDirectory requires a real directory (never a symlink) that is
// owned by the current user and not world-writable.
func validateOwnedDirectory(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect install directory: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: install directory is a symlink", ErrInvalidInput)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w: install path is not a directory", ErrInvalidInput)
	}
	if fi.Mode().Perm()&0o002 != 0 {
		return fmt.Errorf("%w: install directory is world-writable", ErrInvalidInput)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%w: install directory ownership cannot be determined", ErrInvalidInput)
	}
	if int(st.Uid) != currentUID() {
		return fmt.Errorf("%w: install directory is owned by uid %d, not the current uid", ErrInvalidInput, st.Uid)
	}
	return nil
}

func validateVersionName(version string) error {
	if version == "" || version == "." || version == ".." || len(version) > 128 {
		return fmt.Errorf("%w: invalid version name %q", ErrInvalidInput, sanitizeText(version))
	}
	if strings.ContainsAny(version, "/\\\x00") || strings.HasPrefix(version, ".") {
		return fmt.Errorf("%w: invalid version name %q", ErrInvalidInput, sanitizeText(version))
	}
	return nil
}

func extractZip(archivePath, member, dest string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()
	var found *zip.File
	for _, file := range zr.File {
		isDir := file.FileInfo().IsDir()
		if err := validateMemberName(file.Name, isDir); err != nil {
			return err
		}
		if file.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %q is a symlink", ErrUnsafeMember, sanitizeText(file.Name))
		}
		if file.Name == member {
			if isDir || found != nil {
				return fmt.Errorf("%w: duplicate or non-file %q", ErrUnsafeMember, sanitizeText(file.Name))
			}
			found = file
			continue
		}
		if isDir {
			continue
		}
		if !file.Mode().IsRegular() {
			return fmt.Errorf("%w: %q is not a regular file", ErrUnsafeMember, sanitizeText(file.Name))
		}
		if !toleratedExtra(path.Base(file.Name)) {
			return fmt.Errorf("%w: %q", ErrUnexpectedMember, sanitizeText(file.Name))
		}
	}
	if found == nil {
		return fmt.Errorf("%w: %q", ErrMemberNotFound, sanitizeText(member))
	}
	if found.UncompressedSize64 > MaxBinaryBytes {
		return fmt.Errorf("%w: %d bytes", ErrAssetTooLarge, found.UncompressedSize64)
	}
	rc, err := found.Open()
	if err != nil {
		return fmt.Errorf("open zip member: %w", err)
	}
	defer rc.Close()
	n, err := writeLimited(rc, dest, MaxBinaryBytes)
	if err != nil {
		return err
	}
	if uint64(n) != found.UncompressedSize64 {
		return fmt.Errorf("%w: zip member size changed", ErrSizeMismatch)
	}
	return nil
}

func extractTarGz(archivePath, member, dest string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip stream: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(io.LimitReader(gz, MaxArchiveBytes+1))
	var found bool
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		isDir := hdr.Typeflag == tar.TypeDir
		if err := validateMemberName(hdr.Name, isDir); err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeReg:
		case tar.TypeDir:
			continue
		default:
			return fmt.Errorf("%w: %q has type %q", ErrUnsafeMember, sanitizeText(hdr.Name), sanitizeText(string(hdr.Typeflag)))
		}
		if hdr.Name == member {
			if found {
				return fmt.Errorf("%w: duplicate %q", ErrUnsafeMember, sanitizeText(member))
			}
			found = true
			if hdr.Size < 0 || hdr.Size > MaxBinaryBytes {
				return fmt.Errorf("%w: %d bytes", ErrAssetTooLarge, hdr.Size)
			}
			n, err := writeLimited(tr, dest, MaxBinaryBytes)
			if err != nil {
				return err
			}
			if int64(n) != hdr.Size {
				return fmt.Errorf("%w: tar member size changed", ErrSizeMismatch)
			}
			continue
		}
		if !toleratedExtra(path.Base(hdr.Name)) {
			return fmt.Errorf("%w: %q", ErrUnexpectedMember, sanitizeText(hdr.Name))
		}
	}
	if !found {
		return fmt.Errorf("%w: %q", ErrMemberNotFound, sanitizeText(member))
	}
	return nil
}

func validateMemberName(name string, isDir bool) error {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || strings.ContainsRune(name, 0) {
		return fmt.Errorf("%w: %q", ErrUnsafeMember, sanitizeText(name))
	}
	trimmed := name
	if isDir {
		trimmed = strings.TrimSuffix(trimmed, "/")
	}
	if trimmed == "" {
		return fmt.Errorf("%w: %q", ErrUnsafeMember, sanitizeText(name))
	}
	for _, part := range strings.Split(trimmed, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("%w: %q", ErrUnsafeMember, sanitizeText(name))
		}
	}
	return nil
}

// toleratedExtra names the non-executable files upstream archives ship beside
// the binary. They are accepted (and ignored) so a real release is not rejected;
// every other extra member fails the install.
func toleratedExtra(base string) bool {
	switch base {
	case "LICENSE", "LICENSE.txt", "LICENSE-Wintun", "README.md", "geoip.dat", "geosite.dat", "libcronet.so":
		return true
	default:
		return false
	}
}

func writeLimited(r io.Reader, dest string, limit int64) (int64, error) {
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, fmt.Errorf("create extracted binary: %w", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
	}()
	n, err := io.Copy(f, io.LimitReader(r, limit+1))
	if err != nil {
		return 0, fmt.Errorf("extract binary: %w", err)
	}
	if n > limit {
		return 0, fmt.Errorf("%w: more than %d bytes", ErrAssetTooLarge, limit)
	}
	if err := f.Sync(); err != nil {
		return 0, fmt.Errorf("sync binary: %w", err)
	}
	if err := f.Close(); err != nil {
		return 0, fmt.Errorf("close binary: %w", err)
	}
	closed = true
	return n, nil
}

func (i *Installer) probeVersion(ctx context.Context, engine Engine, binary string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, i.versionTimeout)
	defer cancel()
	args := versionArgs(engine)
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = filepath.Dir(binary)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=" + filepath.Dir(binary), "LANG=C", "LC_ALL=C"}
	var output cappedBuffer
	output.limit = MaxVersionOutput
	cmd.Stdout = &output
	cmd.Stderr = &output
	err := cmd.Run()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%w: timed out after %s", ErrVersionProbe, i.versionTimeout)
		}
		return "", fmt.Errorf("%w: %v", ErrVersionProbe, err)
	}
	return strings.TrimSpace(output.String()), nil
}

var probeVersionPattern = regexp.MustCompile(`[vV]?[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?`)

// verifyVersionOutput compares the binary's own version output with the release
// it came from. Leading "v", surrounding text, whitespace and build suffixes are
// normalized; a prerelease or a different numeric version fails the install.
func verifyVersionOutput(engine Engine, expected, output string) error {
	expectedVersion, err := normalizeVersion(engine, expected)
	if err != nil {
		return err
	}
	for _, token := range probeVersionPattern.FindAllString(output, -1) {
		version := strings.TrimPrefix(strings.TrimPrefix(token, "v"), "V")
		if i := strings.IndexByte(version, '+'); i >= 0 {
			version = version[:i]
		}
		if engine == EngineXray {
			if i := strings.IndexByte(version, '-'); i >= 0 {
				version = version[:i]
			}
		}
		switch engine {
		case EngineXray:
			if _, err := parseXrayVersion(version); err != nil {
				continue
			}
			if version == expectedVersion {
				return nil
			}
		case EngineSingBox:
			parsed, err := parseSemver(version)
			if err != nil || parsed.prerelease != "" {
				continue
			}
			reported := fmt.Sprintf("%d.%d.%d", parsed.major, parsed.minor, parsed.patch)
			if reported == expectedVersion {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: binary reported %q, release is %s", ErrVersionProbe, sanitizeText(strings.TrimSpace(output)), sanitizeText(expectedVersion))
}

// versionArgs keeps the smoke test compatible with each upstream CLI. xray
// accepts --version; sing-box exposes its version as the "version" subcommand.
func versionArgs(engine Engine) []string {
	switch engine {
	case EngineSingBox:
		return []string{"version", "--name"}
	default:
		return []string{"--version"}
	}
}

// VersionOf runs the engine's own version command against one absolute
// executable and returns the first accepted version token. It never searches
// PATH and never starts the engine itself.
func VersionOf(ctx context.Context, engine Engine, executable string) (string, error) {
	if !engine.Valid() {
		return "", fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, engine)
	}
	executable = strings.TrimSpace(executable)
	if executable == "" || !filepath.IsAbs(executable) {
		return "", fmt.Errorf("%w: executable must be an absolute path", ErrInvalidInput)
	}
	ctx, cancel := context.WithTimeout(ctx, DefaultVersionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, versionArgs(engine)...)
	cmd.Dir = filepath.Dir(executable)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=" + filepath.Dir(executable), "LANG=C", "LC_ALL=C"}
	var output cappedBuffer
	output.limit = MaxVersionOutput
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%w: timed out after %s", ErrVersionProbe, DefaultVersionTimeout)
		}
		return "", fmt.Errorf("%w: %v", ErrVersionProbe, err)
	}
	text := strings.TrimSpace(output.String())
	for _, token := range probeVersionPattern.FindAllString(text, -1) {
		version := strings.TrimPrefix(strings.TrimPrefix(token, "v"), "V")
		if i := strings.IndexByte(version, '+'); i >= 0 {
			version = version[:i]
		}
		if engine == EngineXray {
			if i := strings.IndexByte(version, '-'); i >= 0 {
				version = version[:i]
			}
			if _, err := parseXrayVersion(version); err == nil {
				return version, nil
			}
			continue
		}
		parsed, err := parseSemver(version)
		if err != nil || parsed.prerelease != "" {
			continue
		}
		return fmt.Sprintf("%d.%d.%d", parsed.major, parsed.minor, parsed.patch), nil
	}
	return "", fmt.Errorf("%w: output was not recognized", ErrVersionProbe)
}

type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	original := len(p)
	if b.limit <= 0 {
		b.truncated = true
		return original, nil
	}
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return original, nil
	}
	if len(p) > remaining {
		p = p[:remaining]
		b.truncated = true
	}
	_, _ = b.buf.Write(p)
	return original, nil
}

func (b *cappedBuffer) String() string {
	return b.buf.String()
}
