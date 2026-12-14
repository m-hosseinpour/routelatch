package update

import "time"

const (
	// MaxReleaseJSONBytes caps one GitHub release response (the single object
	// returned by /releases/latest, not a release list).
	MaxReleaseJSONBytes = 2 << 20
	// MaxAssetBytes caps the compressed release asset download.
	MaxAssetBytes = 64 << 20
	// MaxBinaryBytes caps the extracted executable.
	MaxBinaryBytes = 128 << 20
	// MaxArchiveBytes caps the decompressed tar stream.
	MaxArchiveBytes = 256 << 20
	// MaxVersionOutput caps the text captured from `--version`.
	MaxVersionOutput = 64 << 10

	// DefaultCheckTimeout bounds one release check.
	DefaultCheckTimeout = 15 * time.Second
	// DefaultDownloadTimeout bounds one asset download.
	DefaultDownloadTimeout = 5 * time.Minute
	// DefaultVersionTimeout bounds the installed binary's smoke test.
	DefaultVersionTimeout = 15 * time.Second
	// DefaultInstallTimeout bounds one complete install operation.
	DefaultInstallTimeout = 10 * time.Minute

	maxRedirects = 10
)
