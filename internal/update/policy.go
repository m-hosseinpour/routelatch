package update

import "fmt"

// AutoInstallInput describes one decision. Current is the version actually
// running; Release is the stable release returned by Checker. ConfirmMinorMajor
// is the caller's explicit approval for a sing-box minor/major jump or an xray
// year/major jump.
type AutoInstallInput struct {
	Engine            Engine
	Current           string
	Release           Release
	Platform          Platform
	ConfirmMinorMajor bool
}

// AutoInstallDecision is a fail-closed recommendation. Install is true only
// when no user confirmation is required. NeedsConfirmation means the update is
// newer and stable but outside the automatic policy.
type AutoInstallDecision struct {
	Install           bool
	NeedsConfirmation bool
	Kind              UpdateKind
	Reason            string
}

// DecideAutoInstall applies the automatic-update policy:
//   - drafts and prereleases are never installed;
//   - an equal or older version is not installed;
//   - xray calendar releases may auto-install only when the exact asset (and
//     therefore its expected archive shape) is still available, and a
//     year/major jump needs ConfirmMinorMajor;
//   - sing-box patch updates in the same minor may auto-install, while a minor
//     or major jump needs ConfirmMinorMajor.
func DecideAutoInstall(in AutoInstallInput) (AutoInstallDecision, error) {
	if !in.Engine.Valid() {
		return AutoInstallDecision{}, fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, in.Engine)
	}
	release := in.Release
	if release.Engine == "" {
		release.Engine = in.Engine
	}
	if release.Engine != in.Engine {
		return AutoInstallDecision{}, fmt.Errorf("%w: release engine %q does not match %q", ErrInvalidInput, release.Engine, in.Engine)
	}
	if !release.Stable() {
		return AutoInstallDecision{Reason: "release is a draft or prerelease"}, nil
	}
	latest := release.Version
	if latest == "" {
		var err error
		latest, err = normalizeVersion(in.Engine, release.Tag)
		if err != nil {
			return AutoInstallDecision{}, err
		}
	}
	if isPrereleaseVersion(in.Engine, latest) {
		return AutoInstallDecision{Reason: "release is a prerelease"}, nil
	}
	if in.Current == "" {
		return AutoInstallDecision{}, fmt.Errorf("%w: current version is required", ErrInvalidInput)
	}
	kind, err := ClassifyUpdate(in.Engine, in.Current, latest)
	if err != nil {
		return AutoInstallDecision{}, err
	}
	if kind == UpdateNone {
		return AutoInstallDecision{Kind: UpdateNone, Reason: "already current or newer"}, nil
	}
	asset, err := SelectAsset(release, platformForEngine(in.Platform, in.Engine))
	if err != nil {
		return AutoInstallDecision{
			NeedsConfirmation: true,
			Kind:              kind,
			Reason:            "release asset shape changed; manual review required: " + err.Error(),
		}, nil
	}
	if err := validateAssetMetadata(asset); err != nil {
		return AutoInstallDecision{
			NeedsConfirmation: true,
			Kind:              kind,
			Reason:            "release asset cannot anchor a verified install: " + sanitizeText(err.Error()),
		}, nil
	}
	confirmationRequired := in.Engine == EngineSingBox && kind != UpdatePatch
	if in.Engine == EngineXray && kind == UpdateMajor {
		confirmationRequired = true
	}
	if confirmationRequired && !in.ConfirmMinorMajor {
		return AutoInstallDecision{
			NeedsConfirmation: true,
			Kind:              kind,
			Reason:            fmt.Sprintf("%s %s jump from %s to %s requires confirmation", in.Engine, kind, sanitizeText(in.Current), sanitizeText(latest)),
		}, nil
	}
	return AutoInstallDecision{
		Install: true,
		Kind:    kind,
		Reason:  fmt.Sprintf("%s %s update from %s to %s", in.Engine, kind, sanitizeText(in.Current), sanitizeText(latest)),
	}, nil
}
