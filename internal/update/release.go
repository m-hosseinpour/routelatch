package update

import (
	"encoding/hex"
	"fmt"
	"strings"
)

// Asset is the GitHub release asset metadata used for a verified install.
type Asset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
	URL    string `json:"browser_download_url"`
}

// Release is one stable GitHub release. Version is Tag without its leading "v".
type Release struct {
	Engine     Engine  `json:"-"`
	Tag        string  `json:"tag_name"`
	Name       string  `json:"name"`
	Version    string  `json:"-"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []Asset `json:"assets"`
}

// Stable reports whether the release is neither a draft nor a prerelease.
func (r Release) Stable() bool {
	return !r.Draft && !r.Prerelease
}

// SelectAsset returns the exact asset for platform. A missing asset, an
// ambiguous duplicate, or a name that merely looks similar is an error.
func SelectAsset(release Release, platform Platform) (Asset, error) {
	if !release.Engine.Valid() {
		return Asset{}, fmt.Errorf("%w: release has no valid engine", ErrInvalidInput)
	}
	version := release.Version
	if version == "" {
		var err error
		version, err = normalizeVersion(release.Engine, release.Tag)
		if err != nil {
			return Asset{}, err
		}
	}
	name, err := AssetName(release.Engine, version, platform)
	if err != nil {
		return Asset{}, err
	}
	var found Asset
	for _, asset := range release.Assets {
		if asset.Name != name {
			continue
		}
		if found.Name != "" {
			return Asset{}, fmt.Errorf("%w: duplicate asset %q", ErrNoAsset, name)
		}
		found = asset
	}
	if found.Name == "" {
		return Asset{}, fmt.Errorf("%w: %s has no asset %q", ErrNoAsset, sanitizeText(release.Tag), name)
	}
	return found, nil
}

// validateAssetMetadata refuses an asset that cannot anchor an install. The
// digest must be GitHub's sha256 asset digest.
func validateAssetMetadata(asset Asset) error {
	if asset.Name == "" || asset.URL == "" || asset.Size <= 0 {
		return fmt.Errorf("%w: asset name, URL and positive size are required", ErrAssetMetadata)
	}
	if _, err := parseSHA256Digest(asset.Digest); err != nil {
		return err
	}
	if asset.Size > MaxAssetBytes {
		return fmt.Errorf("%w: %d bytes", ErrAssetTooLarge, asset.Size)
	}
	return nil
}

func parseSHA256Digest(digest string) ([]byte, error) {
	const prefix = "sha256:"
	if !strings.HasPrefix(strings.ToLower(digest), prefix) {
		return nil, fmt.Errorf("%w: digest %q is not sha256", ErrAssetMetadata, sanitizeText(digest))
	}
	sum, err := decodeHex(digest[len(prefix):])
	if err != nil {
		return nil, fmt.Errorf("%w: digest %q is not valid hex", ErrAssetMetadata, sanitizeText(digest))
	}
	return sum, nil
}

func decodeHex(s string) ([]byte, error) {
	if len(s) != 64 {
		return nil, fmt.Errorf("sha256 digest must have 64 hex characters")
	}
	return hex.DecodeString(s)
}
