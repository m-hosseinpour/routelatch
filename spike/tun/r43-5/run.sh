#!/bin/sh
# R43-5: isolated runtime proof for hysteria2/QUIC on UDP/443 (IPv4+IPv6,
# 1452-byte payload) and the VLESS Vision xtls-rprx-vision-udp443 path on
# TCP/443 with a UDP/443 destination.
#
# Everything runs in a disposable user+network namespace. The live RouteLatch
# service, host TUN/DNS/routes/environment and the live data directory are only
# inspected read-only; no public network or provider is used.
set -eu

repo=$(cd "$(dirname "$0")/../../.." && pwd)
H=$repo/spike/tun/r43-5
E=${RL_EVIDENCE_DIR:-$repo/spike/tun/evidence/r43-5-2026-12-07}
tmp_root=${RL_TMP_ROOT:-/tmp/opencode}
mkdir -p "$E"
WORK=$(mktemp -d "$tmp_root/r43-5.XXXXXX")
mkdir -p "$WORK/bin"

cleanup() {
	if [ -n "${WORK:-}" ] && [ -d "$WORK" ]; then
		rm -rf "$WORK"
	fi
}
trap cleanup EXIT INT TERM

go_bin=${RL_GO:-}
if [ -z "$go_bin" ]; then
	if command -v go >/dev/null 2>&1; then
		go_bin=$(command -v go)
	elif [ -x "$HOME/sdk/go1.27.4/bin/go" ]; then
		go_bin=$HOME/sdk/go1.27.4/bin/go
	else
		echo "run.sh: Go 1.27.4 is required (set RL_GO)" >&2
		exit 2
	fi
fi
export PATH=$(dirname "$go_bin"):$PATH
export GOTOOLCHAIN=local

# --- build the product and the Vision fixture from HEAD --------------------
(cd "$repo" && ./scripts/xray-overlay.sh .build/xray-core/overlay.json)
(cd "$repo" && go build -modfile=.build/xray-core/overlay.mod -mod=readonly -trimpath \
	-overlay=.build/xray-core/overlay.json -o "$WORK/bin/routelatch" ./cmd/routelatch)
(cd "$repo" && go build -modfile=.build/xray-core/overlay.mod -mod=readonly -trimpath \
	-overlay=.build/xray-core/overlay.json -o "$WORK/bin/vision-server" ./spike/tun/r43-5/vision-server)

SINGBOX=${RL_SINGBOX_BIN:-$repo/dist/singbox/sing-box-linux-amd64}
if [ ! -x "$SINGBOX" ]; then
	echo "run.sh: pinned sing-box 1.14.4 is required (set RL_SINGBOX_BIN)" >&2
	exit 2
fi
"$SINGBOX" version | grep -q '1.14.4' || {
	echo "run.sh: $SINGBOX is not sing-box 1.14.4" >&2
	exit 2
}
cp "$SINGBOX" "$WORK/bin/sing-box"

# --- disposable loopback PKI ----------------------------------------------
(
	cd "$WORK"
	openssl req -x509 -newkey rsa:2048 -nodes -keyout ca.key -out ca.pem -days 2 \
		-subj "/CN=R43-5 local test CA" -addext "basicConstraints=critical,CA:TRUE" \
		-addext "keyUsage=critical,keyCertSign,cRLSign" >/dev/null 2>&1
	openssl req -newkey rsa:2048 -nodes -keyout srv.key -out srv.csr \
		-subj "/CN=localhost" >/dev/null 2>&1
	cat >ext.cnf <<'EOF'
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=DNS:localhost,IP:127.0.0.1,IP:::1
EOF
	openssl x509 -req -in srv.csr -CA ca.pem -CAkey ca.key -CAcreateserial \
		-out srv.pem -days 2 -extfile ext.cnf >/dev/null 2>&1
	openssl verify -CAfile ca.pem srv.pem >/dev/null
)

sha256sum "$WORK/bin/routelatch" "$WORK/bin/sing-box" "$WORK/bin/vision-server" \
	| sed "s|$WORK/bin/||" >"$E/01-binaries.txt"
{
	echo "git_head=$(git -C "$repo" rev-parse HEAD)"
	echo "go=$("$go_bin" version)"
	echo "overlay_json=$(sha256sum "$repo/.build/xray-core/overlay.json" | cut -d' ' -f1)"
	echo "overlay_mod=$(sha256sum "$repo/.build/xray-core/overlay.mod" | cut -d' ' -f1)"
	echo "singbox=$("$WORK/bin/sing-box" version | head -3 | tr '\n' ' ')"
	echo "product=$("$WORK/bin/routelatch" version | tr '\n' ' ')"
} >>"$E/01-binaries.txt"

# --- read-only host snapshots ---------------------------------------------
snapshot() {
	out=$1
	{
		echo "git_head=$(git -C "$repo" rev-parse HEAD)"
		echo "live_service=$(systemctl --user is-active routelatch 2>/dev/null || true)"
		echo "live_processes=$(pgrep -c -f 'bin/routelatch' 2>/dev/null || true)"
		echo "listeners_sha256=$(ss -ltnup 2>/dev/null | sed 's/  */ /g' | sort | sha256sum | cut -d' ' -f1)"
		echo "listener_count=$(ss -ltnup 2>/dev/null | grep -c . || true)"
		echo "routes4_sha256=$(ip route show table all 2>/dev/null | sha256sum | cut -d' ' -f1)"
		echo "routes6_sha256=$(ip -6 route show table all 2>/dev/null | sha256sum | cut -d' ' -f1)"
		echo "resolv_sha256=$(sha256sum /etc/resolv.conf 2>/dev/null | cut -d' ' -f1)"
		echo "env_sha256=$(env | sort | sha256sum | cut -d' ' -f1)"
		echo "tun_dir_sha256=$(find /run/routelatch-tun -maxdepth 1 -printf '%f %s\n' 2>/dev/null | sort | sha256sum | cut -d' ' -f1)"
		echo "tun_links_sha256=$(ip -d link show type tun 2>/dev/null | sha256sum | cut -d' ' -f1)"
	} >"$out"
}
export RL_PRODUCT_BIN=$WORK/bin/routelatch
export RL_SINGBOX_BIN=$WORK/bin/sing-box
export RL_VISION_SERVER_BIN=$WORK/bin/vision-server

snapshot "$E/09-host-before.txt"

# --- isolated run ----------------------------------------------------------
if ! unshare -rn sh "$H/netns-run.sh" "$WORK" "$E"; then
	echo "run.sh: the isolated run failed; evidence up to the failure is kept" >&2
	unshare_rc=1
else
	unshare_rc=0
fi

snapshot "$E/11-host-after.txt"
if diff -u "$E/09-host-before.txt" "$E/11-host-after.txt" >"$E/12-host-diff.txt"; then
	echo "host functional state unchanged" >>"$E/12-host-diff.txt"
else
	echo "run.sh: host functional state changed (see 12-host-diff.txt)" >&2
	unshare_rc=1
fi

removed_work=$WORK
rm -rf "$WORK"
WORK=""
{
	echo "workdir removed: yes"
	echo "host processes matching workdir: $(ps -ef | grep -F "$removed_work" | grep -vc grep || true)"
	echo "host listeners on 443/8317/8318 (TCP+UDP):"
	ss -ltnup 2>/dev/null | grep -E ':(443|8317|8318) ' || echo "none"
	echo "named network namespaces in ip netns list: $(ip netns list 2>/dev/null | wc -l)"
	echo "limit: anonymous unshare -rn namespaces are not enumerable via ip netns;"
	echo "host-wide listener/route/TUN changes are covered by the 09/11 snapshot diff,"
	echo "not by this port-limited cleanup sweep."
} >"$E/13-cleanup-host.txt"

echo "R43-5 evidence written to $E"
exit "$unshare_rc"
