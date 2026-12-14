package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func checkFixture(t *testing.T, release Release) []byte {
	t.Helper()
	data, err := json.Marshal(release)
	if err != nil {
		t.Fatalf("marshal release fixture: %v", err)
	}
	return data
}

func testRelease(engine Engine, tag string, assets ...Asset) Release {
	version, err := normalizeVersion(engine, tag)
	if err != nil {
		panic(err)
	}
	return Release{Engine: engine, Tag: tag, Version: version, Assets: assets}
}

func githubAsset(name string) Asset {
	return Asset{
		Name:   name,
		Size:   100,
		Digest: "sha256:" + strings.Repeat("a", 64),
		URL:    "https://github.com/owner/repo/releases/download/v1/" + name,
	}
}

func testChecker(t *testing.T, server *httptest.Server, hosts ...string) *Checker {
	t.Helper()
	checker, err := NewChecker(CheckerConfig{
		BaseURL:           server.URL,
		Platform:          Platform{GOOS: "linux", GOARCH: "amd64"},
		AllowedAssetHosts: hosts,
	})
	if err != nil {
		t.Fatalf("NewChecker: %v", err)
	}
	return checker
}

func TestCheckerSelectsLatestReleaseAndExactAsset(t *testing.T) {
	body := checkFixture(t,
		testRelease(EngineXray, "v26.11.9", githubAsset("Xray-linux-arm64-v8a.zip"), githubAsset("Xray-linux-64.zip")),
	)
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write(body)
	}))
	defer server.Close()
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	checker, err := NewChecker(CheckerConfig{
		BaseURL:  server.URL,
		Now:      func() time.Time { return now },
		Platform: Platform{GOOS: "linux", GOARCH: "amd64"},
	})
	if err != nil {
		t.Fatalf("NewChecker: %v", err)
	}
	status := checker.Check(context.Background(), EngineXray, "26.11.8")
	if status.Err != nil {
		t.Fatalf("Check error: %v", status.Err)
	}
	if gotPath != "/repos/XTLS/Xray-core/releases/latest" {
		t.Errorf("request path = %q", gotPath)
	}
	if status.Latest != "26.11.9" {
		t.Errorf("Latest = %q, want 26.11.9", status.Latest)
	}
	if !status.UpdateAvailable {
		t.Error("UpdateAvailable = false, want true")
	}
	if status.Asset.Name != "Xray-linux-64.zip" {
		t.Errorf("Asset = %q, want Xray-linux-64.zip", status.Asset.Name)
	}
	if !status.CheckedAt.Equal(now) {
		t.Errorf("CheckedAt = %s, want %s", status.CheckedAt, now)
	}

	status = checker.Check(context.Background(), EngineXray, "26.11.9")
	if status.Err != nil {
		t.Fatalf("equal-version Check error: %v", status.Err)
	}
	if status.UpdateAvailable {
		t.Error("equal version reported an update")
	}
}

func TestCheckerRejectsPrereleaseFromLatest(t *testing.T) {
	prerelease := Release{Tag: "v26.12.0-beta.1", Prerelease: true, Assets: []Asset{githubAsset("Xray-linux-64.zip")}}
	body := checkFixture(t, prerelease)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer server.Close()
	status := testChecker(t, server).Check(context.Background(), EngineXray, "26.11.9")
	if !errors.Is(status.Err, ErrNoStableRelease) {
		t.Fatalf("Check error = %v, want ErrNoStableRelease", status.Err)
	}
}

func TestCheckerRejectsUnflaggedSemverPrerelease(t *testing.T) {
	unflagged := testRelease(EngineSingBox, "v1.15.0-alpha.1", githubAsset("sing-box-1.15.0-alpha.1-linux-amd64.tar.gz"))
	body := checkFixture(t, unflagged)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer server.Close()
	status := testChecker(t, server).Check(context.Background(), EngineSingBox, "1.14.4")
	if !errors.Is(status.Err, ErrNoStableRelease) {
		t.Fatalf("Check error = %v, want ErrNoStableRelease", status.Err)
	}
}

func TestCheckerSurfacesUnparseableTag(t *testing.T) {
	legacy := Release{Tag: "v1.8.24", Assets: []Asset{githubAsset("Xray-linux-64.zip")}}
	body := checkFixture(t, legacy)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer server.Close()
	status := testChecker(t, server).Check(context.Background(), EngineXray, "26.11.9")
	if !errors.Is(status.Err, ErrInvalidInput) {
		t.Fatalf("Check error = %v, want a tag diagnostic", status.Err)
	}
	if !strings.Contains(status.Err.Error(), "1.8.24") {
		t.Errorf("error %q does not name the unparseable tag", status.Err)
	}
}

func TestCheckerETagReturnsNotModified(t *testing.T) {
	body := checkFixture(t, testRelease(EngineXray, "v26.11.9", githubAsset("Xray-linux-64.zip")))
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("If-None-Match") == `"release-v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"release-v1"`)
		_, _ = w.Write(body)
	}))
	defer server.Close()
	checker := testChecker(t, server)
	first := checker.Check(context.Background(), EngineXray, "26.11.9")
	if first.Err != nil || first.NotModified {
		t.Fatalf("first Check = (%+v), want a 200", first)
	}
	second := checker.Check(context.Background(), EngineXray, "26.11.9")
	if second.Err != nil {
		t.Fatalf("second Check error: %v", second.Err)
	}
	if !second.NotModified {
		t.Error("second Check NotModified = false, want true")
	}
	if second.Latest != first.Latest || second.Asset.Name != first.Asset.Name {
		t.Errorf("304 result lost cached release: %+v vs %+v", second, first)
	}
	if calls.Load() != 2 {
		t.Errorf("HTTP calls = %d, want 2", calls.Load())
	}
}

func TestCheckerRejectsNotModifiedWithoutCache(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotModified)
	}))
	defer server.Close()
	status := testChecker(t, server).Check(context.Background(), EngineXray, "26.11.9")
	if status.Err == nil || !strings.Contains(status.Err.Error(), "304 without a cached response") {
		t.Fatalf("Check error = %v, want a 304-without-cache diagnostic", status.Err)
	}
}

func TestCheckerFollowsRedirectChain(t *testing.T) {
	body := checkFixture(t, testRelease(EngineSingBox, "v1.14.9", githubAsset("sing-box-1.14.9-linux-amd64.tar.gz")))
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/SagerNet/sing-box/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/hop", http.StatusFound)
	})
	mux.HandleFunc("/hop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/final", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/final", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	status := testChecker(t, server, "127.0.0.1").Check(context.Background(), EngineSingBox, "1.14.4")
	if status.Err != nil {
		t.Fatalf("Check through redirects: %v", status.Err)
	}
	if status.Latest != "1.14.9" || !status.UpdateAvailable {
		t.Errorf("redirected Check = latest %q update %v", status.Latest, status.UpdateAvailable)
	}
}

func TestCheckerRejectsUnlistedRedirectHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, port, err := net.SplitHostPort(r.Host)
		if err != nil {
			http.Error(w, "bad host", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "http://localhost:"+port+"/final", http.StatusFound)
	}))
	defer server.Close()
	status := testChecker(t, server, "127.0.0.1").Check(context.Background(), EngineSingBox, "1.14.4")
	if status.Err == nil || !strings.Contains(status.Err.Error(), "not allowed") {
		t.Fatalf("Check error = %v, want a host-allowlist refusal", status.Err)
	}
}

func TestCheckerPreservesCallerRedirectPolicy(t *testing.T) {
	sentinel := errors.New("caller redirect policy")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/final", http.StatusFound)
	}))
	defer server.Close()
	checker, err := NewChecker(CheckerConfig{
		BaseURL:           server.URL,
		Platform:          Platform{GOOS: "linux", GOARCH: "amd64"},
		AllowedAssetHosts: []string{"127.0.0.1"},
		HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return sentinel
		}},
	})
	if err != nil {
		t.Fatalf("NewChecker: %v", err)
	}
	status := checker.Check(context.Background(), EngineXray, "26.11.9")
	if !errors.Is(status.Err, sentinel) {
		t.Fatalf("Check error = %v, want the caller's redirect policy error", status.Err)
	}
}

func TestCheckerRedirectHopLimit(t *testing.T) {
	var redirects atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirects.Add(1)
		http.Redirect(w, r, "/again", http.StatusFound)
	}))
	defer server.Close()
	status := testChecker(t, server, "127.0.0.1").Check(context.Background(), EngineXray, "26.11.9")
	if status.Err == nil || !strings.Contains(status.Err.Error(), "exceeded") {
		t.Fatalf("Check error = %v, want a redirect-hop-limit diagnostic", status.Err)
	}
	if got := redirects.Load(); got > int32(maxRedirects+2) {
		t.Errorf("server saw %d redirect requests, want the chain stopped near %d", got, maxRedirects)
	}
}

func TestCheckerClassifiesRateLimit(t *testing.T) {
	reset := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
	}))
	defer server.Close()
	status := testChecker(t, server).Check(context.Background(), EngineXray, "26.11.9")
	var rateErr *RateLimitError
	if !errors.As(status.Err, &rateErr) {
		t.Fatalf("Check error = %v, want RateLimitError", status.Err)
	}
	if !rateErr.Reset.Equal(reset) {
		t.Errorf("reset = %s, want %s", rateErr.Reset, reset)
	}
}

func TestCheckerRejectsWrongAsset(t *testing.T) {
	body := checkFixture(t, testRelease(EngineXray, "v26.11.9", githubAsset("Xray-linux-arm64-v8a.zip")))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer server.Close()
	status := testChecker(t, server).Check(context.Background(), EngineXray, "26.11.9")
	if !errors.Is(status.Err, ErrNoAsset) {
		t.Fatalf("Check error = %v, want ErrNoAsset", status.Err)
	}
	if status.Latest != "26.11.9" {
		t.Errorf("Latest = %q even though asset selection failed", status.Latest)
	}
}

func TestCheckerReleaseResponseCap(t *testing.T) {
	t.Run("within cap", func(t *testing.T) {
		release := testRelease(EngineXray, "v26.11.9", githubAsset("Xray-linux-64.zip"))
		release.Name = strings.Repeat("n", MaxReleaseJSONBytes/2)
		body := checkFixture(t, release)
		if len(body) > MaxReleaseJSONBytes {
			t.Fatalf("fixture is %d bytes, already over the %d cap", len(body), MaxReleaseJSONBytes)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(body)
		}))
		defer server.Close()
		status := testChecker(t, server).Check(context.Background(), EngineXray, "26.11.8")
		if status.Err != nil {
			t.Fatalf("Check error: %v", status.Err)
		}
		if status.Latest != "26.11.9" {
			t.Errorf("Latest = %q, want 26.11.9", status.Latest)
		}
	})

	t.Run("exceeds cap", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprint(w, strings.Repeat("x", MaxReleaseJSONBytes+1))
		}))
		defer server.Close()
		status := testChecker(t, server).Check(context.Background(), EngineXray, "26.11.9")
		if !errors.Is(status.Err, ErrResponseTooLarge) {
			t.Fatalf("Check error = %v, want ErrResponseTooLarge", status.Err)
		}
	})
}
