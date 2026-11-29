package tun

import coretun "github.com/xtls/xray-core/proxy/tun"

// The TUN core is the pinned Xray module plus the files in
// patches/xray-core/<version>/, applied with a Go overlay. Building without the
// overlay would silently lose the UDP flow flush, the TUN-side caps and the UDP
// sniff skip, so this reference deliberately fails to compile in that case.
// The identifier spells the fix: run scripts/xray-overlay.sh, then pass its
// generated -modfile and -overlay to go build, go test and go vet
// (scripts/build.sh and CI do this already).
var _ = coretun.OverlayRequiredRunScriptsXrayOverlaySh
