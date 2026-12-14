package update

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Engine identifies an updatable engine.
type Engine string

const (
	EngineXray    Engine = "xray"
	EngineSingBox Engine = "sing-box"
)

// Valid reports whether e is an engine this package knows about.
func (e Engine) Valid() bool {
	return e == EngineXray || e == EngineSingBox
}

func (e Engine) repository() (string, string, bool) {
	switch e {
	case EngineXray:
		return "XTLS", "Xray-core", true
	case EngineSingBox:
		return "SagerNet", "sing-box", true
	default:
		return "", "", false
	}
}

func (e Engine) binaryName() (string, bool) {
	switch e {
	case EngineXray:
		return "xray", true
	case EngineSingBox:
		return "sing-box", true
	default:
		return "", false
	}
}

// Libc selects the sing-box Linux libc variant. LibcDefault is upstream's
// default archive; LibcGlibc and LibcMusl select the explicit suffixed builds.
// Xray has no libc variants, so LibcDefault is the only accepted value there.
type Libc string

const (
	LibcDefault Libc = ""
	LibcGlibc   Libc = "glibc"
	LibcMusl    Libc = "musl"
)

// Platform is the exact release asset platform. An empty Libc means the
// upstream default archive.
type Platform struct {
	GOOS   string
	GOARCH string
	Libc   Libc
}

// hostLibc is injectable so tests can exercise musl and glibc selection.
var hostLibc = detectHostLibc

// HostPlatform returns the platform of the running process. Build-tagged GOARM
// values are not visible at runtime, so ARM variants are not offered. On Linux
// the host libc is detected so a musl host never selects a glibc-only archive.
func HostPlatform() Platform {
	platform := Platform{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
	if platform.GOOS == "linux" {
		platform.Libc = hostLibc()
	}
	return platform
}

func detectHostLibc() Libc {
	for _, pattern := range []string{"/lib/ld-musl-*.so.1", "/lib64/ld-musl-*.so.1", "/usr/lib/ld-musl-*.so.1"} {
		if matches, err := filepath.Glob(pattern); err == nil && len(matches) > 0 {
			return LibcMusl
		}
	}
	if out, err := exec.Command("ldd", "--version").CombinedOutput(); err == nil {
		text := strings.ToLower(string(out))
		switch {
		case strings.Contains(text, "musl"):
			return LibcMusl
		case strings.Contains(text, "glibc"), strings.Contains(text, "gnu libc"), strings.Contains(text, "gnu c library"):
			return LibcGlibc
		}
	}
	// A non-musl Linux host is glibc-compatible; upstream's default archive is
	// the glibc build, but the explicit variant states the requirement.
	return LibcGlibc
}

// platformForEngine applies the host default and clears the libc variant for
// engines that have none, so a detected glibc/musl host does not make an xray
// check fail.
func platformForEngine(platform Platform, engine Engine) Platform {
	if platform.GOOS == "" && platform.GOARCH == "" {
		platform = HostPlatform()
	}
	if engine != EngineSingBox {
		platform.Libc = LibcDefault
	}
	return platform
}

func (p Platform) validate() error {
	if p.GOOS == "" || p.GOARCH == "" {
		return fmt.Errorf("%w: platform GOOS and GOARCH are required", ErrInvalidInput)
	}
	switch p.Libc {
	case LibcDefault, LibcGlibc, LibcMusl:
	default:
		return fmt.Errorf("%w: unsupported libc %q", ErrInvalidInput, p.Libc)
	}
	return nil
}

// AssetName returns the exact upstream asset name for an engine, version and
// platform. It never falls back to a similarly named asset.
func AssetName(engine Engine, version string, platform Platform) (string, error) {
	if err := platform.validate(); err != nil {
		return "", err
	}
	switch engine {
	case EngineXray:
		if platform.Libc != LibcDefault {
			return "", fmt.Errorf("%w: xray has no libc variants", ErrUnsupportedPlatform)
		}
		return xrayAssetName(platform)
	case EngineSingBox:
		return singboxAssetName(version, platform)
	default:
		return "", fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, engine)
	}
}

func xrayAssetName(p Platform) (string, error) {
	if p.GOOS != "linux" {
		return "", fmt.Errorf("%w: xray assets only exist for linux, not %s", ErrUnsupportedPlatform, p.GOOS)
	}
	switch p.GOARCH {
	case "amd64":
		return "Xray-linux-64.zip", nil
	case "arm64":
		return "Xray-linux-arm64-v8a.zip", nil
	case "386":
		return "Xray-linux-32.zip", nil
	case "riscv64":
		return "Xray-linux-riscv64.zip", nil
	case "ppc64le":
		return "Xray-linux-ppc64le.zip", nil
	default:
		return "", fmt.Errorf("%w: no xray asset for linux/%s", ErrUnsupportedPlatform, p.GOARCH)
	}
}

func singboxAssetName(version string, p Platform) (string, error) {
	if p.GOOS != "linux" {
		return "", fmt.Errorf("%w: sing-box assets only supported for linux, not %s", ErrUnsupportedPlatform, p.GOOS)
	}
	switch p.GOARCH {
	case "amd64", "arm64":
	default:
		return "", fmt.Errorf("%w: no supported sing-box asset for linux/%s", ErrUnsupportedPlatform, p.GOARCH)
	}
	suffix := ""
	switch p.Libc {
	case LibcDefault:
	case LibcGlibc, LibcMusl:
		suffix = "-" + string(p.Libc)
	default:
		return "", fmt.Errorf("%w: unsupported libc %q", ErrInvalidInput, p.Libc)
	}
	return fmt.Sprintf("sing-box-%s-linux-%s%s.tar.gz", version, p.GOARCH, suffix), nil
}

// ExpectedMember returns the one archive path that carries the executable.
func ExpectedMember(engine Engine, assetName, version string) (string, error) {
	switch engine {
	case EngineXray:
		if !strings.HasSuffix(assetName, ".zip") {
			return "", fmt.Errorf("%w: xray asset %q is not a zip", ErrInvalidInput, sanitizeText(assetName))
		}
		return "xray", nil
	case EngineSingBox:
		if !strings.HasSuffix(assetName, ".tar.gz") {
			return "", fmt.Errorf("%w: sing-box asset %q is not a tar.gz", ErrInvalidInput, sanitizeText(assetName))
		}
		top := strings.TrimSuffix(assetName, ".tar.gz")
		if !strings.HasPrefix(top, "sing-box-") || version == "" {
			return "", fmt.Errorf("%w: unexpected sing-box archive name %q", ErrInvalidInput, sanitizeText(assetName))
		}
		return top + "/sing-box", nil
	default:
		return "", fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, engine)
	}
}
