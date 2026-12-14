package update

import (
	"fmt"
	"strconv"
	"strings"
)

// UpdateKind classifies how far a newer version moves. For xray it is the
// calendar analogy: a new build in the same month is a patch, a new month in
// the same year is a minor, and a new year is a major. For sing-box it is the
// semantic-version major/minor/patch jump.
type UpdateKind int

const (
	UpdateNone UpdateKind = iota
	UpdatePatch
	UpdateMinor
	UpdateMajor
)

func (k UpdateKind) String() string {
	switch k {
	case UpdateNone:
		return "none"
	case UpdatePatch:
		return "patch"
	case UpdateMinor:
		return "minor"
	case UpdateMajor:
		return "major"
	default:
		return "unknown"
	}
}

// CompareVersions compares two versions of the same engine. It returns -1, 0
// or 1 and an error when either value is not in that engine's documented form.
//
// Xray tags are calendar-coded YY.MM.BUILD (the leading "v" is optional). They
// compare as (year, month, build), never as semantic versions: 26.11.9 is older
// than 26.11.10, and 26.11.9 belongs to November 2026. Xray's version API
// reports the same YY.MM.BUILD string.
//
// sing-box tags are semantic versions MAJOR.MINOR.PATCH with an optional
// prerelease suffix; a stable release sorts after any prerelease with the same
// numeric core.
func CompareVersions(engine Engine, a, b string) (int, error) {
	switch engine {
	case EngineXray:
		av, err := parseXrayVersion(a)
		if err != nil {
			return 0, err
		}
		bv, err := parseXrayVersion(b)
		if err != nil {
			return 0, err
		}
		return compareXray(av, bv), nil
	case EngineSingBox:
		av, err := parseSemver(a)
		if err != nil {
			return 0, err
		}
		bv, err := parseSemver(b)
		if err != nil {
			return 0, err
		}
		return compareSemver(av, bv), nil
	default:
		return 0, fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, engine)
	}
}

// ClassifyUpdate reports the kind of change from current to latest, or
// UpdateNone when latest is not newer.
func ClassifyUpdate(engine Engine, current, latest string) (UpdateKind, error) {
	cmp, err := CompareVersions(engine, current, latest)
	if err != nil {
		return UpdateNone, err
	}
	if cmp >= 0 {
		return UpdateNone, nil
	}
	switch engine {
	case EngineXray:
		c, _ := parseXrayVersion(current)
		l, _ := parseXrayVersion(latest)
		if c.year != l.year {
			return UpdateMajor, nil
		}
		if c.month != l.month {
			return UpdateMinor, nil
		}
		return UpdatePatch, nil
	case EngineSingBox:
		c, _ := parseSemver(current)
		l, _ := parseSemver(latest)
		if c.major != l.major {
			return UpdateMajor, nil
		}
		if c.minor != l.minor {
			return UpdateMinor, nil
		}
		return UpdatePatch, nil
	default:
		return UpdateNone, fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, engine)
	}
}

// normalizeVersion validates a release tag for engine and returns the version
// without the leading "v".
func normalizeVersion(engine Engine, tag string) (string, error) {
	tag = strings.TrimSpace(tag)
	tag = strings.TrimPrefix(tag, "v")
	if tag == "" {
		return "", fmt.Errorf("%w: empty version", ErrInvalidInput)
	}
	switch engine {
	case EngineXray:
		if _, err := parseXrayVersion(tag); err != nil {
			return "", err
		}
		return tag, nil
	case EngineSingBox:
		v, err := parseSemver(tag)
		if err != nil {
			return "", err
		}
		if v.prerelease != "" {
			return tag, nil
		}
		return fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch), nil
	default:
		return "", fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, engine)
	}
}

// isPrereleaseVersion reports a semver prerelease suffix. GitHub's prerelease
// flag is authoritative in the release JSON, but the tag itself is a second,
// independent check before anything is allowed to auto-install.
func isPrereleaseVersion(engine Engine, version string) bool {
	if engine != EngineSingBox {
		return false
	}
	v, err := parseSemver(version)
	return err == nil && v.prerelease != ""
}

type xrayVersion struct {
	year, month, build int
}

func parseXrayVersion(s string) (xrayVersion, error) {
	raw := s
	s = strings.TrimSpace(strings.TrimPrefix(s, "v"))
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return xrayVersion{}, fmt.Errorf("%w: xray version %q is not calendar-coded YY.MM.BUILD", ErrInvalidInput, sanitizeText(raw))
	}
	nums := make([]int, 3)
	for i, part := range parts {
		if part == "" {
			return xrayVersion{}, fmt.Errorf("%w: xray version %q has an empty component", ErrInvalidInput, sanitizeText(raw))
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return xrayVersion{}, fmt.Errorf("%w: xray version %q is not numeric", ErrInvalidInput, sanitizeText(raw))
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return xrayVersion{}, fmt.Errorf("%w: xray version %q: %v", ErrInvalidInput, sanitizeText(raw), err)
		}
		nums[i] = n
	}
	if nums[0] < 20 || nums[0] > 99 || nums[1] < 1 || nums[1] > 12 {
		return xrayVersion{}, fmt.Errorf("%w: xray version %q is not a calendar-coded YY.MM.BUILD", ErrInvalidInput, sanitizeText(raw))
	}
	return xrayVersion{year: nums[0], month: nums[1], build: nums[2]}, nil
}

func compareXray(a, b xrayVersion) int {
	if a.year != b.year {
		return compareInt(a.year, b.year)
	}
	if a.month != b.month {
		return compareInt(a.month, b.month)
	}
	return compareInt(a.build, b.build)
}

type semver struct {
	major, minor, patch int
	prerelease          string
}

func parseSemver(s string) (semver, error) {
	raw := s
	s = strings.TrimSpace(strings.TrimPrefix(s, "v"))
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	pre := ""
	if i := strings.IndexByte(s, '-'); i >= 0 {
		pre = s[i+1:]
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semver{}, fmt.Errorf("%w: sing-box version %q is not MAJOR.MINOR.PATCH", ErrInvalidInput, sanitizeText(raw))
	}
	nums := make([]int, 3)
	for i, part := range parts {
		if part == "" {
			return semver{}, fmt.Errorf("%w: sing-box version %q has an empty component", ErrInvalidInput, sanitizeText(raw))
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return semver{}, fmt.Errorf("%w: sing-box version %q is not numeric", ErrInvalidInput, sanitizeText(raw))
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return semver{}, fmt.Errorf("%w: sing-box version %q: %v", ErrInvalidInput, sanitizeText(raw), err)
		}
		nums[i] = n
	}
	return semver{major: nums[0], minor: nums[1], patch: nums[2], prerelease: pre}, nil
}

func compareSemver(a, b semver) int {
	if c := compareInt(a.major, b.major); c != 0 {
		return c
	}
	if c := compareInt(a.minor, b.minor); c != 0 {
		return c
	}
	if c := compareInt(a.patch, b.patch); c != 0 {
		return c
	}
	switch {
	case a.prerelease == b.prerelease:
		return 0
	case a.prerelease == "":
		return 1
	case b.prerelease == "":
		return -1
	default:
		return comparePrerelease(a.prerelease, b.prerelease)
	}
}

func comparePrerelease(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		if as[i] == bs[i] {
			continue
		}
		an, aerr := strconv.Atoi(as[i])
		bn, berr := strconv.Atoi(bs[i])
		switch {
		case aerr == nil && berr == nil:
			return compareInt(an, bn)
		case aerr == nil:
			return -1
		case berr == nil:
			return 1
		default:
			return strings.Compare(as[i], bs[i])
		}
	}
	return compareInt(len(as), len(bs))
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
