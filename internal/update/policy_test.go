package update

import (
	"strings"
	"testing"
)

func policyRelease(engine Engine, tag, assetName, digest string) Release {
	version, err := normalizeVersion(engine, tag)
	if err != nil {
		panic(err)
	}
	return Release{
		Engine:  engine,
		Tag:     tag,
		Version: version,
		Assets: []Asset{{
			Name:   assetName,
			Size:   1024,
			Digest: digest,
			URL:    "https://github.com/owner/repo/releases/download/" + tag + "/" + assetName,
		}},
	}
}

func TestDecideAutoInstallPolicy(t *testing.T) {
	goodDigest := "sha256:" + strings.Repeat("b", 64)
	platform := Platform{GOOS: "linux", GOARCH: "amd64"}

	cases := []struct {
		name             string
		input            AutoInstallInput
		wantInstall      bool
		wantConfirmation bool
		wantKind         UpdateKind
	}{
		{
			name: "xray calendar release with unchanged asset",
			input: AutoInstallInput{
				Engine:   EngineXray,
				Current:  "26.11.9",
				Release:  policyRelease(EngineXray, "v26.12.0", "Xray-linux-64.zip", goodDigest),
				Platform: platform,
			},
			wantInstall: true,
			wantKind:    UpdateMinor,
		},
		{
			name: "xray release below minimum is refused even when newer",
			input: AutoInstallInput{
				Engine:         EngineXray,
				Current:        "26.12.20",
				Release:        policyRelease(EngineXray, "v26.12.21", "Xray-linux-64.zip", goodDigest),
				Platform:       platform,
				MinimumVersion: "26.12.22",
			},
			wantKind: UpdatePatch,
		},
		{
			name: "xray year jump needs confirmation",
			input: AutoInstallInput{
				Engine:   EngineXray,
				Current:  "26.11.9",
				Release:  policyRelease(EngineXray, "v27.1.0", "Xray-linux-64.zip", goodDigest),
				Platform: platform,
			},
			wantConfirmation: true,
			wantKind:         UpdateMajor,
		},
		{
			name: "xray year jump with explicit confirmation",
			input: AutoInstallInput{
				Engine:            EngineXray,
				Current:           "26.11.9",
				Release:           policyRelease(EngineXray, "v27.1.0", "Xray-linux-64.zip", goodDigest),
				Platform:          platform,
				ConfirmMinorMajor: true,
			},
			wantInstall: true,
			wantKind:    UpdateMajor,
		},
		{
			name: "xray missing exact asset needs review",
			input: AutoInstallInput{
				Engine:   EngineXray,
				Current:  "26.11.9",
				Release:  policyRelease(EngineXray, "v26.12.0", "Xray-linux-arm64-v8a.zip", goodDigest),
				Platform: platform,
			},
			wantConfirmation: true,
			wantKind:         UpdateMinor,
		},
		{
			name: "xray missing digest needs review",
			input: AutoInstallInput{
				Engine:   EngineXray,
				Current:  "26.11.9",
				Release:  policyRelease(EngineXray, "v26.12.0", "Xray-linux-64.zip", ""),
				Platform: platform,
			},
			wantConfirmation: true,
			wantKind:         UpdateMinor,
		},
		{
			name: "sing-box patch inside the minor auto-installs",
			input: AutoInstallInput{
				Engine:   EngineSingBox,
				Current:  "1.14.4",
				Release:  policyRelease(EngineSingBox, "v1.14.9", "sing-box-1.14.9-linux-amd64.tar.gz", goodDigest),
				Platform: platform,
			},
			wantInstall: true,
			wantKind:    UpdatePatch,
		},
		{
			name: "sing-box minor jump needs confirmation",
			input: AutoInstallInput{
				Engine:   EngineSingBox,
				Current:  "1.14.9",
				Release:  policyRelease(EngineSingBox, "v1.15.0", "sing-box-1.15.0-linux-amd64.tar.gz", goodDigest),
				Platform: platform,
			},
			wantConfirmation: true,
			wantKind:         UpdateMinor,
		},
		{
			name: "sing-box minor jump with explicit confirmation",
			input: AutoInstallInput{
				Engine:            EngineSingBox,
				Current:           "1.14.9",
				Release:           policyRelease(EngineSingBox, "v1.15.0", "sing-box-1.15.0-linux-amd64.tar.gz", goodDigest),
				Platform:          platform,
				ConfirmMinorMajor: true,
			},
			wantInstall: true,
			wantKind:    UpdateMinor,
		},
		{
			name: "sing-box major jump with explicit confirmation",
			input: AutoInstallInput{
				Engine:            EngineSingBox,
				Current:           "1.15.1",
				Release:           policyRelease(EngineSingBox, "v2.0.0", "sing-box-2.0.0-linux-amd64.tar.gz", goodDigest),
				Platform:          platform,
				ConfirmMinorMajor: true,
			},
			wantInstall: true,
			wantKind:    UpdateMajor,
		},
		{
			name: "prerelease never auto-installs",
			input: AutoInstallInput{
				Engine:  EngineSingBox,
				Current: "1.14.9",
				Release: Release{
					Engine:     EngineSingBox,
					Tag:        "v1.15.0-alpha.1",
					Version:    "1.15.0-alpha.1",
					Prerelease: true,
					Assets:     []Asset{{Name: "sing-box-1.15.0-alpha.1-linux-amd64.tar.gz", Size: 1, Digest: goodDigest, URL: "https://github.com/x"}},
				},
				Platform: platform,
			},
		},
		{
			name: "older release is not installed",
			input: AutoInstallInput{
				Engine:   EngineSingBox,
				Current:  "1.14.9",
				Release:  policyRelease(EngineSingBox, "v1.14.4", "sing-box-1.14.4-linux-amd64.tar.gz", goodDigest),
				Platform: platform,
			},
			wantKind: UpdateNone,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, err := DecideAutoInstall(tc.input)
			if err != nil {
				t.Fatalf("DecideAutoInstall: %v", err)
			}
			if decision.Install != tc.wantInstall {
				t.Errorf("Install = %v, want %v (reason: %s)", decision.Install, tc.wantInstall, decision.Reason)
			}
			if decision.NeedsConfirmation != tc.wantConfirmation {
				t.Errorf("NeedsConfirmation = %v, want %v (reason: %s)", decision.NeedsConfirmation, tc.wantConfirmation, decision.Reason)
			}
			if decision.Kind != tc.wantKind {
				t.Errorf("Kind = %s, want %s", decision.Kind, tc.wantKind)
			}
		})
	}
}
