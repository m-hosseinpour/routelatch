package update

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

func TestXrayVersionCalendarOrdering(t *testing.T) {
	ordered := []string{
		"26.9.9",
		"26.9.10",
		"26.10.1",
		"26.11.9",
		"26.11.10",
		"26.12.0",
		"27.1.0",
	}
	for i := 1; i < len(ordered); i++ {
		cmp, err := CompareVersions(EngineXray, ordered[i-1], ordered[i])
		if err != nil {
			t.Fatalf("compare %s and %s: %v", ordered[i-1], ordered[i], err)
		}
		if cmp != -1 {
			t.Errorf("CompareVersions(%s, %s) = %d, want -1", ordered[i-1], ordered[i], cmp)
		}
		reverse, err := CompareVersions(EngineXray, ordered[i], ordered[i-1])
		if err != nil {
			t.Fatalf("reverse compare: %v", err)
		}
		if reverse != 1 {
			t.Errorf("reverse CompareVersions(%s, %s) = %d, want 1", ordered[i], ordered[i-1], reverse)
		}
	}
	cmp, err := CompareVersions(EngineXray, "v26.11.9", "26.11.9")
	if err != nil || cmp != 0 {
		t.Fatalf("v-prefixed equal version = (%d, %v), want (0, nil)", cmp, err)
	}

	kind, err := ClassifyUpdate(EngineXray, "26.11.9", "26.11.10")
	if err != nil || kind != UpdatePatch {
		t.Errorf("same-month classification = (%s, %v), want patch", kind, err)
	}
	kind, err = ClassifyUpdate(EngineXray, "26.11.9", "26.12.0")
	if err != nil || kind != UpdateMinor {
		t.Errorf("new-month classification = (%s, %v), want minor", kind, err)
	}
	kind, err = ClassifyUpdate(EngineXray, "26.11.9", "27.1.0")
	if err != nil || kind != UpdateMajor {
		t.Errorf("new-year classification = (%s, %v), want major", kind, err)
	}
}

func TestXrayVersionRejectsNonCalendarShape(t *testing.T) {
	for _, value := range []string{"1.8.24", "26.13.1", "26.0.1", "26.11", "26.11.9.1", "26.11.x"} {
		if _, err := CompareVersions(EngineXray, value, "26.11.9"); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("CompareVersions(%q) error = %v, want ErrInvalidInput", value, err)
		}
	}
}

func TestSingBoxVersionOrderingAndJumps(t *testing.T) {
	cases := []struct {
		current, latest string
		kind            UpdateKind
	}{
		{"1.14.4", "1.14.9", UpdatePatch},
		{"1.14.9", "1.15.0", UpdateMinor},
		{"1.15.0", "2.0.0", UpdateMajor},
		{"1.15.0-alpha.7", "1.15.0", UpdatePatch},
		{"1.14.9", "1.14.4", UpdateNone},
		{"1.14.9", "1.14.9", UpdateNone},
	}
	for _, tc := range cases {
		kind, err := ClassifyUpdate(EngineSingBox, tc.current, tc.latest)
		if err != nil {
			t.Fatalf("ClassifyUpdate(%s, %s): %v", tc.current, tc.latest, err)
		}
		if kind != tc.kind {
			t.Errorf("ClassifyUpdate(%s, %s) = %s, want %s", tc.current, tc.latest, kind, tc.kind)
		}
	}
	cmp, err := CompareVersions(EngineSingBox, "v1.14.9", "1.14.9")
	if err != nil || cmp != 0 {
		t.Errorf("v-prefixed equal version = (%d, %v), want (0, nil)", cmp, err)
	}
	if cmp, err := CompareVersions(EngineSingBox, "1.14.9-alpha.1", "1.14.9"); err != nil || cmp != -1 {
		t.Errorf("prerelease comparison = (%d, %v), want (-1, nil)", cmp, err)
	}
}

func TestAssetSelectionExactNames(t *testing.T) {
	cases := []struct {
		engine   Engine
		version  string
		platform Platform
		want     string
	}{
		{EngineXray, "26.11.9", Platform{GOOS: "linux", GOARCH: "amd64"}, "Xray-linux-64.zip"},
		{EngineXray, "26.11.9", Platform{GOOS: "linux", GOARCH: "arm64"}, "Xray-linux-arm64-v8a.zip"},
		{EngineXray, "26.11.9", Platform{GOOS: "linux", GOARCH: "riscv64"}, "Xray-linux-riscv64.zip"},
		{EngineSingBox, "1.14.9", Platform{GOOS: "linux", GOARCH: "amd64"}, "sing-box-1.14.9-linux-amd64.tar.gz"},
		{EngineSingBox, "1.14.9", Platform{GOOS: "linux", GOARCH: "arm64", Libc: LibcMusl}, "sing-box-1.14.9-linux-arm64-musl.tar.gz"},
		{EngineSingBox, "1.14.9", Platform{GOOS: "linux", GOARCH: "amd64", Libc: LibcGlibc}, "sing-box-1.14.9-linux-amd64-glibc.tar.gz"},
	}
	for _, tc := range cases {
		got, err := AssetName(tc.engine, tc.version, tc.platform)
		if err != nil {
			t.Fatalf("AssetName(%s, %s, %+v): %v", tc.engine, tc.version, tc.platform, err)
		}
		if got != tc.want {
			t.Errorf("AssetName(%s, %s, %+v) = %q, want %q", tc.engine, tc.version, tc.platform, got, tc.want)
		}
	}
}

func TestAssetSelectionRejectsUnsupported(t *testing.T) {
	cases := []struct {
		name     string
		engine   Engine
		platform Platform
		want     error
	}{
		{"xray libc variant", EngineXray, Platform{GOOS: "linux", GOARCH: "amd64", Libc: LibcMusl}, ErrUnsupportedPlatform},
		{"xray non-linux", EngineXray, Platform{GOOS: "darwin", GOARCH: "arm64"}, ErrUnsupportedPlatform},
		{"sing-box unsupported arch", EngineSingBox, Platform{GOOS: "linux", GOARCH: "386"}, ErrUnsupportedPlatform},
		{"sing-box non-linux", EngineSingBox, Platform{GOOS: "darwin", GOARCH: "amd64"}, ErrUnsupportedPlatform},
		{"sing-box unknown libc", EngineSingBox, Platform{GOOS: "linux", GOARCH: "amd64", Libc: Libc("uclibc")}, ErrInvalidInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := AssetName(tc.engine, "1.14.9", tc.platform); !errors.Is(err, tc.want) {
				t.Fatalf("AssetName error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestHostPlatformSelectsDetectedLibc(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("libc selection applies to linux")
	}
	previous := hostLibc
	t.Cleanup(func() { hostLibc = previous })
	for _, libc := range []Libc{LibcGlibc, LibcMusl} {
		hostLibc = func() Libc { return libc }
		platform := HostPlatform()
		if platform.Libc != libc {
			t.Errorf("HostPlatform().Libc = %q, want %q", platform.Libc, libc)
			continue
		}
		name, err := AssetName(EngineSingBox, "1.14.9", platform)
		if errors.Is(err, ErrUnsupportedPlatform) {
			continue
		}
		if err != nil {
			t.Fatalf("AssetName for %s host: %v", libc, err)
		}
		if !strings.Contains(name, "-"+string(libc)+".tar.gz") {
			t.Errorf("AssetName on %s host = %q, want the matching libc variant", libc, name)
		}
	}
}
