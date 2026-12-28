package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// helperXrayBin is the real upstream Xray binary built once for tests that
// exercise the external-process engine path. The product no longer runs an
// embedded routing engine, so the tests run the same separate-process shape.
var helperXrayBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("/tmp", "routelatch-engine-xray-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "engine test setup:", err)
		os.Exit(1)
	}
	bin := filepath.Join(dir, "xray")
	build := exec.Command("go", "build", "-o", bin, "github.com/xtls/xray-core/main")
	build.Env = os.Environ()
	out, err := build.CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "engine test setup: cannot build external xray binary: %v\n%s\n", err, out)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	helperXrayBin = bin
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
