package update

import (
	"errors"
	"fmt"
	"time"
)

var (
	// ErrInvalidInput marks a caller-supplied value that cannot be acted on.
	ErrInvalidInput = errors.New("invalid update input")
	// ErrUnsupportedPlatform marks a platform with no exact upstream asset.
	ErrUnsupportedPlatform = errors.New("unsupported platform")
	// ErrNoStableRelease means the release list contained no usable stable release.
	ErrNoStableRelease = errors.New("no stable release")
	// ErrNoAsset means the release lacks the exact asset for the platform.
	ErrNoAsset = errors.New("release asset not found")
	// ErrAssetMetadata means the asset has no usable SHA-256 digest or size.
	ErrAssetMetadata = errors.New("asset metadata is incomplete")
	// ErrAssetTooLarge means the compressed asset exceeds the download cap.
	ErrAssetTooLarge = errors.New("asset exceeds the download limit")
	// ErrSizeMismatch means the download size is not the release's asset size.
	ErrSizeMismatch = errors.New("asset size mismatch")
	// ErrDigestMismatch means the download does not match the release digest.
	ErrDigestMismatch = errors.New("asset digest mismatch")
	// ErrUnexpectedMember means an archive contains a member other than the
	// expected binary and the tolerated upstream documentation/geodata files.
	ErrUnexpectedMember = errors.New("unexpected archive member")
	// ErrUnsafeMember means an archive entry has an unsafe path or file type.
	ErrUnsafeMember = errors.New("unsafe archive member")
	// ErrMemberNotFound means the expected executable is absent from the archive.
	ErrMemberNotFound = errors.New("expected archive member not found")
	// ErrVersionExists means the target version directory already exists.
	ErrVersionExists = errors.New("version is already installed")
	// ErrNotInstalled means there is no current pointer for an engine.
	ErrNotInstalled = errors.New("engine is not installed")
	// ErrNoPreviousVersion means rollback has nothing to restore.
	ErrNoPreviousVersion = errors.New("no previous version to roll back to")
	// ErrVersionProbe means the installed binary failed its version smoke test.
	ErrVersionProbe = errors.New("installed binary failed its version check")
	// ErrResponseTooLarge means an HTTP response exceeded its size cap.
	ErrResponseTooLarge = errors.New("response exceeds the size limit")
)

// RateLimitError reports a GitHub API rate limit, including the reset instant
// when GitHub supplied one.
type RateLimitError struct {
	StatusCode int
	Reset      time.Time
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	if !e.Reset.IsZero() {
		return fmt.Sprintf("GitHub API rate limit reached (HTTP %d), resets at %s", e.StatusCode, e.Reset.UTC().Format(time.RFC3339))
	}
	if e.RetryAfter > 0 {
		return fmt.Sprintf("GitHub API rate limit reached (HTTP %d), retry after %s", e.StatusCode, e.RetryAfter)
	}
	return fmt.Sprintf("GitHub API rate limit reached (HTTP %d)", e.StatusCode)
}

// HTTPStatusError reports an unexpected non-success HTTP status. URL holds a
// sanitized origin, never the full request URL.
type HTTPStatusError struct {
	StatusCode int
	URL        string
	Status     string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("unexpected HTTP status %d (%s) from %s", e.StatusCode, sanitizeText(e.Status), sanitizeText(e.URL))
}
