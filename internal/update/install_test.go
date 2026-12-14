package update

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func versionScript(version string) []byte {
	return []byte("#!/bin/sh\necho '" + version + "'\n")
}

func assetServer(t *testing.T, data []byte) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/second", http.StatusFound)
	})
	mux.HandleFunc("/second", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/final", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/final", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(data)
	})
	return httptest.NewServer(mux)
}

func newTestInstaller(t *testing.T, dir string) *Installer {
	t.Helper()
	installer, err := NewInstaller(InstallerConfig{
		Dir:               dir,
		AllowedAssetHosts: []string{"127.0.0.1"},
		VersionTimeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewInstaller: %v", err)
	}
	return installer
}

func TestInstallXrayAndRollback(t *testing.T) {
	oldZip := zipFixture(t,
		zipMember{name: "xray", body: versionScript("Xray 26.11.9"), mode: 0o755},
		zipMember{name: "LICENSE", body: []byte("license"), mode: 0o644},
	)
	newZip := zipFixture(t,
		zipMember{name: "xray", body: versionScript("Xray 26.12.0"), mode: 0o755},
		zipMember{name: "LICENSE", body: []byte("license"), mode: 0o644},
	)
	oldServer := assetServer(t, oldZip)
	defer oldServer.Close()
	newServer := assetServer(t, newZip)
	defer newServer.Close()

	dir := t.TempDir()
	installer := newTestInstaller(t, dir)
	platform := Platform{GOOS: "linux", GOARCH: "amd64"}

	oldRelease := releaseWithAsset(EngineXray, "v26.11.9", "Xray-linux-64.zip", oldServer.URL+"/start", oldZip)
	result, err := installer.Install(context.Background(), oldRelease, platform)
	if err != nil {
		t.Fatalf("first Install: %v", err)
	}
	if result.Version != "26.11.9" || result.PreviousVersion != "" {
		t.Errorf("first result = %+v", result)
	}
	if !strings.Contains(result.VersionOutput, "26.11.9") {
		t.Errorf("version output = %q", result.VersionOutput)
	}
	current, err := installer.Current(EngineXray)
	if err != nil || current != "26.11.9" {
		t.Fatalf("Current = (%q, %v), want 26.11.9", current, err)
	}
	path, err := installer.CurrentPath(EngineXray)
	if err != nil {
		t.Fatalf("CurrentPath: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat installed binary: %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("installed mode = %o, want 0755", info.Mode().Perm())
	}

	newRelease := releaseWithAsset(EngineXray, "v26.12.0", "Xray-linux-64.zip", newServer.URL+"/start", newZip)
	result, err = installer.Install(context.Background(), newRelease, platform)
	if err != nil {
		t.Fatalf("second Install: %v", err)
	}
	if result.PreviousVersion != "26.11.9" {
		t.Errorf("PreviousVersion = %q, want 26.11.9", result.PreviousVersion)
	}
	current, err = installer.Current(EngineXray)
	if err != nil || current != "26.12.0" {
		t.Fatalf("Current after update = (%q, %v), want 26.12.0", current, err)
	}

	rolledBack, err := installer.Rollback(EngineXray)
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if rolledBack != "26.11.9" {
		t.Errorf("Rollback returned %q, want 26.11.9", rolledBack)
	}
	current, err = installer.Current(EngineXray)
	if err != nil || current != "26.11.9" {
		t.Fatalf("Current after rollback = (%q, %v), want 26.11.9", current, err)
	}
	if _, err := installer.Rollback(EngineXray); err != nil {
		t.Fatalf("second Rollback: %v", err)
	}
	current, err = installer.Current(EngineXray)
	if err != nil || current != "26.12.0" {
		t.Fatalf("Current after second rollback = (%q, %v), want 26.12.0", current, err)
	}
}

func TestInstallSingBoxTar(t *testing.T) {
	assetName := "sing-box-1.14.9-linux-amd64.tar.gz"
	top := strings.TrimSuffix(assetName, ".tar.gz")
	tarData := tarFixture(t,
		tarMember{name: top + "/", typeflag: tar.TypeDir},
		tarMember{name: top + "/sing-box", body: versionScript("1.14.9"), mode: 0o755},
		tarMember{name: top + "/LICENSE", body: []byte("license"), mode: 0o644},
	)
	server := assetServer(t, tarData)
	defer server.Close()
	installer := newTestInstaller(t, t.TempDir())
	release := releaseWithAsset(EngineSingBox, "v1.14.9", assetName, server.URL+"/start", tarData)
	result, err := installer.Install(context.Background(), release, Platform{GOOS: "linux", GOARCH: "amd64"})
	if err != nil {
		t.Fatalf("Install sing-box: %v", err)
	}
	if result.Version != "1.14.9" || !strings.Contains(result.VersionOutput, "1.14.9") {
		t.Errorf("result = %+v", result)
	}
}

func TestInstallFailsClosedOnIntegrityProblems(t *testing.T) {
	zipData := zipFixture(t, zipMember{name: "xray", body: versionScript("26.11.9"), mode: 0o755})
	platform := Platform{GOOS: "linux", GOARCH: "amd64"}
	assetName := "Xray-linux-64.zip"

	t.Run("digest mismatch", func(t *testing.T) {
		server := assetServer(t, zipData)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineXray, "v26.11.9", assetName, server.URL+"/start", zipData)
		release.Assets[0].Digest = digestOf([]byte("different bytes"))
		if _, err := installer.Install(context.Background(), release, platform); !errors.Is(err, ErrDigestMismatch) {
			t.Fatalf("Install error = %v, want ErrDigestMismatch", err)
		}
		if _, err := installer.Current(EngineXray); !errors.Is(err, ErrNotInstalled) {
			t.Fatalf("Current error = %v, want ErrNotInstalled", err)
		}
	})

	t.Run("truncated body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", fmt.Sprint(len(zipData)+128))
			_, _ = w.Write(zipData)
		}))
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineXray, "v26.11.9", assetName, server.URL, zipData)
		release.Assets[0].Size = int64(len(zipData) + 128)
		if _, err := installer.Install(context.Background(), release, platform); err == nil {
			t.Fatal("Install accepted a truncated body")
		}
		if _, err := installer.Current(EngineXray); !errors.Is(err, ErrNotInstalled) {
			t.Fatalf("Current error = %v, want ErrNotInstalled", err)
		}
	})

	t.Run("wrong asset name", func(t *testing.T) {
		server := assetServer(t, zipData)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineXray, "v26.11.9", "Xray-linux-arm64-v8a.zip", server.URL+"/start", zipData)
		if _, err := installer.Install(context.Background(), release, platform); !errors.Is(err, ErrNoAsset) {
			t.Fatalf("Install error = %v, want ErrNoAsset", err)
		}
	})

	t.Run("version probe failure", func(t *testing.T) {
		bad := zipFixture(t, zipMember{name: "xray", body: []byte("#!/bin/sh\nexit 7\n"), mode: 0o755})
		server := assetServer(t, bad)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineXray, "v26.11.9", assetName, server.URL+"/start", bad)
		if _, err := installer.Install(context.Background(), release, platform); !errors.Is(err, ErrVersionProbe) {
			t.Fatalf("Install error = %v, want ErrVersionProbe", err)
		}
	})

	t.Run("version probe mismatch", func(t *testing.T) {
		bad := zipFixture(t, zipMember{name: "xray", body: versionScript("Xray 26.99.9"), mode: 0o755})
		server := assetServer(t, bad)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineXray, "v26.11.9", assetName, server.URL+"/start", bad)
		if _, err := installer.Install(context.Background(), release, platform); !errors.Is(err, ErrVersionProbe) {
			t.Fatalf("Install error = %v, want ErrVersionProbe", err)
		}
		if _, err := installer.Current(EngineXray); !errors.Is(err, ErrNotInstalled) {
			t.Fatalf("Current error = %v, want ErrNotInstalled", err)
		}
	})

	t.Run("normalized probe output", func(t *testing.T) {
		good := zipFixture(t, zipMember{
			name: "xray",
			body: []byte("#!/bin/sh\necho 'Xray v26.11.9 (go1.25.5 linux/amd64)'\n"),
			mode: 0o755,
		})
		server := assetServer(t, good)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineXray, "v26.11.9", assetName, server.URL+"/start", good)
		if _, err := installer.Install(context.Background(), release, platform); err != nil {
			t.Fatalf("Install with normalized version output: %v", err)
		}
	})
}

func TestInstallRejectsUnsafeAndUnexpectedMembers(t *testing.T) {
	platform := Platform{GOOS: "linux", GOARCH: "amd64"}
	script := versionScript("26.11.9")

	t.Run("zip path traversal", func(t *testing.T) {
		data := zipFixture(t,
			zipMember{name: "../evil", body: []byte("bad"), mode: 0o755},
			zipMember{name: "xray", body: script, mode: 0o755},
		)
		server := assetServer(t, data)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineXray, "v26.11.9", "Xray-linux-64.zip", server.URL+"/start", data)
		if _, err := installer.Install(context.Background(), release, platform); !errors.Is(err, ErrUnsafeMember) {
			t.Fatalf("Install error = %v, want ErrUnsafeMember", err)
		}
	})

	t.Run("zip absolute path", func(t *testing.T) {
		data := zipFixture(t,
			zipMember{name: "/etc/evil", body: []byte("bad"), mode: 0o755},
			zipMember{name: "xray", body: script, mode: 0o755},
		)
		server := assetServer(t, data)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineXray, "v26.11.9", "Xray-linux-64.zip", server.URL+"/start", data)
		if _, err := installer.Install(context.Background(), release, platform); !errors.Is(err, ErrUnsafeMember) {
			t.Fatalf("Install error = %v, want ErrUnsafeMember", err)
		}
	})

	t.Run("zip symlink", func(t *testing.T) {
		data := zipFixture(t,
			zipMember{name: "xray-link", body: []byte("/etc/passwd"), mode: os.ModeSymlink | 0o777},
			zipMember{name: "xray", body: script, mode: 0o755},
		)
		server := assetServer(t, data)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineXray, "v26.11.9", "Xray-linux-64.zip", server.URL+"/start", data)
		if _, err := installer.Install(context.Background(), release, platform); !errors.Is(err, ErrUnsafeMember) {
			t.Fatalf("Install error = %v, want ErrUnsafeMember", err)
		}
	})

	t.Run("tar symlink", func(t *testing.T) {
		assetName := "sing-box-1.14.9-linux-amd64.tar.gz"
		top := strings.TrimSuffix(assetName, ".tar.gz")
		data := tarFixture(t,
			tarMember{name: top + "/sing-box", body: script, mode: 0o755},
			tarMember{name: top + "/link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
		)
		server := assetServer(t, data)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineSingBox, "v1.14.9", assetName, server.URL+"/start", data)
		if _, err := installer.Install(context.Background(), release, Platform{GOOS: "linux", GOARCH: "amd64"}); !errors.Is(err, ErrUnsafeMember) {
			t.Fatalf("Install error = %v, want ErrUnsafeMember", err)
		}
	})

	t.Run("tar path traversal", func(t *testing.T) {
		assetName := "sing-box-1.14.9-linux-amd64.tar.gz"
		top := strings.TrimSuffix(assetName, ".tar.gz")
		data := tarFixture(t,
			tarMember{name: top + "/../evil", body: []byte("bad"), mode: 0o755},
			tarMember{name: top + "/sing-box", body: script, mode: 0o755},
		)
		server := assetServer(t, data)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineSingBox, "v1.14.9", assetName, server.URL+"/start", data)
		if _, err := installer.Install(context.Background(), release, Platform{GOOS: "linux", GOARCH: "amd64"}); !errors.Is(err, ErrUnsafeMember) {
			t.Fatalf("Install error = %v, want ErrUnsafeMember", err)
		}
	})

	t.Run("tar absolute path", func(t *testing.T) {
		assetName := "sing-box-1.14.9-linux-amd64.tar.gz"
		data := tarFixture(t,
			tarMember{name: "/etc/evil", body: []byte("bad"), mode: 0o755},
			tarMember{name: "sing-box-1.14.9-linux-amd64/sing-box", body: script, mode: 0o755},
		)
		server := assetServer(t, data)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineSingBox, "v1.14.9", assetName, server.URL+"/start", data)
		if _, err := installer.Install(context.Background(), release, Platform{GOOS: "linux", GOARCH: "amd64"}); !errors.Is(err, ErrUnsafeMember) {
			t.Fatalf("Install error = %v, want ErrUnsafeMember", err)
		}
	})

	t.Run("tar duplicate expected member", func(t *testing.T) {
		assetName := "sing-box-1.14.9-linux-amd64.tar.gz"
		top := strings.TrimSuffix(assetName, ".tar.gz")
		data := tarFixture(t,
			tarMember{name: top + "/sing-box", body: script, mode: 0o755},
			tarMember{name: top + "/sing-box", body: script, mode: 0o755},
		)
		server := assetServer(t, data)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineSingBox, "v1.14.9", assetName, server.URL+"/start", data)
		if _, err := installer.Install(context.Background(), release, Platform{GOOS: "linux", GOARCH: "amd64"}); !errors.Is(err, ErrUnsafeMember) {
			t.Fatalf("Install error = %v, want ErrUnsafeMember", err)
		}
	})

	t.Run("extra executable member", func(t *testing.T) {
		data := zipFixture(t,
			zipMember{name: "xray", body: script, mode: 0o755},
			zipMember{name: "helper", body: script, mode: 0o755},
		)
		server := assetServer(t, data)
		defer server.Close()
		installer := newTestInstaller(t, t.TempDir())
		release := releaseWithAsset(EngineXray, "v26.11.9", "Xray-linux-64.zip", server.URL+"/start", data)
		if _, err := installer.Install(context.Background(), release, platform); !errors.Is(err, ErrUnexpectedMember) {
			t.Fatalf("Install error = %v, want ErrUnexpectedMember", err)
		}
	})
}

func TestInstallRejectsUnlistedRedirectHost(t *testing.T) {
	data := zipFixture(t, zipMember{name: "xray", body: versionScript("26.11.9"), mode: 0o755})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, port, err := net.SplitHostPort(r.Host)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "http://localhost:"+port+"/final", http.StatusFound)
	}))
	defer server.Close()
	installer := newTestInstaller(t, t.TempDir())
	release := releaseWithAsset(EngineXray, "v26.11.9", "Xray-linux-64.zip", server.URL+"/start", data)
	_, err := installer.Install(context.Background(), release, Platform{GOOS: "linux", GOARCH: "amd64"})
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("Install error = %v, want host allowlist refusal", err)
	}
}

func TestInstallerPreservesCallerRedirectPolicy(t *testing.T) {
	sentinel := errors.New("caller redirect policy")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/final", http.StatusFound)
	}))
	defer server.Close()
	installer, err := NewInstaller(InstallerConfig{
		Dir:               t.TempDir(),
		AllowedAssetHosts: []string{"127.0.0.1"},
		VersionTimeout:    10 * time.Second,
		HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return sentinel
		}},
	})
	if err != nil {
		t.Fatalf("NewInstaller: %v", err)
	}
	release := releaseWithAsset(EngineXray, "v26.11.9", "Xray-linux-64.zip", server.URL, []byte("x"))
	_, err = installer.Install(context.Background(), release, Platform{GOOS: "linux", GOARCH: "amd64"})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Install error = %v, want the caller's redirect policy error", err)
	}
}

func TestInstallRedirectHopLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/again", http.StatusFound)
	}))
	defer server.Close()
	installer := newTestInstaller(t, t.TempDir())
	release := releaseWithAsset(EngineXray, "v26.11.9", "Xray-linux-64.zip", server.URL, []byte("x"))
	_, err := installer.Install(context.Background(), release, Platform{GOOS: "linux", GOARCH: "amd64"})
	if err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("Install error = %v, want a redirect-hop-limit diagnostic", err)
	}
}

func TestNewInstallerHardensRoot(t *testing.T) {
	t.Run("symlink root", func(t *testing.T) {
		real := t.TempDir()
		link := filepath.Join(t.TempDir(), "root")
		if err := os.Symlink(real, link); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		if _, err := NewInstaller(InstallerConfig{Dir: link}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("NewInstaller(symlink root) error = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("symlinked component", func(t *testing.T) {
		base := t.TempDir()
		target := filepath.Join(base, "target")
		if err := os.Mkdir(target, 0o755); err != nil {
			t.Fatalf("mkdir target: %v", err)
		}
		link := filepath.Join(base, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		root := filepath.Join(link, "sub")
		if err := os.Mkdir(root, 0o755); err != nil {
			t.Fatalf("mkdir root: %v", err)
		}
		if _, err := NewInstaller(InstallerConfig{Dir: root}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("NewInstaller(symlinked component) error = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("world-writable root", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o777); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		if _, err := NewInstaller(InstallerConfig{Dir: dir}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("NewInstaller(world-writable root) error = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("foreign owner", func(t *testing.T) {
		dir := t.TempDir()
		previous := currentUID
		currentUID = func() int { return previous() + 1 }
		t.Cleanup(func() { currentUID = previous })
		if _, err := NewInstaller(InstallerConfig{Dir: dir}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("NewInstaller(foreign owner) error = %v, want ErrInvalidInput", err)
		}
	})
}

func TestInstallRejectsUnsafeEngineDirectory(t *testing.T) {
	dir := t.TempDir()
	installer := newTestInstaller(t, dir)
	engineDir := filepath.Join(dir, string(EngineXray))
	if err := os.Mkdir(engineDir, 0o777); err != nil {
		t.Fatalf("mkdir engine dir: %v", err)
	}
	if err := os.Chmod(engineDir, 0o777); err != nil {
		t.Fatalf("chmod engine dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(engineDir, 0o755) })
	release := releaseWithAsset(EngineXray, "v26.11.9", "Xray-linux-64.zip", "https://github.com/owner/repo/x.zip", []byte("x"))
	if _, err := installer.Install(context.Background(), release, Platform{GOOS: "linux", GOARCH: "amd64"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Install(world-writable engine dir) error = %v, want ErrInvalidInput", err)
	}
}

func TestCurrentRejectsUnsafeTarget(t *testing.T) {
	t.Run("symlink target", func(t *testing.T) {
		dir := t.TempDir()
		installer := newTestInstaller(t, dir)
		engineDir := filepath.Join(dir, string(EngineXray))
		if err := os.MkdirAll(engineDir, 0o755); err != nil {
			t.Fatalf("mkdir engine dir: %v", err)
		}
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(engineDir, "26.11.9")); err != nil {
			t.Fatalf("symlink version: %v", err)
		}
		if err := os.Symlink("26.11.9", filepath.Join(engineDir, "current")); err != nil {
			t.Fatalf("symlink current: %v", err)
		}
		if _, err := installer.Current(EngineXray); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("Current error = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("foreign target owner", func(t *testing.T) {
		dir := t.TempDir()
		installer := newTestInstaller(t, dir)
		engineDir := filepath.Join(dir, string(EngineXray))
		versionDir := filepath.Join(engineDir, "26.11.9")
		if err := os.MkdirAll(versionDir, 0o755); err != nil {
			t.Fatalf("mkdir version dir: %v", err)
		}
		if err := os.Symlink("26.11.9", filepath.Join(engineDir, "current")); err != nil {
			t.Fatalf("symlink current: %v", err)
		}
		previous := currentUID
		currentUID = func() int { return previous() + 1 }
		t.Cleanup(func() { currentUID = previous })
		if _, err := installer.Current(EngineXray); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("Current error = %v, want ErrInvalidInput", err)
		}
	})
}

func TestInstallPermissionFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission bits")
	}
	data := zipFixture(t, zipMember{name: "xray", body: versionScript("26.11.9"), mode: 0o755})
	server := assetServer(t, data)
	defer server.Close()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	installer := newTestInstaller(t, dir)
	release := releaseWithAsset(EngineXray, "v26.11.9", "Xray-linux-64.zip", server.URL+"/start", data)
	if _, err := installer.Install(context.Background(), release, Platform{GOOS: "linux", GOARCH: "amd64"}); err == nil {
		t.Fatal("Install succeeded in a read-only directory")
	}
	if _, err := installer.Current(EngineXray); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Current error = %v, want ErrNotInstalled", err)
	}
}

func TestInstallRejectsSystemRootPath(t *testing.T) {
	if _, err := NewInstaller(InstallerConfig{Dir: "/"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("NewInstaller(root) error = %v, want ErrInvalidInput", err)
	}
}
