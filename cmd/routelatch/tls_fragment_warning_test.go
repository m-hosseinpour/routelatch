package main

import (
	"strings"
	"testing"
)

func TestConfigSetTLSFragmentWarnsBeforeEnabling(t *testing.T) {
	dir := startInProcess(t)

	on := runCLIHuman(t, dir, "config", "set", "privacy.tls_fragment", "on")
	if on.code != 0 {
		t.Fatalf("config set privacy.tls_fragment on exit=%d stdout=%q stderr=%q", on.code, on.stdout, on.stderr)
	}
	for _, want := range []string{
		"Warning:",
		"Cloudflare-fronted",
		"time out",
		"restart the engine",
	} {
		if !strings.Contains(on.stderr, want) {
			t.Errorf("config set privacy.tls_fragment on stderr missing %q:\n%s", want, on.stderr)
		}
	}

	off := runCLIHuman(t, dir, "config", "set", "privacy.tls_fragment", "off")
	if off.code != 0 {
		t.Fatalf("config set privacy.tls_fragment off exit=%d stdout=%q stderr=%q", off.code, off.stdout, off.stderr)
	}
	if strings.Contains(off.stderr, "Warning:") || strings.Contains(off.stderr, "Cloudflare-fronted") {
		t.Fatalf("disabling TLS fragmentation kept the enable warning: %s", off.stderr)
	}
}
