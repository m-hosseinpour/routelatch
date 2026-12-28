// Package acceptance drives the shipped RouteLatch binary as a real process
// against loopback-only peers. It is a client of the product: it never imports
// internal/control, internal/frontend or any other runtime package, and it
// talks to the service only through the documented CLI/management surface
// (docs/contracts.md §7).
//
// Each test gets an isolated temp HOME/XDG/data dir, loopback ports and its own
// exit fixtures: VLESS/Trojan exits run as child processes of this test binary
// (exactly the T1 technique, so the product process still holds one core) and
// the SOCKS5 exit is a small loopback server owned by the test.
package acceptance

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// productBin is the RouteLatch binary under test and externalXrayBin is the
// separate upstream Xray process it drives. Both are built once in TestMain so
// every test exercises the same artifacts through real exec boundaries.
var productBin string
var externalXrayBin string

func TestMain(m *testing.M) {
	// The VLESS/Trojan exit helpers are this same test binary re-executed; they
	// must not build the product again (they may run in a minimal environment).
	if os.Getenv("RL_ACCEPT_EXIT_HELPER") == "1" {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "rl-acceptance-bin-")
	if err != nil {
		fmt.Printf("FAIL A13 cannot create temp dir for the product binary: %v\n", err)
		os.Exit(1)
	}
	bin := filepath.Join(dir, "routelatch")
	// The product embeds the patched Xray core. Prepare the same overlay and
	// alternate modfile that scripts/build.sh uses, so this test never builds
	// an unpatched product (the compile guard would reject it anyway). Always
	// regenerate: a stale overlay from an earlier patch set or module version
	// must not be silently reused.
	root := filepath.Join("..", "..")
	prep := exec.Command("sh", "scripts/xray-overlay.sh", ".build/xray-core/overlay.json")
	prep.Dir = root
	prep.Stdout = os.Stdout
	prep.Stderr = os.Stderr
	if err := prep.Run(); err != nil {
		fmt.Printf("FAIL A13 cannot prepare the Xray overlay: %v\n", err)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	build := exec.Command("go", "build",
		"-modfile=.build/xray-core/overlay.mod",
		"-overlay=.build/xray-core/overlay.json",
		"-o", bin, "./cmd/routelatch")
	build.Dir = root
	build.Stdout = os.Stdout
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		fmt.Printf("FAIL A13 cannot build the product binary: %v\n", err)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	productBin = bin
	// The main routing engine is the separate external Xray process. Build the
	// upstream binary once and hand every child its absolute path so the
	// offline suite never reaches the release channel.
	xray := filepath.Join(dir, "xray")
	buildXray := exec.Command("go", "build", "-mod=readonly", "-o", xray, "github.com/xtls/xray-core/main")
	buildXray.Dir = filepath.Join(root, "internal", "xrayfixture")
	buildXray.Env = withoutGOFLAGS(os.Environ())
	buildXray.Stdout = os.Stdout
	buildXray.Stderr = os.Stderr
	if err := buildXray.Run(); err != nil {
		fmt.Printf("FAIL A13 cannot build the external Xray binary: %v\n", err)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	externalXrayBin = xray
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// acceptanceItem maps one A-item to the report line the suite prints. The
// lines are printed to stdout so a plain `go test` run shows what passed.
type report struct{ t *testing.T }

func (r report) pass(item, format string, args ...any) {
	fmt.Printf("PASS %-4s %s\n", item, fmt.Sprintf(format, args...))
	r.t.Logf("PASS %s %s", item, fmt.Sprintf(format, args...))
}

func (r report) fail(item, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fmt.Printf("FAIL %-4s %s\n", item, msg)
	r.t.Errorf("%s: %s", item, msg)
}

func (r report) note(item, format string, args ...any) {
	fmt.Printf("NOTE %-4s %s\n", item, fmt.Sprintf(format, args...))
	r.t.Logf("NOTE %s %s", item, fmt.Sprintf(format, args...))
}

func withoutGOFLAGS(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.HasPrefix(entry, "GOFLAGS=") {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "GOFLAGS=")
}
