#!/usr/bin/env bash
# R16-I-2 DNS research harness (disposable containers only).
#
# It investigates the DNS-through-pool product path with local fixtures:
#   * DoH and DoT through a local SOCKS5 exit, IPv4/IPv6, A/AAAA/TXT, UDP/TCP
#   * TUN DNS/53 -> freedom redirect outbound -> loopback forwarder
#   * fail-closed on dead exit/forwarder, wrong certificate SAN, malformed or
#     mismatched responses, HTTP redirect/status/media-type errors
#   * response validation, ID rewrite/demux, EDNS truncation and TCP fallback
#   * proxy-environment isolation and exit-side hostname bootstrap
#   * coverage boundaries: connected-subnet resolver and systemd-resolved-style
#     interface pinning bypass TUN capture
#
# No host DNS/firewall/route/interface/service is changed. No public resolver,
# public exit, private subscription or credential is used. The Docker bridge is
# --internal (no external gateway); container /etc/resolv.conf points at
# loopback with no listener so pre-TUN system lookups cannot leave the container.
# Containers, the network and the temporary workdir are removed on exit.
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
R="$REPO/spike/tun/r16i2"
DATE="$(date -u +%Y-%m-%d)"
RUN_ID="${RL_R16I2_RUN_ID:-$(date -u +%Y%m%d%H%M%S)-$$}"
A="rl-r16i2-${RUN_ID}-a"
B="rl-r16i2-${RUN_ID}-b"
NET="rl-r16i2-${RUN_ID}-net"
WORK="${RL_R16I2_WORK:-/tmp/opencode/rl-r16i2-${RUN_ID}}"
EVID="${RL_R16I2_EVID:-$REPO/spike/tun/evidence/r16i2-${DATE}}"
IMG="rl-tun-spike:base"
KEEP="${RL_R16I2_KEEP:-0}"
GO="${GO:-$REPO/.toolchain/go/bin/go}"
# A live host TUN is unrelated to this harness (all TUN/network state lives in
# the disposable container namespaces). Record its presence for the cleanup
# evidence but never touch it.
HOST_TUN_PREEXISTING=0
ip link show rl-tun0 >/dev/null 2>&1 && HOST_TUN_PREEXISTING=1

export DOCKER_CONFIG="${DOCKER_CONFIG:-$WORK/dockerconfig}"
mkdir -p "$DOCKER_CONFIG" "$WORK"
if [ -d "$EVID" ] && [ -n "$(ls -A "$EVID" 2>/dev/null)" ] && [ "${RL_R16I2_OVERWRITE:-0}" != "1" ]; then
  echo "evidence directory not empty: $EVID (set a new path or RL_R16I2_OVERWRITE=1)" >&2
  exit 1
fi
rm -rf "$EVID"; mkdir -p "$EVID"

log() { printf '\n===== %s =====\n' "$*" | tee -a "$EVID/run.log" >&2; }
cap_file() { local f=$1; shift; { printf '\n$ %s\n' "$*"; "$@" 2>&1 || true; } >>"$EVID/$f"; }
cap_sh_a() { local f=$1 c=$2; { printf '\n$ docker exec %s sh -c %q\n' "$A" "$c"; docker exec "$A" sh -c "$c" 2>&1 || true; } >>"$EVID/$f"; }
cap_sh_b() { local f=$1 c=$2; { printf '\n$ docker exec %s sh -c %q\n' "$B" "$c"; docker exec "$B" sh -c "$c" 2>&1 || true; } >>"$EVID/$f"; }

cleanup() {
  rc=$?
  set +e
  log "cleanup (exit $rc)"
  if [ "$KEEP" = "1" ]; then
    printf 'RL_R16I2_KEEP=1: %s %s %s kept\n' "$A" "$B" "$NET" >&2
  else
    # Root inside each container owns the bind-mounted logs; remove them while
    # the containers still exist so the temporary workdir can be deleted.
    docker exec "$A" sh -c 'rm -rf /work/* /work/.[!.]* 2>/dev/null || true' >/dev/null 2>&1
    docker exec "$B" sh -c 'rm -rf /work/* /work/.[!.]* 2>/dev/null || true' >/dev/null 2>&1
    docker rm -f "$A" "$B" >/dev/null 2>&1
    docker network rm "$NET" >/dev/null 2>&1
    rm -rf "$WORK"
  fi
  {
    echo "host rl-tun0 preexisting: $HOST_TUN_PREEXISTING"
    echo "host rl-tun0 after: $(ip link show rl-tun0 2>&1 || true)"
    echo "host rl-tun0 route count: $(ip route 2>/dev/null | grep -c 'rl-tun0' || true)"
    echo "host containers: $(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c '^rl-r16i2-' || true)"
    echo "host networks: $(docker network ls --format '{{.Name}}' 2>/dev/null | grep -c '^rl-r16i2-' || true)"
    echo "host rl-r16i2 leftover workdirs: $(find "$(dirname "$WORK")" -maxdepth 1 -type d -name 'rl-r16i2-*' 2>/dev/null | wc -l)"
    echo "repo changed paths: $(git -C "$REPO" status --porcelain=v1 | wc -l)"
  } >"$EVID/99-final-cleanup.txt" 2>&1
  if [ -d "$EVID" ]; then
    find "$EVID" -maxdepth 1 -type f -print0 2>/dev/null |
      xargs -0 -r sed -i "s#$REPO#<repo>#g; s#$WORK#<work>#g; s#/tmp/opencode#<tmp>#g; s#$HOME#<home>#g; s#$RUN_ID#<run>#g"
  fi
  exit $rc
}
trap cleanup EXIT

log "preflight"
docker image inspect "$IMG" >/dev/null 2>&1 || {
  echo "required local image $IMG is missing; build it separately (no host-network build in this harness)" >&2
  exit 1
}
[ -x "$GO" ] || { echo "Go toolchain not found at $GO" >&2; exit 1; }

# ---------------------------------------------------------------- build fixtures
log "building fixtures"
(
  cd "$REPO"
  "$GO" build -o "$WORK/fixture" ./spike/tun/r16i2/fixture
  "$GO" build -o "$WORK/forwarder" ./spike/tun/r16i2/forwarder
) >>"$EVID/run.log" 2>&1
cp "$R/probe.py" "$WORK/probe.py"
cp "$REPO/spike/tun/r16i/socks_peek.py" "$WORK/socks_peek.py"
chmod +x "$WORK/probe.py" "$WORK/socks_peek.py" "$WORK/fixture" "$WORK/forwarder"

# Always build the pinned module dependency from the project go.mod (no
# prebuilt/env binary); record its build provenance and digest in evidence.
(
  cd "$REPO"
  GOFLAGS= "$GO" build -mod=readonly -trimpath -buildvcs=false -o "$WORK/xray" github.com/xtls/xray-core/main
) >>"$EVID/run.log" 2>&1
chmod +x "$WORK/xray"
{
  echo "xray module: github.com/xtls/xray-core $(cd "$REPO" && GOFLAGS= "$GO" list -m -f '{{.Version}}' github.com/xtls/xray-core)"
  echo "xray binary sha256: $(sha256sum "$WORK/xray" | awk '{print $1}')"
  echo "local image: $IMG $(docker image inspect --format '{{.Id}}' "$IMG")"
  "$WORK/xray" version 2>&1 || true
  "$GO" version -m "$WORK/xray" 2>&1 | grep -E '^\t(path|mod)\t' || true
} >"$EVID/00-versions.txt"

# ---------------------------------------------------------------- certificates
cat >"$WORK/server.ext" <<'EOF'
basicConstraints=CA:FALSE
keyUsage=digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=DNS:r16i-doh.test,IP:172.31.77.20,IP:fd00:77::20
EOF
cat >"$WORK/wrong.ext" <<'EOF'
basicConstraints=CA:FALSE
keyUsage=digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=IP:203.0.113.99
EOF
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -keyout "$WORK/ca.key" -out "$WORK/ca.pem" \
  -subj '/CN=r16i2-test-ca' -addext 'basicConstraints=critical,CA:TRUE' >>"$EVID/run.log" 2>&1
openssl req -newkey rsa:2048 -nodes -keyout "$WORK/server.key" -out "$WORK/server.csr" \
  -subj '/CN=r16i-doh.test' >>"$EVID/run.log" 2>&1
openssl x509 -req -in "$WORK/server.csr" -CA "$WORK/ca.pem" -CAkey "$WORK/ca.key" -CAcreateserial \
  -days 2 -out "$WORK/server.pem" -extfile "$WORK/server.ext" >>"$EVID/run.log" 2>&1
openssl req -newkey rsa:2048 -nodes -keyout "$WORK/wrong.key" -out "$WORK/wrong.csr" \
  -subj '/CN=r16i-wrong.test' >>"$EVID/run.log" 2>&1
openssl x509 -req -in "$WORK/wrong.csr" -CA "$WORK/ca.pem" -CAkey "$WORK/ca.key" -CAcreateserial \
  -days 2 -out "$WORK/wrong.pem" -extfile "$WORK/wrong.ext" >>"$EVID/run.log" 2>&1

cat >"$WORK/decoy_proxy.py" <<'PY'
#!/usr/bin/env python3
import socket, sys
log = sys.argv[2]
srv = socket.socket()
srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.bind((sys.argv[1], 19090))
srv.listen(16)
with open(log, "a") as f:
    f.write("decoy_listening\n")
while True:
    c, addr = srv.accept()
    try:
        data = c.recv(1024)
        with open(log, "a") as f:
            f.write("decoy_hit " + repr(data[:120]) + "\n")
        c.sendall(b"HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
    except OSError:
        pass
    finally:
        c.close()
PY
chmod +x "$WORK/decoy_proxy.py"

# ---------------------------------------------------------------- containers
log "creating containers/network"
docker network create --driver bridge --internal --ipv6 \
  --subnet 172.31.77.0/24 --subnet fd00:77::/64 "$NET" >>"$EVID/run.log" 2>&1
docker run -d --name "$A" --hostname "$A" --privileged --cgroupns=private \
  --network "$NET" --ip 172.31.77.10 --ip6 fd00:77::10 \
  -v "$WORK:/work" "$IMG" sleep infinity >>"$EVID/run.log" 2>&1
docker run -d --name "$B" --hostname "$B" --cap-add=NET_ADMIN \
  --network "$NET" --ip 172.31.77.20 --ip6 fd00:77::20 \
  -v "$WORK:/work" "$IMG" sleep infinity >>"$EVID/run.log" 2>&1
sleep 1
# Replace Docker's embedded DNS config in both containers. There is no listener
# on 127.0.0.1:53, so pre-TUN system lookups fail locally and cannot reach host DNS.
docker exec "$A" sh -c 'printf "nameserver 127.0.0.1\noptions timeout:1 attempts:1\n" > /etc/resolv.conf'
docker exec "$B" sh -c 'printf "nameserver 127.0.0.1\noptions timeout:1 attempts:1\n" > /etc/resolv.conf'
cap_file "01-setup.txt" docker network inspect --format '{{.Name}} internal={{.Internal}} subnets={{range .IPAM.Config}}{{.Subnet}} {{end}}' "$NET"

# ---------------------------------------------------------------- peer fixtures
log "starting peer fixtures"
cap_sh_b "01-setup.txt" '
set -e
ip addr add 203.0.113.53/32 dev eth0 2>/dev/null || true
ip -6 addr add 2001:db8::53/128 dev eth0 2>/dev/null || true
echo "172.31.77.20 r16i-doh.test" >> /etc/hosts
mkdir -p /work/logs
nohup python3 /work/socks_peek.py --listen 0.0.0.0 --port 1080 --log /work/logs/socks.log >/work/logs/socks.out 2>&1 &
nohup /work/fixture doh -addr :8443 -cert /work/server.pem -key /work/server.key -log /work/logs/doh.log >/work/logs/doh.out 2>&1 &
nohup /work/fixture doh -addr :8444 -cert /work/wrong.pem -key /work/wrong.key -log /work/logs/doh-wrong.log >/work/logs/doh-wrong.out 2>&1 &
nohup /work/fixture doh-goaway -addr :8445 -cert /work/server.pem -key /work/server.key -log /work/logs/doh-goaway.log >/work/logs/doh-goaway.out 2>&1 &
nohup /work/fixture dot -addr :853 -cert /work/server.pem -key /work/server.key -log /work/logs/dot.log >/work/logs/dot.out 2>&1 &
nohup dnsmasq --no-daemon --no-resolv --no-hosts --bind-interfaces \
  --listen-address=203.0.113.53 --listen-address=2001:db8::53 --listen-address=172.31.77.20 \
  --address=/canary-r16i.invalid/203.0.113.201 \
  --address=/canary-r16i.invalid/2001:db8::201 \
  --log-queries --log-facility=/work/logs/direct-dns.log >/work/logs/dnsmasq.out 2>&1 &
sleep 1
ss -lnt | grep -E ":(1080|8443|8444|8445|853) " || true
ss -lun | grep -E ":(53) " || true
echo "resolv.conf:"; cat /etc/resolv.conf
echo "ip route:"; ip route
echo "ip -6 route:"; ip -6 route
'
docker exec -d "$B" python3 /work/decoy_proxy.py 127.0.0.1 /work/logs/decoy-b.log
sleep 0.3
cap_sh_b "01-setup.txt" 'ss -lnt | grep ":19090 " || echo decoy-b-listener-missing; cat /work/logs/decoy-b.log 2>/dev/null || true'

# ---------------------------------------------------------------- client setup
log "configuring client container"
cap_sh_a "02-client-setup.txt" '
set -e
mkdir -p /work/a-logs /work/probe-out
ip route replace default via 172.31.77.20 dev eth0
ip -6 route replace default via fd00:77::20 dev eth0
cp /work/ca.pem /usr/local/share/ca-certificates/r16i2.crt
update-ca-certificates >/dev/null 2>&1 || true
echo "resolv.conf:"; cat /etc/resolv.conf
sha256sum /etc/resolv.conf
echo "ip route:"; ip route
echo "ip -6 route:"; ip -6 route
'
docker exec -d "$A" python3 /work/decoy_proxy.py 127.0.0.1 /work/a-logs/decoy.log
sleep 0.3
RESOLV_BASE=$(docker exec "$A" sha256sum /etc/resolv.conf | awk '{print $1}')
cap_sh_a "02-client-setup.txt" 'ss -lnt | grep ":19090 " || echo decoy-listener-missing; cat /work/a-logs/decoy.log 2>/dev/null || true'

# helper: write a TUN config (direct or pool DNS via a freedom redirect outbound)
write_tun_config() {
  local path=$1 mode=$2 fwd=$3
  python3 - "$path" "$mode" "$fwd" <<'PY'
import json, sys
path, mode, fwd = sys.argv[1], sys.argv[2], sys.argv[3]
doc = {
  "log": {"logLevel": "none", "access": "none", "error": "none"},
  "inbounds": [{
    "tag": "rl-tun-in", "protocol": "tun",
    "settings": {
      "name": "rl-tun0", "mtu": 1500,
      "gateway": ["198.18.0.1/15", "fc00::1/64"],
      "autoSystemRoutingTable": ["0.0.0.0/1", "128.0.0.0/1", "::/1", "8000::/1"],
      "autoOutboundsInterface": "auto",
      "autoSystemDnsToGateway": False
    },
    "sniffing": {"enabled": True, "destOverride": ["http", "tls"], "routeOnly": False}
  }],
  "outbounds": [
    {"tag": "rl-block", "protocol": "blackhole"},
    {"tag": "rl-dns-direct", "protocol": "freedom"},
    {"tag": "rl-dns-pool", "protocol": "freedom", "settings": {"redirect": fwd if fwd else "127.0.0.1:9"}},
    {"tag": "rl-exit", "protocol": "socks", "settings": {"servers": [{"address": "172.31.77.20", "port": 1080}]}}
  ],
  "routing": {"domainStrategy": "AsIs", "rules": [
    {"type": "field", "network": "tcp,udp", "port": "53", "outboundTag": ("rl-dns-pool" if mode == "pool" else "rl-dns-direct")},
    {"type": "field", "inboundTag": ["rl-tun-in"], "network": "tcp", "outboundTag": "rl-exit"},
    {"type": "field", "network": "udp", "outboundTag": "rl-block"},
    {"type": "field", "network": "tcp,udp", "outboundTag": "rl-block"}
  ]}
}
with open(path, "w") as f:
    json.dump(doc, f, indent=2)
PY
}

start_xray() {
  local cfg=$1
  docker exec "$A" sh -c "pkill -x xray 2>/dev/null || true; sleep 0.3; mkdir -p /work/a-logs; nohup /work/xray run -c '$cfg' >/work/a-logs/xray.log 2>&1 &"
  for _ in $(seq 1 80); do
    if docker exec "$A" sh -c 'ip link show rl-tun0 >/dev/null 2>&1 && ip route | grep -q "0.0.0.0/1"'; then
      return 0
    fi
    sleep 0.1
  done
  echo "xray TUN did not become ready" >&2
  docker exec "$A" sh -c 'tail -20 /work/a-logs/xray.log' >&2 || true
  return 1
}

stop_xray() {
  docker exec "$A" sh -c "pkill -x xray 2>/dev/null || true; sleep 0.4; ip link del rl-tun0 2>/dev/null || true"
}

start_forwarder() {
  local tag=$1; shift
  local extra="$*"
  docker exec "$A" sh -c "pkill -x forwarder 2>/dev/null || true; rm -f /work/fwd.addr; nohup /work/forwarder $extra -listen 127.0.0.1:0 -listen-file /work/fwd.addr >/work/a-logs/fwd-${tag}.out 2>&1 &"
  for _ in $(seq 1 50); do
    if docker exec "$A" test -s /work/fwd.addr; then
      docker exec "$A" cat /work/fwd.addr | tr -d '\n'
      return 0
    fi
    sleep 0.1
  done
  echo "forwarder did not start" >&2
  docker exec "$A" sh -c "cat /work/a-logs/fwd-${tag}.out" >&2 || true
  return 1
}

stop_forwarder() {
  docker exec "$A" sh -c "pkill -x forwarder 2>/dev/null || true; sleep 0.2"
}

probe() {
  docker exec "$A" python3 /work/probe.py "$@" 2>&1 || true
}

# ---------------------------------------------------------------- scenario 1: direct control
log "scenario 1: phase-one direct DNS control"
write_tun_config "$WORK/xray-direct.json" direct ""
start_xray "/work/xray-direct.json"
{
  echo "=== direct UDP A v4 resolver ==="
  probe --server 203.0.113.53 --name direct.canary-r16i.invalid --qtype A --timeout 3
  echo "=== direct TCP A v4 resolver ==="
  probe --server 203.0.113.53 --name direct-tcp.canary-r16i.invalid --qtype A --tcp --timeout 3
  echo "=== direct UDP AAAA v6 resolver ==="
  probe --server 2001:db8::53 --name direct-v6.canary-r16i.invalid --qtype AAAA --timeout 3
} >"$EVID/02-direct-control.txt" 2>&1
cap_sh_b "02-direct-control.txt" 'tail -40 /work/logs/direct-dns.log; echo ---doh---; cat /work/logs/doh.log 2>/dev/null || true'
cap_sh_a "02-direct-control.txt" 'ss -lunp | grep forwarder || echo no-forwarder-listener; sha256sum /etc/resolv.conf'
cap_sh_a "02-direct-control.txt" 'timeout 3 getent hosts direct.canary-r16i.invalid || echo system-dns-unavailable'
stop_xray

# ---------------------------------------------------------------- scenario 2: DoH via pool
log "scenario 2: DoH through exit, IPv4 resolver"
FWD_ADDR=$(start_forwarder doh-v4 -mode doh -url 'https://172.31.77.20:8443/dns-query' -socks 172.31.77.20:1080 -timeout 2s -log /work/a-logs/fwd.log)
write_tun_config "$WORK/xray-pool-v4.json" pool "$FWD_ADDR"
start_xray "/work/xray-pool-v4.json"
{
  echo "=== doh UDP A ==="
  probe --server 203.0.113.53 --name doh4.canary-r16i.invalid --qtype A --timeout 3
  echo "=== doh UDP AAAA ==="
  probe --server 203.0.113.53 --name doh4-v6ans.canary-r16i.invalid --qtype AAAA --timeout 3
  echo "=== doh TCP A ==="
  probe --server 203.0.113.53 --name doh4-tcp.canary-r16i.invalid --qtype A --tcp --timeout 3
  echo "=== doh UDP via IPv6 DNS destination ==="
  probe --server 2001:db8::53 --name doh4-v6dest.canary-r16i.invalid --qtype A --timeout 3
  echo "=== doh TCP via IPv6 DNS destination ==="
  probe --server 2001:db8::53 --name doh4-v6dest-tcp.canary-r16i.invalid --qtype A --tcp --timeout 3
} >"$EVID/03-doh-pool.txt" 2>&1
cap_sh_b "03-doh-pool.txt" 'tail -20 /work/logs/doh.log; echo ---socks---; tail -20 /work/logs/socks.log; echo ---direct---; grep -c "doh4" /work/logs/direct-dns.log 2>/dev/null || true; tail -10 /work/logs/direct-dns.log'
cap_sh_a "03-doh-pool.txt" 'cat /work/a-logs/fwd.log; echo ---xray-log-bytes---; wc -c /work/a-logs/xray.log; sha256sum /etc/resolv.conf'

# ---------------------------------------------------------------- scenario 2b: IPv6 resolver upstream
log "scenario 2b: DoH IPv6 resolver upstream"
stop_forwarder
FWD_ADDR=$(start_forwarder doh-v6 -mode doh -url 'https://[fd00:77::20]:8443/dns-query' -socks 172.31.77.20:1080 -timeout 2s -log /work/a-logs/fwd.log)
write_tun_config "$WORK/xray-pool-v6.json" pool "$FWD_ADDR"
start_xray "/work/xray-pool-v6.json"
{
  echo "=== doh6 UDP A ==="
  probe --server 203.0.113.53 --name doh6.canary-r16i.invalid --qtype A --timeout 3
  echo "=== doh6 UDP AAAA ==="
  probe --server 2001:db8::53 --name doh6-v6.canary-r16i.invalid --qtype AAAA --timeout 3
} >"$EVID/04-doh-ipv6-upstream.txt" 2>&1
cap_sh_b "04-doh-ipv6-upstream.txt" 'tail -10 /work/logs/doh.log; echo ---socks---; tail -10 /work/logs/socks.log; echo "direct_hits=$(grep -c "doh6" /work/logs/direct-dns.log 2>/dev/null || true)"'

# ---------------------------------------------------------------- scenario 2c: hostname bootstrap via exit
log "scenario 2c: DoH resolver hostname resolved at exit"
stop_xray
stop_forwarder
{
  echo "=== before TUN: local hostname lookup (expect failure) ==="
  timeout 2 docker exec "$A" getent hosts r16i-doh.test || echo "local bootstrap hostname unresolved"
  docker exec "$A" cat /etc/hosts
} >"$EVID/05-hostname-bootstrap.txt" 2>&1
FWD_ADDR=$(start_forwarder doh-host -mode doh -url 'https://r16i-doh.test:8443/dns-query' -socks 172.31.77.20:1080 -timeout 2s -log /work/a-logs/fwd.log)
write_tun_config "$WORK/xray-pool-host.json" pool "$FWD_ADDR"
start_xray "/work/xray-pool-host.json"
{
  echo "=== hostname DoH UDP A ==="
  probe --server 203.0.113.53 --name hostbootstrap.canary-r16i.invalid --qtype A --timeout 3
} >>"$EVID/05-hostname-bootstrap.txt" 2>&1
cap_sh_b "05-hostname-bootstrap.txt" 'tail -8 /work/logs/doh.log; echo ---socks---; tail -8 /work/logs/socks.log; echo "direct_hits=$(grep -c "hostbootstrap" /work/logs/direct-dns.log 2>/dev/null || true)"'

# ---------------------------------------------------------------- scenario 2d: DoT via pool (prototype)
log "scenario 2d: DoT prototype through exit"
stop_forwarder
FWD_ADDR=$(start_forwarder dot -mode dot -url 'dot://172.31.77.20:853' -socks 172.31.77.20:1080 -timeout 2s -log /work/a-logs/fwd.log)
write_tun_config "$WORK/xray-pool-dot.json" pool "$FWD_ADDR"
start_xray "/work/xray-pool-dot.json"
{
  echo "=== dot UDP A ==="
  probe --server 203.0.113.53 --name dot-a.canary-r16i.invalid --qtype A --timeout 3
  echo "=== dot UDP AAAA ==="
  probe --server 203.0.113.53 --name dot-aaaa.canary-r16i.invalid --qtype AAAA --timeout 3
} >"$EVID/06-dot-pool.txt" 2>&1
cap_sh_b "06-dot-pool.txt" 'tail -10 /work/logs/dot.log; echo ---socks---; tail -10 /work/logs/socks.log; echo "direct_hits=$(grep -c "dot-" /work/logs/direct-dns.log 2>/dev/null || true)"'

# ---------------------------------------------------------------- scenario 3: response behavior matrix
log "scenario 3: validation, errors, truncation, concurrency"
stop_forwarder
FWD_ADDR=$(start_forwarder doh-matrix -mode doh -url 'https://172.31.77.20:8443/dns-query' -socks 172.31.77.20:1080 -timeout 2s -log /work/a-logs/fwd.log)
write_tun_config "$WORK/xray-pool-matrix.json" pool "$FWD_ADDR"
start_xray "/work/xray-pool-matrix.json"
{
  echo "=== NXDOMAIN ==="; probe --server 203.0.113.53 --name nx.canary-r16i.invalid --qtype A --timeout 3
  echo "=== NODATA ==="; probe --server 203.0.113.53 --name nodata.canary-r16i.invalid --qtype A --timeout 3
  echo "=== TC pass-through ==="; probe --server 203.0.113.53 --name truncate.canary-r16i.invalid --qtype A --timeout 3
  echo "=== large TXT UDP (expect TC) ==="; probe --server 203.0.113.53 --name large.canary-r16i.invalid --qtype TXT --edns-size 4096 --timeout 3
  echo "=== large TXT UDP then TCP retry ==="; probe --server 203.0.113.53 --name large.canary-r16i.invalid --qtype TXT --edns-size 4096 --tcp-on-tc --timeout 3
  echo "=== medium TXT UDP (~1.8KiB, above MTU 1500, below EDNS 4096) ==="; probe --server 203.0.113.53 --name medium.canary-r16i.invalid --qtype TXT --edns-size 4096 --timeout 3
  echo "=== wrong ID ==="; probe --server 203.0.113.53 --name wrongid.canary-r16i.invalid --qtype A --timeout 3
  echo "=== wrong question ==="; probe --server 203.0.113.53 --name wrongq.canary-r16i.invalid --qtype A --timeout 3
  echo "=== bad response once: first (expect SERVFAIL) ==="; probe --server 203.0.113.53 --name badonce.canary-r16i.invalid --qtype A --timeout 3
  echo "=== bad response once: second (expect answer) ==="; probe --server 203.0.113.53 --name badonce.canary-r16i.invalid --qtype A --timeout 3
  echo "=== redirect (expect SERVFAIL) ==="; probe --server 203.0.113.53 --name redir.canary-r16i.invalid --qtype A --timeout 3
  echo "=== bad media type (expect SERVFAIL) ==="; probe --server 203.0.113.53 --name badtype.canary-r16i.invalid --qtype A --timeout 3
  echo "=== HTTP 500 (expect SERVFAIL) ==="; probe --server 203.0.113.53 --name status500.canary-r16i.invalid --qtype A --timeout 3
  echo "=== slow upstream (expect SERVFAIL after bound) ==="; probe --server 203.0.113.53 --name slow.canary-r16i.invalid --qtype A --timeout 5
  echo "=== malformed/short query ==="; docker exec "$A" python3 -c 'import socket; s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM); s.settimeout(2); s.sendto(b"\x12\x34",("203.0.113.53",53)); print(s.recvfrom(4096)[0].hex() if False else "short query sent (no response expected)"); s.close()'
  echo "=== concurrent same-ID queries (different names/answers) ==="
  docker exec "$A" sh -c 'rm -f /work/probe-out/c1.json /work/probe-out/c2.json; python3 /work/probe.py --server 203.0.113.53 --name ip211.canary-r16i.invalid --qtype A --qid 4242 --timeout 3 >/work/probe-out/c1.json & python3 /work/probe.py --server 203.0.113.53 --name ip212.canary-r16i.invalid --qtype A --qid 4242 --timeout 3 >/work/probe-out/c2.json & wait; cat /work/probe-out/c1.json /work/probe-out/c2.json'
} >"$EVID/07-behavior-matrix.txt" 2>&1
cap_sh_b "07-behavior-matrix.txt" 'echo "doh queries:"; tail -40 /work/logs/doh.log; echo "direct_hits=$(grep -Ec "(nx|nodata|truncate|large|medium|wrongid|wrongq|badonce|redir|badtype|status500|slow|ip211|ip212)\\.canary-r16i\\.invalid" /work/logs/direct-dns.log 2>/dev/null || true)"'
cap_sh_a "07-behavior-matrix.txt" 'cat /work/a-logs/fwd.log'

# ---------------------------------------------------------------- scenario 3b: single attempt on GOAWAY
log "scenario 3b: single-attempt DoH transport on HTTP/2 GOAWAY"
stop_forwarder
FWD_ADDR=$(start_forwarder doh-goaway -mode doh -url 'https://172.31.77.20:8445/dns-query' -socks 172.31.77.20:1080 -timeout 3s -log /work/a-logs/fwd-goaway.log)
write_tun_config "$WORK/xray-pool-goaway.json" pool "$FWD_ADDR"
start_xray "/work/xray-pool-goaway.json"
{
  echo "=== DoH server sends GOAWAY before response (expect SERVFAIL, one connection) ==="
  probe --server 203.0.113.53 --name goaway.canary-r16i.invalid --qtype A --timeout 5
} >"$EVID/07b-doh-goaway.txt" 2>&1
cap_sh_b "07b-doh-goaway.txt" 'echo "goaway_connections=$(grep -c "\"event\":\"doh_goaway_conn\"" /work/logs/doh-goaway.log 2>/dev/null || true)"; cat /work/logs/doh-goaway.log 2>/dev/null || true; echo "direct_hits=$(grep -c "goaway" /work/logs/direct-dns.log 2>/dev/null || true)"'
cap_sh_a "07b-doh-goaway.txt" 'cat /work/a-logs/fwd-goaway.log 2>/dev/null || true'

# ---------------------------------------------------------------- scenario 4: TLS negative
log "scenario 4: certificate/IP SAN verification"
stop_forwarder
FWD_ADDR=$(start_forwarder doh-badtls -mode doh -url 'https://172.31.77.20:8444/dns-query' -socks 172.31.77.20:1080 -timeout 2s -log /work/a-logs/fwd-badtls.log)
write_tun_config "$WORK/xray-pool-badtls.json" pool "$FWD_ADDR"
start_xray "/work/xray-pool-badtls.json"
{
  echo "=== wrong SAN query (expect SERVFAIL) ==="
  probe --server 203.0.113.53 --name badtls.canary-r16i.invalid --qtype A --timeout 4
} >"$EVID/08-tls-negative.txt" 2>&1
cap_sh_b "08-tls-negative.txt" 'echo "wrong-cert queries=$(grep -c "doh_query" /work/logs/doh-wrong.log 2>/dev/null || true)"; cat /work/logs/doh-wrong.log 2>/dev/null || true; echo "direct_hits=$(grep -c "badtls" /work/logs/direct-dns.log 2>/dev/null || true)"'
cap_sh_a "08-tls-negative.txt" 'cat /work/a-logs/fwd-badtls.log; cat /work/a-logs/fwd.log | tail -5'

# ---------------------------------------------------------------- scenario 5: dead exit / dead forwarder
log "scenario 5: dead exit and dead forwarder fail closed"
stop_forwarder
FWD_ADDR=$(start_forwarder doh-dead -mode doh -url 'https://172.31.77.20:8443/dns-query' -socks 172.31.77.20:1080 -timeout 2s -log /work/a-logs/fwd.log)
write_tun_config "$WORK/xray-pool-dead.json" pool "$FWD_ADDR"
start_xray "/work/xray-pool-dead.json"
cap_sh_b "09-dead-pool.txt" 'pkill -f "[s]ocks_peek.py" || true; sleep 0.3; echo "socks listeners=$(ss -lnt | grep -c ":1080 " || true)"'
{
  echo "=== dead exit query (expect no answer/SERVFAIL) ==="
  probe --server 203.0.113.53 --name deadexit.canary-r16i.invalid --qtype A --timeout 4
  echo "=== dead exit TCP query ==="
  probe --server 203.0.113.53 --name deadexit-tcp.canary-r16i.invalid --qtype A --tcp --timeout 4
} >"$EVID/09-dead-pool.txt" 2>&1
cap_sh_b "09-dead-pool.txt" 'echo "direct_hits=$(grep -c "deadexit" /work/logs/direct-dns.log 2>/dev/null || true)"; tail -5 /work/logs/direct-dns.log'
cap_sh_b "09-dead-pool.txt" 'nohup python3 /work/socks_peek.py --listen 0.0.0.0 --port 1080 --log /work/logs/socks.log >/work/logs/socks.out 2>&1 & echo "socks restart pending"'
sleep 1
cap_sh_b "09-dead-pool.txt" 'echo "socks listeners=$(ss -lnt | grep -c ":1080 " || true)"'
{
  echo "=== recovered query (expect answer) ==="
  probe --server 203.0.113.53 --name recovered.canary-r16i.invalid --qtype A --timeout 4
} >>"$EVID/09-dead-pool.txt" 2>&1
stop_forwarder
{
  echo "=== dead forwarder with TUN pool rule (expect failure/timeout, no direct) ==="
  probe --server 203.0.113.53 --name deadfwd.canary-r16i.invalid --qtype A --timeout 2
  probe --server 203.0.113.53 --name deadfwd-tcp.canary-r16i.invalid --qtype A --tcp --timeout 2
} >>"$EVID/09-dead-pool.txt" 2>&1
cap_sh_b "09-dead-pool.txt" 'echo "direct_hits=$(grep -c "deadfwd" /work/logs/direct-dns.log 2>/dev/null || true)"'
# restart same forwarder on the same loopback port and prove recovery
docker exec "$A" sh -c "nohup /work/forwarder -mode doh -url 'https://172.31.77.20:8443/dns-query' -socks 172.31.77.20:1080 -timeout 2s -log /work/a-logs/fwd.log -listen '$FWD_ADDR' >/work/a-logs/fwd-recover.out 2>&1 &"
sleep 0.5
{
  echo "=== recovered forwarder on same port ==="
  probe --server 203.0.113.53 --name recovered-fwd.canary-r16i.invalid --qtype A --timeout 3
} >>"$EVID/09-dead-pool.txt" 2>&1
cap_sh_a "09-dead-pool.txt" 'cat /work/a-logs/fwd.log | tail -12'

# ---------------------------------------------------------------- scenario 6: proxy env decoy
log "scenario 6: proxy environment isolation"
stop_forwarder
docker exec "$A" sh -c "rm -f /work/fwd.addr; nohup env HTTP_PROXY=http://127.0.0.1:19090 HTTPS_PROXY=http://127.0.0.1:19090 ALL_PROXY=http://127.0.0.1:19090 /work/forwarder -mode doh -url 'https://172.31.77.20:8443/dns-query' -socks 172.31.77.20:1080 -timeout 2s -log /work/a-logs/fwd-proxy.log -listen 127.0.0.1:0 -listen-file /work/fwd.addr >/work/a-logs/fwd-proxy.out 2>&1 &"
for _ in $(seq 1 50); do docker exec "$A" test -s /work/fwd.addr && break; sleep 0.1; done
FWD_ADDR=$(docker exec "$A" cat /work/fwd.addr | tr -d '\n')
write_tun_config "$WORK/xray-pool-proxyenv.json" pool "$FWD_ADDR"
start_xray "/work/xray-pool-proxyenv.json"
{
  echo "=== safe transport ignores proxy env (expect answer) ==="
  probe --server 203.0.113.53 --name proxyenv.canary-r16i.invalid --qtype A --timeout 3
} >"$EVID/10-proxy-env.txt" 2>&1
cap_sh_a "10-proxy-env.txt" 'echo "decoy listening:"; ss -lnt | grep ":19090 " || echo none; echo "a_decoy_hits_after_safe=$(grep -c decoy_hit /work/a-logs/decoy.log 2>/dev/null || true)"; cat /work/a-logs/decoy.log 2>/dev/null || echo none'
cap_sh_b "10-proxy-env.txt" 'echo "b_decoy_hits_after_safe=$(grep -c decoy_hit /work/logs/decoy-b.log 2>/dev/null || true)"; cat /work/logs/decoy-b.log 2>/dev/null || echo none'
stop_forwarder
docker exec "$A" sh -c "rm -f /work/fwd.addr; nohup env HTTP_PROXY=http://127.0.0.1:19090 HTTPS_PROXY=http://127.0.0.1:19090 ALL_PROXY=http://127.0.0.1:19090 /work/forwarder -use-env-proxy -mode doh -url 'https://172.31.77.20:8443/dns-query' -socks 172.31.77.20:1080 -timeout 2s -log /work/a-logs/fwd-proxy-unsafe.log -listen 127.0.0.1:0 -listen-file /work/fwd.addr >/work/a-logs/fwd-proxy-unsafe.out 2>&1 &"
for _ in $(seq 1 50); do docker exec "$A" test -s /work/fwd.addr && break; sleep 0.1; done
FWD_ADDR=$(docker exec "$A" cat /work/fwd.addr | tr -d '\n')
write_tun_config "$WORK/xray-pool-proxyunsafe.json" pool "$FWD_ADDR"
start_xray "/work/xray-pool-proxyunsafe.json"
{
  echo "=== env-proxy transport (expect decoy hit / failure) ==="
  probe --server 203.0.113.53 --name proxyunsafe.canary-r16i.invalid --qtype A --timeout 3
} >>"$EVID/10-proxy-env.txt" 2>&1
cap_sh_b "10-proxy-env.txt" 'echo "b_decoy_hits_after_unsafe=$(grep -c decoy_hit /work/logs/decoy-b.log 2>/dev/null || true)"; cat /work/logs/decoy-b.log 2>/dev/null || echo none'
cap_sh_a "10-proxy-env.txt" 'echo "a_decoy_hits_after_unsafe=$(grep -c decoy_hit /work/a-logs/decoy.log 2>/dev/null || true)"; echo "fwd_log:"; cat /work/a-logs/fwd-proxy-unsafe.log'

# ---------------------------------------------------------------- scenario 7: coverage boundaries
log "scenario 7: capture coverage boundaries"
stop_forwarder
FWD_ADDR=$(start_forwarder coverage -mode doh -url 'https://172.31.77.20:8443/dns-query' -socks 172.31.77.20:1080 -timeout 2s -log /work/a-logs/fwd.log)
write_tun_config "$WORK/xray-pool-coverage.json" pool "$FWD_ADDR"
start_xray "/work/xray-pool-coverage.json"
{
  echo "=== control: ordinary query to off-subnet resolver is captured -> DoH ==="
  probe --server 203.0.113.53 --name captured.canary-r16i.invalid --qtype A --timeout 3
  echo "=== resolved-style IPv4 UDP IP_UNICAST_IF+SO_BINDTOIFINDEX=eth0 (unbind after connect) ==="
  probe --server 203.0.113.53 --name resolved-sim.canary-r16i.invalid --qtype A --unicast-if eth0 --bind-ifindex eth0 --timeout 3
  echo "=== resolved-style IPv6 UDP IPV6_UNICAST_IF+SO_BINDTOIFINDEX=eth0 (unbind after connect) ==="
  probe --server 2001:db8::53 --name resolved-v6.canary-r16i.invalid --qtype AAAA --unicast-if eth0 --bind-ifindex eth0 --timeout 3
  echo "=== connected-subnet LAN resolver bypasses TUN without any pin ==="
  probe --server 172.31.77.20 --name landns.canary-r16i.invalid --qtype A --timeout 3
  echo "=== route diagnostics inside A ==="
  docker exec "$A" ip route get 203.0.113.53
  docker exec "$A" ip -6 route get 2001:db8::53
  echo "=== system resolver file is unchanged in the container ==="
  docker exec "$A" cat /etc/resolv.conf
  docker exec "$A" sha256sum /etc/resolv.conf
  echo "expected_baseline=$RESOLV_BASE"
  echo "=== resolved-style TCP IP_UNICAST_IF+SO_BINDTOIFINDEX=eth0 (unbind after connect); run last because failure can block dnsmasq TCP handling ==="
  probe --server 203.0.113.53 --name resolved-tcp.canary-r16i.invalid --qtype A --tcp --unicast-if eth0 --bind-ifindex eth0 --timeout 3
} >"$EVID/11-coverage-boundaries.txt" 2>&1
cap_sh_b "11-coverage-boundaries.txt" 'echo "doh queries:"; tail -20 /work/logs/doh.log; echo "direct resolver hits:"; grep -E "captured|resolved-sim|resolved-v6|resolved-tcp|landns" /work/logs/direct-dns.log 2>/dev/null || true'

# ---------------------------------------------------------------- D21 scan and evidence
log "collecting D21 and evidence"
cap_sh_a "12-d21-and-resolv.txt" 'echo "canary matches on A product-like surfaces:"; grep -R -n "canary-r16i" /work/a-logs /etc/resolv.conf /run 2>/dev/null | head -20; echo "matches=$(grep -R -l "canary-r16i" /work/a-logs /etc/resolv.conf /run 2>/dev/null | wc -l)"; echo "fwd log:"; cat /work/a-logs/fwd.log 2>/dev/null | tail -10; echo "xray log:"; cat /work/a-logs/xray.log 2>/dev/null || true; echo "resolv hash:"; sha256sum /etc/resolv.conf; cat /etc/resolv.conf; echo "expected_baseline='"$RESOLV_BASE"'"'
cap_sh_a "00-versions.txt" 'uname -a; /work/xray version; cat /etc/os-release | head -4; ip -V'
cap_sh_b "00-versions.txt" 'uname -a; cat /etc/os-release | head -4; ss -lnt | grep -E ":(1080|8443|8444|8445|853) " || true; ss -lun | grep -E ":(53) " || true'
{
  echo "fixture sources: <repo>/spike/tun/r16i2/fixture/main.go, <repo>/spike/tun/r16i2/forwarder/main.go, <repo>/spike/tun/r16i2/probe.py"
  echo "socks fixture: <repo>/spike/tun/r16i/socks_peek.py"
  echo "xray configs:"
  for f in "$WORK"/xray-*.json; do echo "--- $(basename "$f")"; cat "$f"; done
} >"$EVID/13-repro.txt" 2>&1
docker exec "$A" cat /work/a-logs/fwd.log >"$EVID/14-forwarder-log.txt" 2>&1 || true
docker exec "$A" cat /work/a-logs/fwd-badtls.log >"$EVID/15-forwarder-badtls-log.txt" 2>&1 || true

log "done"
