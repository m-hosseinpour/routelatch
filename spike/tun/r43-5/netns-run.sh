#!/bin/sh
# R43-5 isolated runtime fixture. Runs entirely inside a disposable
# user+network namespace; writes only destination-free aggregate evidence.
set -eu

W=$1
E=$2
H=$(cd "$(dirname "$0")" && pwd)
PRODUCT=${RL_PRODUCT_BIN:?}
SINGBOX=${RL_SINGBOX_BIN:?}
VISION=${RL_VISION_SERVER_BIN:?}
CA=$W/ca.pem
CERT=$W/srv.pem
KEY=$W/srv.key
PASSWORD=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24)
UUID=$(cat /proc/sys/kernel/random/uuid)
PIN=$(openssl x509 -in "$CERT" -outform der | sha256sum | cut -d' ' -f1)

export HOME=$W/home XDG_CONFIG_HOME=$W/xdg-config XDG_STATE_HOME=$W/xdg-state
export XDG_RUNTIME_DIR=$W/xdg-run TMPDIR=$W/tmp PATH=/usr/bin:/bin LANG=C
export SSL_CERT_FILE=$CA
mkdir -p "$HOME" "$XDG_CONFIG_HOME" "$XDG_STATE_HOME" "$XDG_RUNTIME_DIR" "$TMPDIR"

pids=""
track() { pids="$pids $1"; }
stop_pid() {
	kill -TERM "$1" 2>/dev/null || true
	i=0
	while kill -0 "$1" 2>/dev/null && [ "$i" -lt 50 ]; do
		sleep 0.1
		i=$((i + 1))
	done
	kill -KILL "$1" 2>/dev/null || true
	wait "$1" 2>/dev/null || true
}
cleanup() {
	for p in $pids; do stop_pid "$p"; done
	for p in $(pgrep -f "$W/data" 2>/dev/null || true); do kill -KILL "$p" 2>/dev/null || true; done
}
trap cleanup EXIT

rl() {
	dir=$1
	shift
	"$PRODUCT" --data-dir "$dir" --json "$@"
}
wait_ready() {
	i=0
	while [ "$i" -lt 120 ]; do
		if rl "$1" status >/dev/null 2>&1; then return 0; fi
		sleep 0.1
		i=$((i + 1))
	done
	echo "product did not become ready" >&2
	return 1
}
sanitize() {
	sed -e 's/127\.0\.0\.1/loopback-v4/g' \
		-e 's/::1/loopback-v6/g' \
		-e 's/203\.0\.113\.10/TEST-NET-v4/g' \
		-e 's/2001:db8::10/TEST-NET-v6/g' \
		-e 's/\[loopback-v6\]/loopback-v6/g'
}

# --- namespace setup -------------------------------------------------------
ip link set lo up
ip link add dummy0 type dummy
ip addr add 192.0.2.1/24 dev dummy0
ip link set dummy0 up
ip route add default dev dummy0
ip -6 route add default dev dummy0
ip addr add 203.0.113.10/32 dev lo
ip -6 addr add 2001:db8::10/128 dev lo
cap=$(awk '/^CapEff:/ {print $2}' /proc/self/status)
bindcap=no
[ $((0x$cap & 0x400)) -ne 0 ] && bindcap=yes
admincap=no
[ $((0x$cap & 0x1000)) -ne 0 ] && admincap=yes
{
	echo "namespace: unshare -rn (user+network), netns uid=$(id -u)"
	echo "cap_net_bind_service=$bindcap cap_net_admin=$admincap"
	echo "net.ipv4.ip_unprivileged_port_start=$(cat /proc/sys/net/ipv4/ip_unprivileged_port_start)"
	echo "loopback: up; disposable dummy0 carries a default route; no external route"
	echo "fixture families: loopback v4/v6 and TEST-NET v4/v6 only"
	echo "kernel: $(uname -srm)"
} >"$E/00-environment.txt"

python3 "$H/echo.py" 203.0.113.10 9999 hy-v4 >"$W/echo-v4.log" 2>&1 &
track $!
python3 "$H/echo.py" 2001:db8::10 9999 hy-v6 >"$W/echo-v6.log" 2>&1 &
track $!

write_hy_server() {
	python3 - "$1" "$2" "$PASSWORD" "$CERT" "$KEY" <<'PY'
import json, sys
path, listen, password, cert, key = sys.argv[1:6]
cfg = {
    "log": {"level": "error"},
    "inbounds": [{
        "type": "hysteria2", "tag": "hy-in", "listen": listen, "listen_port": 443,
        "users": [{"password": password}],
        "tls": {"enabled": True, "certificate_path": cert, "key_path": key},
    }],
    "outbounds": [{"type": "direct", "tag": "direct"}],
    "route": {"final": "direct"},
}
with open(path, "w") as f:
    json.dump(cfg, f)
PY
}
write_hy_server "$W/hy-v4.json" 127.0.0.1
write_hy_server "$W/hy-v6.json" ::1
"$SINGBOX" run -c "$W/hy-v4.json" >"$W/hy-v4.log" 2>&1 &
HY4=$!
track $HY4
"$SINGBOX" run -c "$W/hy-v6.json" >"$W/hy-v6.log" 2>&1 &
HY6=$!
track $HY6
sleep 0.8
kill -0 $HY4 && kill -0 $HY6
{
	echo "UDP/443 sockets after hysteria2 server start (inside netns):"
	ss -lunp | grep ':443 ' | sanitize
} >"$E/07-binds.txt"

# The QUIC handshake is established when the sidecar starts, so observe UDP/443
# before the product process starts; per-scenario observers cover the probe.
python3 "$H/observe.py" "$W/observe-hy.json" 15 &
SNHY=$!
track $SNHY

# --- product (hysteria2 sidecar) ------------------------------------------
D=$W/data-hy
mkdir -p "$D"
chmod 700 "$D"
ROUTELATCH_SINGBOX_EXEC=$SINGBOX "$PRODUCT" --data-dir "$D" run --headless >"$W/product-hy.log" 2>&1 &
PH=$!
track $PH
wait_ready "$D"
python3 - "$W/hy-v4-import.json" 127.0.0.1 "$PASSWORD" <<'PY'
import json, sys
path, server, password = sys.argv[1:4]
json.dump({"type": "hysteria2", "tag": "r43-5-hy-v4", "server": server,
           "server_port": 443, "password": password,
           "tls": {"enabled": True, "server_name": "localhost", "insecure": False}},
          open(path, "w"))
PY
python3 - "$W/hy-v6-import.json" ::1 "$PASSWORD" <<'PY'
import json, sys
path, server, password = sys.argv[1:4]
json.dump({"type": "hysteria2", "tag": "r43-5-hy-v6", "server": server,
           "server_port": 443, "password": password,
           "tls": {"enabled": True, "server_name": "localhost", "insecure": False}},
          open(path, "w"))
PY
rl "$D" import file "$W/hy-v4-import.json" >"$W/import-v4.json"
rl "$D" import file "$W/hy-v6-import.json" >"$W/import-v6.json"
rl "$D" pool list >"$W/pool-hy.json"
rl "$D" mode all-proxy >/dev/null
id_of() {
	python3 - "$1" "$2" <<'PY'
import json, sys
rows = json.load(open(sys.argv[1]))["data"]["records"]
print([r["id"] for r in rows if r["display_name"] == sys.argv[2]][0])
PY
}
V4=$(id_of "$W/pool-hy.json" r43-5-hy-v4)
V6=$(id_of "$W/pool-hy.json" r43-5-hy-v6)

# IPv4 hysteria2 path with UDP/443 observation.
rl "$D" pool select "$V4" >/dev/null
python3 "$H/observe.py" "$W/observe-v4.json" 3 &
TP4=$!
track $TP4
sleep 0.3
python3 "$H/probe.py" 127.0.0.1:8318 203.0.113.10 9999 1452 10 >"$W/probe-v4.json" || true
wait $TP4 2>/dev/null || true
rl "$D" status >"$W/status-v4.json"
rl "$D" pool list >"$W/pool-v4.json"
python3 "$H/collect.py" --out "$E/02-hysteria2-ipv4.json" --scenario hysteria2-ipv4 \
	--probe "$W/probe-v4.json" --pcap "$W/observe-v4.json" --echo "$W/echo-v4.log" \
	--product "$W/status-v4.json" --pool "$W/pool-v4.json" \
	--note "Product SOCKS5 UDP -> sidecar mixed inbound -> hysteria2/QUIC -> local hysteria2 server on UDP/443 -> TEST-NET v4 echo."

# Server-down control: on-block must not fall back to a direct datagram.
stop_pid "$HY4"
sleep 1
python3 "$H/probe.py" 127.0.0.1:8318 203.0.113.10 9999 1452 6 >"$W/probe-v4-down.json" || true
python3 "$H/collect.py" --out "$E/04-hysteria2-server-down.json" --scenario hysteria2-v4-server-down \
	--probe "$W/probe-v4-down.json" --echo "$W/echo-v4.log" \
	--note "Same pinned hysteria2 exit after its UDP/443 server was stopped; no direct fallback echo is expected."

# IPv6 hysteria2 path.
rl "$D" pool select "$V6" >/dev/null
python3 "$H/observe.py" "$W/observe-v6.json" 3 &
TP6=$!
track $TP6
sleep 0.3
python3 "$H/probe.py" 127.0.0.1:8318 2001:db8::10 9999 1452 10 >"$W/probe-v6.json" || true
wait $TP6 2>/dev/null || true
rl "$D" status >"$W/status-v6.json"
rl "$D" pool list >"$W/pool-v6.json"
python3 "$H/collect.py" --out "$E/03-hysteria2-ipv6.json" --scenario hysteria2-ipv6 \
	--probe "$W/probe-v6.json" --pcap "$W/observe-v6.json" --echo "$W/echo-v6.log" \
	--product "$W/status-v6.json" --pool "$W/pool-v6.json" \
	--note "Product SOCKS5 UDP -> sidecar mixed inbound -> hysteria2/QUIC -> local hysteria2 server on UDP/443 -> TEST-NET v6 echo."

stop_pid "$SNHY"
python3 "$H/collect.py" --out "$E/08-hysteria2-quic-observer.json" --scenario hysteria2-quic-handshake \
	--sniff "$W/observe-hy.json" \
	--note "AF_PACKET observation of loopback UDP/443 started before the sidecar: QUIC long-header/Initial counts and versions by family, aggregate only."

stop_pid "$PH"
stop_pid "$HY6"

# --- Vision xtls-rprx-vision-udp443 path -----------------------------------
python3 "$H/echo.py" 203.0.113.10 443 vision >"$W/echo-vision.log" 2>&1 &
track $!
"$VISION" -listen 127.0.0.1 -port 443 -uuid "$UUID" -cert "$CERT" -key "$KEY" -sni localhost >"$W/vision.log" 2>&1 &
VS=$!
track $VS
i=0
while ! grep -q READY "$W/vision.log" 2>/dev/null; do
	i=$((i + 1))
	[ "$i" -lt 100 ] || { echo "vision fixture did not become ready" >&2; exit 1; }
	kill -0 $VS
	sleep 0.1
done
{
	echo "TCP/443 socket after Vision fixture start (inside netns):"
	ss -ltnp | grep ':443 ' | sanitize
} >>"$E/07-binds.txt"

D2=$W/data-vision
mkdir -p "$D2"
chmod 700 "$D2"
env -u ROUTELATCH_SINGBOX_EXEC "$PRODUCT" --data-dir "$D2" run --headless >"$W/product-vision.log" 2>&1 &
PV=$!
track $PV
wait_ready "$D2"
cat >"$W/vision-udp443.link" <<EOF
vless://$UUID@127.0.0.1:443?encryption=none&flow=xtls-rprx-vision-udp443&security=tls&sni=localhost&type=tcp&pinSHA256=$PIN#r43-5-vision-udp443
EOF
cat >"$W/vision-plain.link" <<EOF
vless://$UUID@127.0.0.1:443?encryption=none&flow=xtls-rprx-vision&security=tls&sni=localhost&type=tcp&pinSHA256=$PIN#r43-5-vision-plain
EOF
rl "$D2" import file "$W/vision-udp443.link" >"$W/import-vu.json"
rl "$D2" import file "$W/vision-plain.link" >"$W/import-vp.json"
rl "$D2" pool list >"$W/pool-vision.json"
rl "$D2" mode all-proxy >/dev/null
VU=$(id_of "$W/pool-vision.json" r43-5-vision-udp443)
rl "$D2" pool select "$VU" >/dev/null
python3 "$H/observe.py" "$W/observe-vision.json" 4 &
TP=$!
track $TP
sleep 0.3
python3 "$H/probe.py" 127.0.0.1:8318 203.0.113.10 443 1452 10 >"$W/probe-vision.json" || true
wait $TP 2>/dev/null || true
rl "$D2" status >"$W/status-vision.json"
rl "$D2" pool list >"$W/pool-vision-after.json"
python3 "$H/collect.py" --out "$E/05-vision-udp443.json" --scenario vision-udp443-tcp443 \
	--probe "$W/probe-vision.json" --pcap "$W/observe-vision.json" --echo "$W/echo-vision.log" \
	--product "$W/status-vision.json" --pool "$W/pool-vision-after.json" \
	--note "Product SOCKS5 UDP to destination UDP/443 -> VLESS xtls-rprx-vision-udp443 over TCP/443 -> local Xray Vision server -> UDP/443 echo; loopback only."

# Server-down control for the Vision path.
stop_pid "$VS"
sleep 1
python3 "$H/probe.py" 127.0.0.1:8318 203.0.113.10 443 1452 6 >"$W/probe-vision-down.json" || true
python3 "$H/collect.py" --out "$E/06-vision-server-down.json" --scenario vision-server-down \
	--probe "$W/probe-vision-down.json" --echo "$W/echo-vision.log" \
	--note "Same pinned Vision exit after the TCP/443 fixture was stopped; no direct fallback echo is expected."
stop_pid "$PV"

# Stop every tracked fixture before claiming the namespace is clean.
for p in $pids; do stop_pid "$p"; done
for p in $(pgrep -f "$W/data" 2>/dev/null || true); do kill -KILL "$p" 2>/dev/null || true; done
sleep 0.3

{
	echo "UDP listener sweep in the namespace (ss -lunp, ports 443/8317/8318; TCP not swept):"
	if ss -lunp | grep -qE ':(443|8317|8318) '; then
		ss -lunp | grep -E ':(443|8317|8318) ' | sanitize
	else
		echo "none"
	fi
	echo "Processes matching the work directory in the namespace:"
	if pgrep -f "$W/data" >/dev/null 2>&1; then
		pgrep -af "$W/data" | sanitize
	else
		echo "none"
	fi
	echo "Limit: anonymous unshare -rn namespaces are not listed by ip netns;"
	echo "this file records only the UDP listener/process sweep above, not a"
	echo "namespace-existence proof."
} >"$E/10-cleanup.txt"

echo "R43-5 inner run complete"
