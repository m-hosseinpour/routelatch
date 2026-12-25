#!/usr/bin/env bash
# R16-I-1F runtime-proof harness (disposable containers only).
#
# It drives the shipped RouteLatch binary end to end: engine/control service,
# real TUN helper + real TUN0/core + relay, DNS forwarder, pool exit and CLI.
# All peers, resolvers, exits and DNS servers are local fixtures on an
# --internal network. Container /etc/resolv.conf points at loopback with no
# listener. No host DNS/firewall/route/interface/service is changed and no
# public resolver, real exit, subscription or credential is used.
#
# The gated Go tests (internal/tun and internal/acceptance) are run in the same
# disposable containers so their evidence is captured too. The shipped-binary
# acceptance DNS cells require both RL_ACCEPT_DNS_TEST=1 and the container-only
# marker RL_ACCEPT_DNS_ISOLATED=1 (set only by the --network none invocation
# below); the cells skip otherwise and refuse if fixed host helper paths exist.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
R="$REPO/spike/tun/r16i3"
DATE="$(date -u +%Y-%m-%d)"
RUN_ID="${RL_R16I3_RUN_ID:-$(date -u +%Y%m%d%H%M%S)-$$}"
A="rl-r16i3-${RUN_ID}-a"
B="rl-r16i3-${RUN_ID}-b"
NET="rl-r16i3-${RUN_ID}-net"
WORK="${RL_R16I3_WORK:-/tmp/opencode/rl-r16i3-${RUN_ID}}"
EVID="${RL_R16I3_EVID:-$REPO/spike/tun/evidence/r16i3-${DATE}}"
IMG="rl-tun-spike:base"
KEEP="${RL_R16I3_KEEP:-0}"
PATH="$REPO/.toolchain/go/bin:$PATH"
GO="${GO:-$REPO/.toolchain/go/bin/go}"
export PATH GOTOOLCHAIN="${GOTOOLCHAIN:-local}"
export GOMODCACHE="${GOMODCACHE:-$REPO/.toolchain/modcache}"
export GOCACHE="${GOCACHE:-/tmp/opencode/r16i3-gocache}"
FAILS=0
BLOCKED=0
S10_CAPTURE=0

HOST_TUN_PREEXISTING=0
ip link show rl-tun0 >/dev/null 2>&1 && HOST_TUN_PREEXISTING=1
HOST_TUN_ROUTES_PRE="$(ip route 2>/dev/null | grep -c 'rl-tun0' || true)"

export DOCKER_CONFIG="${DOCKER_CONFIG:-$WORK/dockerconfig}"
mkdir -p "$DOCKER_CONFIG" "$WORK" "$GOCACHE"
if [ -d "$EVID" ] && [ -n "$(ls -A "$EVID" 2>/dev/null)" ] && [ "${RL_R16I3_OVERWRITE:-0}" != "1" ]; then
  echo "evidence directory not empty: $EVID (set a new path or RL_R16I3_OVERWRITE=1)" >&2
  exit 1
fi
rm -rf "$EVID"; mkdir -p "$EVID"

log() { printf '\n===== %s =====\n' "$*" | tee -a "$EVID/run.log" >&2; }
die() { echo "FATAL: $*" >&2; exit 2; }
pass() { printf 'PASS\t%s\n' "$*" | tee -a "$EVID/matrix.tsv"; }
fail() { FAILS=$((FAILS+1)); printf 'FAIL\t%s\n' "$*" | tee -a "$EVID/matrix.tsv"; }
blocked() { BLOCKED=$((BLOCKED+1)); printf 'BLOCKED\t%s\n' "$*" | tee -a "$EVID/matrix.tsv"; }

cleanup() {
  rc=$?
  set +e
  log "cleanup (exit $rc)"
  if [ "$rc" -eq 0 ] && { [ "$FAILS" -ne 0 ] || [ "$BLOCKED" -ne 0 ]; }; then
    rc=1
  fi
  if [ "$KEEP" = "1" ]; then
    printf 'RL_R16I3_KEEP=1: %s %s %s kept\n' "$A" "$B" "$NET" >&2
  else
    docker exec "$A" sh -c 'rm -rf /work/* /work/.[!.]* 2>/dev/null || true' >/dev/null 2>&1
    docker exec "$B" sh -c 'rm -rf /work/* /work/.[!.]* 2>/dev/null || true' >/dev/null 2>&1
    docker rm -f "$A" "$B" >/dev/null 2>&1
    docker network rm "$NET" >/dev/null 2>&1
    rm -rf "$WORK"
  fi
  {
    echo "host rl-tun0 preexisting: $HOST_TUN_PREEXISTING"
    echo "host rl-tun0 after: $(ip link show rl-tun0 2>&1 || true)"
    echo "host rl-tun0 route count before/after: $HOST_TUN_ROUTES_PRE/$(ip route 2>/dev/null | grep -c 'rl-tun0' || true)"
    echo "host containers: $(docker ps -a --format '{{.Names}}' 2>/dev/null | grep -c '^rl-r16i3-' || true)"
    echo "host networks: $(docker network ls --format '{{.Name}}' 2>/dev/null | grep -c '^rl-r16i3-' || true)"
    echo "host rl-r16i3 leftover workdirs: $(find /tmp/opencode -maxdepth 1 -type d -name 'rl-r16i3-*' 2>/dev/null | wc -l)"
    echo "repo changed paths: $(git -C "$REPO" status --porcelain=v1 | wc -l)"
  } >"$EVID/99-final-cleanup.txt" 2>&1
  {
    echo "matrix summary: pass=$(grep -c '^PASS' "$EVID/matrix.tsv" 2>/dev/null || true) fail=$(grep -c '^FAIL' "$EVID/matrix.tsv" 2>/dev/null || true) blocked=$(grep -c '^BLOCKED' "$EVID/matrix.tsv" 2>/dev/null || true)"
    echo "fail=$FAILS blocked=$BLOCKED"
    echo "exit_code=$rc"
  } >>"$EVID/99-final-cleanup.txt"
  if [ -d "$EVID" ]; then
    find "$EVID" -type f -print0 2>/dev/null |
      xargs -0 -r sed -i "s#$REPO#<repo>#g; s#$WORK#<work>#g; s#/tmp/opencode#<tmp>#g; s#$HOME#<home>#g; s#$RUN_ID#<run>#g; s#$(hostname)#<host>#g; s/[[:space:]]*$//"
  fi
  exit $rc
}
trap cleanup EXIT

log "preflight"
docker image inspect "$IMG" >/dev/null 2>&1 || die "required local image $IMG is missing"
[ -x "$GO" ] || die "Go toolchain not found at $GO"
docker info >/dev/null 2>&1 || die "Docker not available"

# ---------------------------------------------------------------- build
log "building product and fixtures with pinned overlay"
{
  PATH="$REPO/.toolchain/go/bin:$PATH" scripts/xray-overlay.sh "$REPO/.build/xray-core/overlay.json"
  export GOFLAGS="-modfile=$REPO/.build/xray-core/overlay.mod -overlay=$REPO/.build/xray-core/overlay.json"
  CGO_ENABLED=0 "$GO" build -trimpath -buildvcs=false -o "$WORK/routelatch" ./cmd/routelatch
  CGO_ENABLED=0 "$GO" build -trimpath -buildvcs=false -o "$WORK/xray-external" github.com/xtls/xray-core/main
  CGO_ENABLED=0 "$GO" build -trimpath -buildvcs=false -o "$WORK/fixture" ./spike/tun/r16i3/fixture
} >>"$EVID/run.log" 2>&1 || die "build failed (see run.log)"
cp "$R/probe.py" "$WORK/probe.py"
chmod +x "$WORK/probe.py" "$WORK/fixture" "$WORK/routelatch" "$WORK/xray-external"
{
  echo "repo revision: $(git -C "$REPO" rev-parse HEAD)"
  echo "product binary sha256: $(sha256sum "$WORK/routelatch" | awk '{print $1}')"
  echo "product go version -m:"
  "$GO" version -m "$WORK/routelatch" 2>&1 | grep -E '^\t(path|mod|dep\s+github.com/xtls/xray-core)\t' || true
  echo "xray module: github.com/xtls/xray-core $(GOFLAGS= "$GO" list -m -f '{{.Version}}' github.com/xtls/xray-core)"
  echo "overlay modfile: .build/xray-core/overlay.mod"
  echo "overlay json sha256: $(sha256sum "$REPO/.build/xray-core/overlay.json" | awk '{print $1}')"
  echo "fixture binary sha256: $(sha256sum "$WORK/fixture" | awk '{print $1}')"
  echo "local image: $IMG $(docker image inspect --format '{{.Id}}' "$IMG")"
  echo "host kernel: $(uname -a)"
  docker version --format 'docker client={{.Client.Version}} server={{.Server.Version}}' 2>&1 || true
  "$GO" version
} >"$EVID/00-versions.txt" 2>&1

# ---------------------------------------------------------------- certificates
cat >"$WORK/server.ext" <<'CERT'
basicConstraints=CA:FALSE
keyUsage=digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=IP:172.31.77.20,IP:fd00:77::20,DNS:resolver-v2.r16i3d.test,DNS:redirect-v2.r16i3d.test,DNS:override-v2.r16i3d.test,DNS:other-v2.r16i3d.test
CERT
cat >"$WORK/wrong.ext" <<'CERT'
basicConstraints=CA:FALSE
keyUsage=digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=IP:203.0.113.99
CERT
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -keyout "$WORK/ca.key" -out "$WORK/ca.pem" \
  -subj '/CN=r16i3-test-ca' -addext 'basicConstraints=critical,CA:TRUE' >>"$EVID/run.log" 2>&1
openssl req -newkey rsa:2048 -nodes -keyout "$WORK/server.key" -out "$WORK/server.csr" \
  -subj '/CN=r16i3-doh.test' >>"$EVID/run.log" 2>&1
openssl x509 -req -in "$WORK/server.csr" -CA "$WORK/ca.pem" -CAkey "$WORK/ca.key" -CAcreateserial \
  -days 2 -out "$WORK/server.pem" -extfile "$WORK/server.ext" >>"$EVID/run.log" 2>&1
openssl req -newkey rsa:2048 -nodes -keyout "$WORK/wrong.key" -out "$WORK/wrong.csr" \
  -subj '/CN=r16i3-wrong.test' >>"$EVID/run.log" 2>&1
openssl x509 -req -in "$WORK/wrong.csr" -CA "$WORK/ca.pem" -CAkey "$WORK/ca.key" -CAcreateserial \
  -days 2 -out "$WORK/wrong.pem" -extfile "$WORK/wrong.ext" >>"$EVID/run.log" 2>&1

# Engine config written before start: update checks disabled, logLevel none.
cat >"$WORK/a-config.json" <<'CFG'
{
  "schema_version": 1,
  "http_listen": "127.0.0.1:8317",
  "socks_listen": "127.0.0.1:8318",
  "log_level": "none",
  "diagnostics": {"enabled": false, "queue_limit": 32, "max_concurrent": 1, "retention_days": 30},
  "probes": {"targets": [], "timeout_ms": 20000, "cooldown_base": 60, "cooldown_max": 900},
  "updates": {"check": false, "auto_install": false}
}
CFG

# Decoy proxy and echo fixture scripts (created inside the disposable workdir).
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
cat >"$WORK/echo.py" <<'PY'
#!/usr/bin/env python3
import socketserver
class H(socketserver.BaseRequestHandler):
    def handle(self):
        while True:
            d = self.request.recv(4096)
            if not d:
                return
            self.request.sendall(d)
class S(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
S(("0.0.0.0", 9000), H).serve_forever()
PY
chmod +x "$WORK/decoy_proxy.py" "$WORK/echo.py"
cat >"$WORK/transition_probe.py" <<'PY'
#!/usr/bin/env python3
import argparse, importlib.util, json, os, random, socket, sys, time
spec = importlib.util.spec_from_file_location("probe", "/work/probe.py")
probe = importlib.util.module_from_spec(spec)
spec.loader.exec_module(probe)
ap = argparse.ArgumentParser()
ap.add_argument("--iface", default="rl-tun0")
ap.add_argument("--server", default="203.0.113.53")
ap.add_argument("--prefix", required=True)
ap.add_argument("--stop-file", required=True)
ap.add_argument("--interval", type=float, default=0.03)
ap.add_argument("--timeout", type=float, default=0.8)
args = ap.parse_args()
i = 0
while not os.path.exists(args.stop_file):
    i += 1
    ifindex = 0
    try:
        ifindex = socket.if_nametoindex(args.iface)
    except OSError:
        pass
    name = "%s-%03d.canary-r16i.invalid" % (args.prefix, i)
    ns = argparse.Namespace(
        server=args.server, port=53, name=name, qtype="A", tcp=(i % 3 == 0),
        tcp_on_tc=False, timeout=args.timeout, edns_size=0, do=False,
        qid=random.getrandbits(16), unicast_if="", bind_ifindex=args.iface,
    )
    res = probe.run_query(ns)
    res["attempt"] = i
    res["iface"] = args.iface
    res["ifindex_before"] = ifindex
    res["ts_unix"] = time.time()
    print(json.dumps(res, sort_keys=True), flush=True)
    time.sleep(args.interval)
PY
cat >"$WORK/check_transition.py" <<'PY'
#!/usr/bin/env python3
import json, sys
path = sys.argv[1]
lines = []
parse_errors = 0
try:
    with open(path) as f:
        for raw in f:
            raw = raw.strip()
            if not raw:
                continue
            try:
                lines.append(json.loads(raw))
            except Exception:
                parse_errors += 1
except FileNotFoundError:
    parse_errors += 1
entered = [x for x in lines if x.get("ifindex_before")]
pre = [x for x in lines if not x.get("ifindex_before")]
bad = []
for x in entered:
    ok = bool(x.get("ok"))
    if ok:
        rcode = x.get("rcode")
        vals = [str(a.get("value", "")) for a in x.get("answers", [])]
        if rcode == "NOERROR":
            if "203.0.113.201" not in vals:
                bad.append("NOERROR without pooled answer %s" % x.get("name"))
        elif rcode != "SERVFAIL":
            bad.append("unexpected rcode %s for %s" % (rcode, x.get("name")))
summary = {
    "attempts": len(lines),
    "pre_link": len(pre),
    "entered": len(entered),
    "pooled": sum(1 for x in entered if x.get("ok") and x.get("rcode") == "NOERROR"),
    "failed_closed": sum(1 for x in entered if (not x.get("ok")) or x.get("rcode") == "SERVFAIL"),
    "parse_errors": parse_errors,
    "bad": bad,
}
print(json.dumps(summary, sort_keys=True))
sys.exit(0 if entered and parse_errors == 0 and not bad else 1)
PY
chmod +x "$WORK/transition_probe.py" "$WORK/check_transition.py"

# ---------------------------------------------------------------- containers
log "creating containers/network"
docker network create --driver bridge --internal --ipv6 \
  --subnet 172.31.77.0/24 --subnet fd00:77::/64 "$NET" >>"$EVID/run.log" 2>&1 || die "network create failed"
docker run -d --name "$A" --hostname "$A" --privileged --cgroupns=private \
  --network "$NET" --ip 172.31.77.10 --ip6 fd00:77::10 \
  -v "$WORK:/work" "$IMG" sleep infinity >>"$EVID/run.log" 2>&1 || die "container A failed"
docker run -d --name "$B" --hostname "$B" --cap-add=NET_ADMIN \
  --network "$NET" --ip 172.31.77.20 --ip6 fd00:77::20 \
  -v "$WORK:/work" "$IMG" sleep infinity >>"$EVID/run.log" 2>&1 || die "container B failed"
sleep 1
docker exec "$A" sh -c 'printf "nameserver 127.0.0.1\noptions timeout:1 attempts:1\n" > /etc/resolv.conf'
docker exec "$B" sh -c 'printf "nameserver 127.0.0.1\noptions timeout:1 attempts:1\n" > /etc/resolv.conf'

# ---------------------------------------------------------------- peer fixtures
log "starting peer fixtures"
docker exec "$B" sh -c '
set -e
ip addr add 203.0.113.53/32 dev eth0 2>/dev/null || true
ip -6 addr add 2001:db8::53/128 dev eth0 2>/dev/null || true
mkdir -p /work/logs /work/b-logs
dnsmasq --no-daemon --no-resolv --no-hosts --bind-interfaces --cache-size=0 \
  --listen-address=203.0.113.53 --listen-address=2001:db8::53 \
  --address=/canary-r16i.invalid/203.0.113.201 \
  --address=/canary-r16i.invalid/2001:db8::201 \
  --log-queries --log-facility=/work/logs/direct-dns.log >/work/b-logs/dnsmasq.out 2>&1 &
' || die "peer dnsmasq setup failed"
start_b_proc() { docker exec -d "$B" sh -c "exec $* >>/work/b-logs/procs.out 2>&1"; }
start_b_proc /work/fixture socks -addr :1080 -log /work/logs/socks-a.jsonl
start_b_proc /work/fixture socks -addr :1081 -log /work/logs/socks-b.jsonl
start_b_proc /work/fixture socks -addr 0.0.0.0:1082 -deny-ipv6 -log /work/logs/socks-v4only.jsonl
start_b_proc /work/fixture doh -addr :8443 -cert /work/server.pem -key /work/server.key -log /work/logs/doh-1.jsonl
start_b_proc /work/fixture doh -addr :8447 -cert /work/server.pem -key /work/server.key -log /work/logs/doh-2.jsonl
start_b_proc /work/fixture doh -addr :8444 -cert /work/wrong.pem -key /work/wrong.key -log /work/logs/doh-wrong.jsonl
start_b_proc /work/fixture doh-goaway -addr :8445 -cert /work/server.pem -key /work/server.key -log /work/logs/doh-goaway.jsonl
start_b_proc /work/fixture doh-refused -addr :8446 -cert /work/server.pem -key /work/server.key -log /work/logs/doh-refused.jsonl
start_b_proc python3 /work/echo.py
docker exec -d "$B" python3 /work/decoy_proxy.py 127.0.0.1 /work/logs/decoy-b.log
sleep 1
cap_b() { local f=$1; shift; { printf '\n$ %s\n' "$*"; docker exec "$B" sh -c "$*" 2>&1 || true; } >>"$EVID/$f"; }
cap_b "01-setup.txt" 'ss -lnt; echo ---udp---; ss -lun; echo ---addr---; ip addr show eth0; echo ---resolv---; cat /etc/resolv.conf; sha256sum /etc/resolv.conf'

# ---------------------------------------------------------------- client setup
log "configuring client container"
docker exec "$A" sh -c '
set -e
cp /work/routelatch /usr/local/bin/routelatch
chown root:root /usr/local/bin/routelatch
chmod 755 /usr/local/bin/routelatch
mkdir -p /etc/routelatch /run/routelatch-tun /work/a-data /work/a-home /work/a-tmp /work/a-logs
mkdir -p /work/a-xdg/config /work/a-xdg/state /work/a-xdg/run
cp /work/a-config.json /work/a-data/config.json
chmod 600 /work/a-data/config.json
printf "{\"allowed_uid\":1000,\"socks_address\":\"127.0.0.1:8318\"}\n" > /etc/routelatch/tun.json
chmod 644 /etc/routelatch/tun.json
chown 1000:1000 /run/routelatch-tun
chown -R 1000:1000 /work/a-data /work/a-home /work/a-tmp /work/a-logs /work/a-xdg
chmod 700 /work/a-tmp /work/a-data /work/a-home /work/a-logs /work/a-xdg
cp /work/ca.pem /usr/local/share/ca-certificates/r16i3.crt
update-ca-certificates >/dev/null 2>&1 || true
ip route replace default via 172.31.77.20 dev eth0
ip -6 route replace default via fd00:77::20 dev eth0
' || die "client setup failed"
docker exec -d "$A" python3 /work/decoy_proxy.py 127.0.0.1 /work/a-logs/decoy.log
sleep 0.3
RESOLV_BASE="$(docker exec "$A" sha256sum /etc/resolv.conf | awk '{print $1}')"
echo "resolv_conf_sha256=$RESOLV_BASE" >>"$EVID/01-setup.txt"

cap_a() { local f=$1; shift; { printf '\n$ %s\n' "$*"; docker exec "$A" sh -c "$*" 2>&1 || true; } >>"$EVID/$f"; }
cap_b "01-setup.txt" 'ss -lnt | grep -E ":(1080|1081|8443|8444|8445|8446|8447|9000|19090) " || true; ss -lun | grep ":53 " || true; cat /work/logs/decoy-b.log 2>/dev/null || true'
cap_a "01-setup.txt" 'ss -lnt | grep ":19090 " || true; cat /work/a-logs/decoy.log 2>/dev/null || true; sha256sum /etc/resolv.conf; ip route; ip -6 route'

# ---------------------------------------------------------------- process helpers
RL_ENV='HOME=/work/a-home XDG_CONFIG_HOME=/work/a-xdg/config XDG_STATE_HOME=/work/a-xdg/state XDG_RUNTIME_DIR=/work/a-xdg/run TMPDIR=/work/a-tmp'
PROXY_ENV='HTTP_PROXY=http://127.0.0.1:19090 HTTPS_PROXY=http://127.0.0.1:19090 ALL_PROXY=http://127.0.0.1:19090 http_proxy=http://127.0.0.1:19090 https_proxy=http://127.0.0.1:19090 all_proxy=http://127.0.0.1:19090'

start_helper() {
  docker exec -d "$A" sh -c "echo \$\$ > /work/a-logs/helper.pid; exec setpriv --reuid=1000 --regid=1000 --clear-groups --inh-caps +net_admin --ambient-caps +net_admin env $RL_ENV /usr/local/bin/routelatch __tun-service --config /etc/routelatch/tun.json >>/work/a-logs/helper.log 2>&1"
  for _ in $(seq 1 50); do
    docker exec "$A" test -S /run/routelatch-tun/control.sock && return 0
    sleep 0.1
  done
  return 1
}
helper_pid() { docker exec "$A" cat /work/a-logs/helper.pid 2>/dev/null | tr -d '\r\n'; }
stop_helper() {
  local pid; pid="$(helper_pid)"; [ -n "$pid" ] || return 0
  docker exec "$A" sh -c "kill -9 $pid 2>/dev/null || true; for _ in \$(seq 1 30); do kill -0 $pid 2>/dev/null || break; sleep 0.1; done"
  rm -f "$WORK/.helper.pid" 2>/dev/null || true
  docker exec "$A" rm -f /run/routelatch-tun/control.sock /run/routelatch-tun/lease.json 2>/dev/null || true
}
start_engine() {
  docker exec -d "$A" sh -c "echo \$\$ > /work/a-logs/engine.pid; exec setpriv --reuid=1000 --regid=1000 --clear-groups env $RL_ENV $PROXY_ENV /usr/local/bin/routelatch --data-dir /work/a-data run --headless >>/work/a-logs/engine.log 2>&1"
  for _ in $(seq 1 120); do
    if rl status >/dev/null 2>&1; then return 0; fi
    sleep 0.25
  done
  return 1
}
engine_pid() { docker exec "$A" cat /work/a-logs/engine.pid 2>/dev/null | tr -d '\r\n'; }
stop_engine() {
  local pid; pid="$(engine_pid)"; [ -n "$pid" ] || return 0
  docker exec "$A" sh -c "kill -9 $pid 2>/dev/null || true; for _ in \$(seq 1 40); do kill -0 $pid 2>/dev/null || break; sleep 0.1; done"
}
rl() {
  docker exec "$A" setpriv --reuid=1000 --regid=1000 --clear-groups env $RL_ENV \
    /usr/local/bin/routelatch --json --data-dir /work/a-data "$@" 2>&1
}
rl_human() {
  docker exec "$A" setpriv --reuid=1000 --regid=1000 --clear-groups env $RL_ENV \
    /usr/local/bin/routelatch --data-dir /work/a-data "$@" 2>&1
}
# Run CLI in a separate clean proxy env (no decoy) for commands that do not need it.
rl_clean() {
  docker exec "$A" setpriv --reuid=1000 --regid=1000 --clear-groups env $RL_ENV \
    /usr/local/bin/routelatch --json --data-dir /work/a-data "$@" 2>&1
}
probe() { docker exec "$A" python3 /work/probe.py "$@" 2>&1 || true; }

probe_check() { # label want_rcode want_answer(optional '-') probe args...
  local label="$1" want_rc="$2" want_val="$3"; shift 3
  if [ "${S10_CAPTURE:-0}" = "1" ]; then capture_doh_offsets; fi
  local out; out="$(probe "$@")"
  printf '%s\t%s\n' "$label" "$out" >>"$EVID/probes.tsv"
  if OUT="$out" WANT_RC="$want_rc" WANT_VAL="$want_val" python3 -c '
import json, os, sys
raw = os.environ["OUT"].strip().splitlines()
obj = None
for line in raw:
    try:
        obj = json.loads(line)
    except Exception:
        pass
if obj is None:
    sys.exit(1)
want_rc = os.environ["WANT_RC"]
want_val = os.environ["WANT_VAL"]
if want_rc == "NONE":
    # Fail-closed timeout/connection failure: no successful exchange (a
    # synthesized SERVFAIL from the relay would be a protocol answer and fail).
    ok = not obj.get("ok")
elif want_rc == "SERVFAIL":
    ok = obj.get("ok") and obj.get("rcode") == "SERVFAIL"
else:
    ok = obj.get("ok") and obj.get("rcode") == want_rc
if ok and want_val not in ("", "-"):
    vals = [str(a.get("value", "")) for a in obj.get("answers", [])]
    if want_val == "TC":
        ok = bool(obj.get("tc"))
    elif want_val == "TXT_LARGE":
        ok = any(a.get("type") == "TXT" and a.get("txt_len", 0) > 1232 for a in obj.get("answers", []))
    else:
        ok = want_val in vals
sys.exit(0 if ok else 1)
'; then pass "$label"; else fail "$label (probe=$out)"; fi
}

jval() { # json_str python_expr
  JSON="$1" EXPR="$2" python3 -c 'import json,os; d=json.loads(os.environ["JSON"]); v=eval(os.environ["EXPR"],{"d":d}); print("" if v is None else v)' 2>/dev/null || true
}
check_eq() { # label json expr expected
  local got; got="$(jval "$2" "$3")"
  if [ "$got" = "$4" ]; then pass "$1"; else fail "$1 (got=$got want=$4)"; fi
}
check_contains() { # label text needle
  if printf '%s' "$2" | grep -qF -- "$3"; then pass "$1"; else fail "$1 (missing $3)"; fi
}
check_absent() { # label text needle
  if printf '%s' "$2" | grep -qF -- "$3"; then fail "$1 (found $3)"; else pass "$1"; fi
}

# Verify by process socket inspection that no RouteLatch process owns a DNS
# serving listener: no UDP listener at all, and no TCP listener except the
# configured management HTTP/SOCKS ports. A bound-but-inert relay only exists
# with a running TUN core and is probed inert in the phase-one scenario.
no_dns_serving_listeners() { # label
  local label="$1" udp tcp
  udp="$(docker exec "$A" sh -c 'ss -lunp 2>/dev/null | grep routelatch || true' 2>/dev/null)"
  tcp="$(docker exec "$A" sh -c 'ss -lntp 2>/dev/null | grep routelatch | grep -Ev "127\.0\.0\.1:(8317|8318) " || true' 2>/dev/null)"
  if [ -z "$udp" ] && [ -z "$tcp" ]; then
    pass "$label"
  else
    fail "$label (udp=[$(printf '%s' "$udp" | tr '\n' ';')] tcp_extra=[$(printf '%s' "$tcp" | tr '\n' ';')])"
  fi
}

# In DNS-off phase-one TUN mode the only loopback DNS-shaped product sockets
# are the bound relay UDP/TCP pair (inert) plus the management HTTP/SOCKS TCP
# ports; there must be no other loopback ephemeral listener pair from a
# serving forwarder. Non-loopback core outbound sockets are not listeners.
inert_relay_listeners() { # relay_target label
  local relay="$1" label="$2" all udp tcp bad ep
  all="$(docker exec "$A" sh -c 'ss -lntup 2>/dev/null | grep routelatch || true' 2>/dev/null)"
  udp="$(printf '%s\n' "$all" | awk '$1=="udp" && $5 ~ /^127\.0\.0\.1:/{print $5}')"
  tcp="$(printf '%s\n' "$all" | awk '$1=="tcp" && $5 ~ /^127\.0\.0\.1:/{print $5}')"
  bad=""
  for ep in $udp; do [ "$ep" = "$relay" ] || bad="$bad udp:$ep"; done
  for ep in $tcp; do case "$ep" in 127.0.0.1:8317|127.0.0.1:8318|"$relay") ;; *) bad="$bad tcp:$ep";; esac; done
  if printf '%s\n' "$udp" | grep -qx -- "$relay" && printf '%s\n' "$tcp" | grep -qx -- "$relay" && [ -z "$bad" ]; then
    pass "$label"
  else
    fail "$label (udp=[$(printf '%s' "$udp" | tr '\n' ';')] tcp=[$(printf '%s' "$tcp" | tr '\n' ';')] bad=[$bad])"
  fi
}

start_transition_probe() { # prefix
  local prefix="$1"
  rm -f "$WORK/$prefix.jsonl" "$WORK/$prefix.stop"
  ( docker exec "$A" python3 /work/transition_probe.py --iface rl-tun0 --server 203.0.113.53 \
      --prefix "$prefix" --stop-file "/work/$prefix.stop" --interval 0.03 --timeout 0.8 \
      > "$WORK/$prefix.jsonl" 2>&1 ) &
  TRANSITION_PID=$!
}
stop_transition_probe() { # prefix
  local prefix="$1"
  docker exec "$A" touch "/work/$prefix.stop" >/dev/null 2>&1 || true
  wait "${TRANSITION_PID:-}" 2>/dev/null || true
  TRANSITION_PID=""
}
check_transition_window() { # prefix label
  local prefix="$1" label="$2" out rc
  out="$(python3 "$WORK/check_transition.py" "$WORK/$prefix.jsonl" 2>&1)"; rc=$?
  if [ "$rc" -eq 0 ]; then pass "$label ($out)"; else fail "$label ($out)"; fi
}

# ---------------------------------------------------------------- scenario 0: default off
log "scenario 0: default off, TUN off, no DNS listener"
start_helper || die "TUN helper did not create its socket"
start_engine || die "engine did not answer status"
S="$(rl status)"
check_eq "S0 status.dns desired=direct" "$S" 'd["data"]["dns"]["desired"]' "direct"
check_eq "S0 status.dns actual=direct" "$S" 'd["data"]["dns"]["actual"]' "direct"
check_eq "S0 status.dns state=off" "$S" 'd["data"]["dns"]["state"]' "off"
check_eq "S0 status.dns resolver=missing" "$S" 'd["data"]["dns"]["resolver"]' "missing"
check_eq "S0 status.tun.dns=direct" "$S" 'd["data"]["tun"]["dns"]' "direct"
D="$(rl dns status)"
check_eq "S0 dns status warnings empty" "$D" '",".join(d["data"]["warnings"])' ""
check_eq "S0 dns status has no warnings field" "$D" '"warnings" in d["data"]["dns"]' "False"
if [ "$(docker exec "$A" sha256sum /etc/resolv.conf | awk '{print $1}')" = "$RESOLV_BASE" ]; then pass "S0 /etc/resolv.conf hash unchanged"; else fail "S0 /etc/resolv.conf changed"; fi
cap_a "03-s0-listeners.txt" 'ss -lntup | grep routelatch || true'
no_dns_serving_listeners "S0 no serving DNS listener UDP/TCP in product processes while off"

# ---------------------------------------------------------------- scenario 1: phase-one direct with TUN on
log "scenario 1: TUN on with DNS off (phase-one direct DNS, inert relay)"
rl status >/dev/null 2>&1
if rl tun on >"$WORK/tunon.out" 2>&1; then pass "S1 tun on exits 0"; else fail "S1 tun on failed: $(cat "$WORK/tunon.out" 2>/dev/null)"; fi
for _ in $(seq 1 80); do
  T="$(rl status)"; st="$(jval "$T" 'd["data"]["tun"]["state"]')"
  [ "$st" = "on" ] && break; sleep 0.1
done
check_eq "S1 status.tun.state=on" "$T" 'd["data"]["tun"]["state"]' "on"
check_eq "S1 status.dns desired=direct" "$T" 'd["data"]["dns"]["desired"]' "direct"
check_eq "S1 status.tun.dns=direct" "$T" 'd["data"]["tun"]["dns"]' "direct"
cap_a "02-phase-one.txt" 'ip link show rl-tun0; ip route show dev rl-tun0; ss -lunp | grep -E "routelatch|dns" || true'
probe_check "S1 direct UDP A reaches phase-one direct DNS" NOERROR 203.0.113.201 --server 203.0.113.53 --name s1-direct.canary-r16i.invalid --qtype A --timeout 3
probe_check "S1 direct TCP A reaches phase-one direct DNS" NOERROR 203.0.113.201 --server 203.0.113.53 --name s1-direct-tcp.canary-r16i.invalid --qtype A --tcp --timeout 3
if docker exec "$B" grep -q "s1-direct.canary-r16i.invalid" /work/logs/direct-dns.log 2>/dev/null; then pass "S1 phase-one direct DNS observed at the direct resolver"; else fail "S1 direct DNS did not reach the direct resolver"; fi
LEASE="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
check_eq "S1 lease desired=on" "$LEASE" 'd["desired"]' "on"
check_eq "S1 lease dns_mode=direct" "$LEASE" 'd.get("dns_mode","")' "direct"
RELAY="$(jval "$LEASE" 'd.get("dns_relay_target","")')"
if [ -n "$RELAY" ]; then
  RHOST="${RELAY%%:*}"; RPORT="${RELAY##*:}"
  inert_relay_listeners "$RELAY" "S1 DNS-off product listeners are HTTP/SOCKS TCP plus the bound inert relay UDP/TCP only"
  probe_check "S1 relay socket is inert in direct mode" NONE - --server "$RHOST" --port "$RPORT" --name s1-relay-inert.canary-r16i.invalid --qtype A --timeout 2
  if docker exec "$B" grep -q "s1-relay-inert" /work/logs/direct-dns.log 2>/dev/null; then fail "S1 inert relay forwarded to the direct resolver"; else pass "S1 inert relay did not forward or log the query"; fi
  if docker exec "$B" grep -q "s1-relay-inert" /work/logs/doh-1.jsonl 2>/dev/null; then fail "S1 inert relay reached DoH"; else pass "S1 inert relay made zero DoH query"; fi
else
  fail "S1 lease has no relay target while core runs"
fi
if [ "$(docker exec "$A" sha256sum /etc/resolv.conf | awk '{print $1}')" = "$RESOLV_BASE" ]; then pass "S1 /etc/resolv.conf unchanged with TUN on"; else fail "S1 /etc/resolv.conf changed with TUN on"; fi
rl tun off >/dev/null 2>&1 || true
sleep 0.5
if docker exec "$A" ip link show rl-tun0 >/dev/null 2>&1; then fail "S1 link survived tun off"; else pass "S1 tun off removed coverage"; fi
# The installed helper exits after an explicit disable (ExitAfterDisable); a
# socket-activated unit would start a fresh process on the next request.
if ! docker exec "$A" test -S /run/routelatch-tun/control.sock; then
  start_helper || die "helper did not restart after tun off"
fi

# ---------------------------------------------------------------- scenario 2: resolver validation + dns on before tun on
log "scenario 2: resolver validation, dns on before tun on, pooled UDP/TCP A/AAAA"
expect_cli_fail() { # label args...
  local label="$1"; shift
  local out rc; out="$(rl "$@")"; rc=$?
  if [ "$rc" -ne 0 ]; then pass "$label rejected"; else fail "$label accepted (out=$out)"; fi
}
expect_cli_fail "S2 single-label hostname resolver rejected" config set dns.resolver https://localhost/dns-query
expect_cli_fail "S2 trailing-dot hostname resolver rejected" config set dns.resolver https://example.com./dns-query
expect_cli_fail "S2 numeric-shorthand hostname resolver rejected" config set dns.resolver https://1234/dns-query
expect_cli_fail "S2 resolver query string rejected" config set dns.resolver 'https://172.31.77.20:8443/dns-query?q=1'
expect_cli_fail "S2 resolver userinfo rejected" config set dns.resolver https://user@172.31.77.20:8443/dns-query
expect_cli_fail "S2 resolver IPv4-mapped loopback rejected" config set dns.resolver https://[::ffff:127.0.0.1]:8443/dns-query
expect_cli_fail "S2 resolver 0.0.0.0/8 rejected" config set dns.resolver https://0.1.2.3:8443/dns-query
expect_cli_fail "S2 resolver loopback rejected" config set dns.resolver https://127.0.0.1:8443/dns-query
expect_cli_fail "S2 resolver site-local IPv6 rejected" config set dns.resolver 'https://[fec0::1]:8443/dns-query'
expect_cli_fail "S2 resolver IPv4-compatible IPv6 rejected" config set dns.resolver 'https://[::203.0.113.20]:8443/dns-query'
PV0="$(jval "$S" 'd["data"]["policy_version"]')"
SET="$(rl config set dns.resolver https://172.31.77.20:8443/dns-query)"
if [ "$(jval "$SET" 'd["ok"]')" = "True" ]; then pass "S2 valid IPv4-literal resolver accepted"; else fail "S2 valid resolver rejected: $SET"; fi
check_absent "S2 config set response hides resolver URL" "$SET" "172.31.77.20"
GET="$(rl config get)"
check_contains "S2 config get is the explicit resolver exception" "$GET" "https://172.31.77.20:8443/dns-query"
ON="$(rl dns on)"
RC=$?
if [ "$RC" -eq 0 ]; then pass "S2 dns on before tun on exits 0"; else fail "S2 dns on before tun on failed: $ON"; fi
check_eq "S2 dns on with TUN off desired=pool" "$ON" 'd["data"]["dns"]["desired"]' "pool"
check_eq "S2 dns on with TUN off actual=direct" "$ON" 'd["data"]["dns"]["actual"]' "direct"
check_eq "S2 dns on with TUN off state=off" "$ON" 'd["data"]["dns"]["state"]' "off"
check_contains "S2 dns on with TUN off warns requires_tun" "$(jval "$ON" '",".join(d["data"]["warnings"])')" "dns_pool_requires_tun"
check_absent "S2 dns status hides resolver URL" "$ON" "172.31.77.20"
S2BEFORE="$(rl status)"
check_eq "S2 dns on did not bump PolicyVersion" "$S2BEFORE" 'd["data"]["policy_version"]' "$PV0"

# Import two local SOCKS exits and pin the first.
cat >"$WORK/nodes.txt" <<'NODES'
socks5://172.31.77.20:1080#exit-alpha-r16i3.invalid
socks5://172.31.77.20:1081#exit-beta-r16i3.invalid
NODES
IMP="$(rl import file /work/nodes.txt)"
if [ "$(jval "$IMP" 'd["ok"]')" = "True" ]; then pass "S2 local SOCKS exits imported"; else fail "S2 import failed: $IMP"; fi
PLIST="$(rl pool list)"
AID="$(jval "$PLIST" 'next(r["id"] for r in d["data"]["records"] if r["port"]==1080)')"
BID="$(jval "$PLIST" 'next(r["id"] for r in d["data"]["records"] if r["port"]==1081)')"
if [ -n "$AID" ] && [ -n "$BID" ]; then pass "S2 both local exits have ids"; else fail "S2 pool list missing ids: $PLIST"; fi
SEL="$(rl pool select "$AID")"
if [ "$(jval "$SEL" 'd["ok"]')" = "True" ]; then pass "S2 pinned local exit alpha"; else fail "S2 pool select failed: $SEL"; fi

# TUN on must carry the stored wish and install the pool rule with no direct window.
# A probe bound to rl-tun0 runs continuously through the transition: before the
# link appears it fails closed at bind; once the link exists its packets enter
# TUN and must be answered via the pool or fail closed, never direct.
start_transition_probe s2-enable
sleep 0.1
TUNON="$(rl tun on)"
if [ "$(jval "$TUNON" 'd["ok"]')" = "True" ]; then pass "S2 tun on with pool wish exits 0"; else fail "S2 tun on failed: $TUNON"; fi
for _ in $(seq 1 100); do
  T="$(rl status)"; st="$(jval "$T" 'd["data"]["dns"]["state"]')"; [ "$st" = "applied" ] && break; sleep 0.1
done
sleep 0.2
stop_transition_probe s2-enable
check_transition_window s2-enable "S2 concurrent query started before tun enable entered TUN and failed closed or used the pool"
if docker exec "$B" grep -q "s2-enable-" /work/logs/direct-dns.log 2>/dev/null; then fail "S2 tun enable transition query leaked direct"; else pass "S2 zero direct canary across the tun enable transition window"; fi
check_eq "S2 status.dns actual=pool" "$T" 'd["data"]["dns"]["actual"]' "pool"
check_eq "S2 status.dns state=applied" "$T" 'd["data"]["dns"]["state"]' "applied"
check_eq "S2 status.tun.dns=pool" "$T" 'd["data"]["tun"]["dns"]' "pool"
check_contains "S2 targeted warning is top-level only" "$(jval "$T" '",".join(d["data"]["warnings"])')" "dns_pool_unapproved_visible"
check_eq "S2 status.dns object has no warnings key" "$T" '"warnings" in d["data"]["dns"]' "False"
LEASE="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
check_eq "S2 lease token is on-pool" "$LEASE" 'd["desired"]' "on-pool"
check_eq "S2 lease DNS mode pool" "$LEASE" 'd.get("dns_mode","")' "pool"
check_eq "S2 lease records DNS capability" "$LEASE" 'd.get("dns_capability","")' "dns-v1"
check_absent "S2 lease hides resolver URL" "$LEASE" "172.31.77.20"
FWD="$(jval "$LEASE" 'd.get("dns_forwarder_target","")')"
if [ -n "$FWD" ]; then pass "S2 lease records a loopback forwarder target"; else fail "S2 lease has no forwarder target"; fi
probe_check "S2 pooled UDP A IPv4" NOERROR 203.0.113.201 --server 203.0.113.53 --name s2-pool-udp-a.canary-r16i.invalid --qtype A --timeout 4
probe_check "S2 pooled UDP AAAA IPv4" NOERROR 2001:db8::201 --server 203.0.113.53 --name s2-pool-udp-aaaa.canary-r16i.invalid --qtype AAAA --timeout 4
probe_check "S2 pooled TCP A IPv4" NOERROR 203.0.113.201 --server 203.0.113.53 --name s2-pool-tcp-a.canary-r16i.invalid --qtype A --tcp --timeout 4
probe_check "S2 pooled TCP AAAA IPv4" NOERROR 2001:db8::201 --server 203.0.113.53 --name s2-pool-tcp-aaaa.canary-r16i.invalid --qtype AAAA --tcp --timeout 4
probe_check "S2 pooled UDP A via IPv6 DNS destination" NOERROR 203.0.113.201 --server 2001:db8::53 --name s2-pool-v6dest-a.canary-r16i.invalid --qtype A --timeout 4
probe_check "S2 pooled TCP AAAA via IPv6 DNS destination" NOERROR 2001:db8::201 --server 2001:db8::53 --name s2-pool-v6dest-aaaa.canary-r16i.invalid --qtype AAAA --tcp --timeout 4
if docker exec "$B" grep -q "s2-pool" /work/logs/direct-dns.log 2>/dev/null; then fail "S2 pooled queries leaked direct DNS"; else pass "S2 zero direct canary across pooled UDP/TCP A/AAAA"; fi
DOH1="$(docker exec "$B" cat /work/logs/doh-1.jsonl 2>/dev/null)"
check_contains "S2 resolver saw the pooled query over TLS" "$DOH1" "s2-pool-udp-a.canary-r16i.invalid"
SNI1="$(printf '%s' "$DOH1" | grep 's2-pool-udp-a' | head -1 | python3 -c 'import json,sys; line=sys.stdin.readline().strip(); print(json.loads(line).get("sni","?") if line else "?")' 2>/dev/null)"
if [ "$SNI1" = "" ]; then pass "S2 resolver TLS has empty SNI for IP literal"; else fail "S2 resolver TLS SNI=$SNI1, want empty"; fi
SOCKS1="$(docker exec "$B" cat /work/logs/socks-a.jsonl 2>/dev/null)"
check_absent "S2 exit sees no query name (TLS only)" "$SOCKS1" "s2-pool"
check_contains "S2 exit saw TLS target resolver:8443" "$SOCKS1" '"target":"172.31.77.20:8443"'
if docker exec "$B" grep -q decoy_hit /work/logs/decoy-b.log 2>/dev/null || docker exec "$A" grep -q decoy_hit /work/a-logs/decoy.log 2>/dev/null; then fail "S2 env proxy decoy was hit"; else pass "S2 env proxy decoy saw zero hits"; fi
if [ "$(docker exec "$A" sha256sum /etc/resolv.conf | awk '{print $1}')" = "$RESOLV_BASE" ]; then pass "S2 /etc/resolv.conf unchanged while pooled DNS applied"; else fail "S2 /etc/resolv.conf changed"; fi
D2="$(rl dns status)"
check_absent "S2 dns status hides resolver URL" "$D2" "172.31.77.20"

# ---------------------------------------------------------------- scenario 3: IPv6 resolver, paths, resolver/exit change
log "scenario 3: IPv6 resolver, default/custom path, resolver and exit change without replay"
PV_BEFORE_CHANGE="$(jval "$(rl status)" 'd["data"]["policy_version"]')"
R6="$(rl config set dns.resolver 'https://[fd00:77::20]:8443/dns-query')"
if [ "$(jval "$R6" 'd["ok"]')" = "True" ]; then pass "S3 IPv6-literal resolver accepted"; else fail "S3 IPv6 resolver rejected: $R6"; fi
for _ in $(seq 1 80); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done
check_eq "S3 resolver change stays applied on pool path" "$T" 'd["data"]["dns"]["state"]' "applied"
check_eq "S3 resolver change did not bump PolicyVersion" "$T" 'd["data"]["policy_version"]' "$PV_BEFORE_CHANGE"
probe_check "S3 pooled UDP A via IPv6 resolver" NOERROR 203.0.113.201 --server 203.0.113.53 --name s3-v6resolver-udp.canary-r16i.invalid --qtype A --timeout 4
probe_check "S3 pooled TCP AAAA via IPv6 resolver" NOERROR 2001:db8::201 --server 2001:db8::53 --name s3-v6resolver-tcp.canary-r16i.invalid --qtype AAAA --tcp --timeout 4
DOH1="$(docker exec "$B" cat /work/logs/doh-1.jsonl 2>/dev/null)"
check_contains "S3 IPv6 resolver reached the DoH fixture" "$DOH1" "s3-v6resolver-udp.canary-r16i.invalid"
SOCKS1="$(docker exec "$B" cat /work/logs/socks-a.jsonl 2>/dev/null)"
check_contains "S3 IPv6 resolver dial went to the exit as [fd00:77::20]:8443" "$SOCKS1" '"target":"[fd00:77::20]:8443"'
if docker exec "$B" grep -q "s3-v6resolver" /work/logs/direct-dns.log 2>/dev/null; then fail "S3 IPv6 resolver query leaked direct"; else pass "S3 IPv6 resolver zero direct canary"; fi

# Default path normalisation: '/' becomes /dns-query.
R7="$(rl config set dns.resolver 'https://172.31.77.20:8443/')"
GET7="$(rl config get)"
if printf '%s' "$GET7" | grep -q 'https://172.31.77.20:8443/dns-query'; then pass "S3 resolver root path normalized to /dns-query in config get"; else fail "S3 root path normalization: $GET7"; fi
for _ in $(seq 1 80); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done
probe_check "S3 default-path pooled query succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name s3-default-path.canary-r16i.invalid --qtype A --timeout 4
DOH1="$(docker exec "$B" cat /work/logs/doh-1.jsonl 2>/dev/null)"
check_contains "S3 default path is /dns-query" "$DOH1" '"path":"/dns-query"'

# Custom path is used verbatim.
R8="$(rl config set dns.resolver 'https://172.31.77.20:8443/custom-doh')"
for _ in $(seq 1 80); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done
probe_check "S3 custom-path pooled query succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name s3-custom-path.canary-r16i.invalid --qtype A --timeout 4
DOH1="$(docker exec "$B" cat /work/logs/doh-1.jsonl 2>/dev/null)"
check_contains "S3 custom path is used verbatim" "$DOH1" '"path":"/custom-doh"'

# Resolver change mid-flight: cancellation must be prompt and evidenced by
# the fixture abort, the slow query must hit the old resolver exactly once
# and never appear at the new resolver or the direct fixture.
rl config set dns.resolver 'https://172.31.77.20:8443/dns-query' >/dev/null 2>&1
for _ in $(seq 1 80); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done
SLOW_Q="slow.swap.canary-r16i.invalid"
( probe --server 203.0.113.53 --name "$SLOW_Q" --qtype A --timeout 6 > "$WORK/slow.out" 2>&1 ) &
SLOWJOB=$!
OLD_HIT=0
for _ in $(seq 1 50); do
  if docker exec "$B" sh -c "grep '\"event\":\"doh_query\"' /work/logs/doh-1.jsonl 2>/dev/null | grep -qF '\"name\":\"$SLOW_Q'" 2>/dev/null; then OLD_HIT=1; break; fi
  sleep 0.04
done
if [ "$OLD_HIT" = "1" ]; then pass "S3 in-flight slow query reached the old resolver before swap"; else fail "S3 in-flight slow query did not reach the old resolver before swap"; fi
rl config set dns.resolver 'https://172.31.77.20:8447/dns-query' >/dev/null 2>&1
wait $SLOWJOB || true
SLOWOUT="$(cat "$WORK/slow.out" 2>/dev/null)"
SLOW_OK="$(jval "$SLOWOUT" 'd.get("ok")')"
SLOW_RC="$(jval "$SLOWOUT" 'd.get("rcode","")')"
SLOW_MS="$(jval "$SLOWOUT" 'd.get("ms")')"
if [ "$SLOW_OK" = "True" ] && [ "$SLOW_RC" = "SERVFAIL" ]; then pass "S3 in-flight query fails closed with SERVFAIL during resolver swap"; else fail "S3 in-flight query during swap: $SLOWOUT"; fi
if [ -n "$SLOW_MS" ] && [ "$SLOW_MS" -le 1500 ]; then pass "S3 in-flight query cancelled promptly (${SLOW_MS}ms, well below 3500ms forwarder timeout)"; else fail "S3 in-flight query did not cancel promptly: $SLOWOUT"; fi
ABORT_LINE="$(docker exec "$B" sh -c "grep '\"event\":\"doh_slow_aborted\"' /work/logs/doh-1.jsonl 2>/dev/null | grep '$SLOW_Q' | head -1" 2>/dev/null)"
if [ -n "$ABORT_LINE" ]; then pass "S3 fixture observed client abort/close for the cancelled slow query"; else fail "S3 fixture saw no abort/close for the slow query"; fi
ABORT_MS="$(printf '%s' "$ABORT_LINE" | python3 -c 'import json,sys; s=sys.stdin.read().strip(); print(json.loads(s).get("elapsed_ms","") if s else "")' 2>/dev/null || true)"
if [ -n "$ABORT_MS" ] && [ "$ABORT_MS" -le 1500 ]; then pass "S3 fixture abort elapsed ${ABORT_MS}ms is bounded below forwarder timeout"; else fail "S3 fixture abort elapsed=$ABORT_MS (line=$ABORT_LINE)"; fi
OLD_COUNT="$(docker exec "$B" sh -c "grep '\"event\":\"doh_query\"' /work/logs/doh-1.jsonl 2>/dev/null | grep -cF '\"name\":\"$SLOW_Q'" 2>/dev/null | tr -d ' \r\n' || true)"
if [ "${OLD_COUNT:-0}" -eq 1 ]; then pass "S3 slow query hit the old resolver exactly once (no replay)"; else fail "S3 old resolver saw $OLD_COUNT copies of the slow query"; fi
NEW_SLOW="$(docker exec "$B" sh -c "grep -c '$SLOW_Q' /work/logs/doh-2.jsonl 2>/dev/null || true" | tr -d ' \r\n')"
if [ "${NEW_SLOW:-0}" -eq 0 ]; then pass "S3 slow query never appears in new resolver log (no replay)"; else fail "S3 new resolver saw $NEW_SLOW slow query copies"; fi
if docker exec "$B" grep -q "$SLOW_Q" /work/logs/direct-dns.log 2>/dev/null; then fail "S3 resolver swap slow query leaked direct"; else pass "S3 resolver swap slow query zero direct canary"; fi
{
  echo "--- slow probe ---"
  printf '%s\n' "$SLOWOUT"
  echo "--- old resolver doh-1 slow lines ---"
  docker exec "$B" sh -c "grep '$SLOW_Q' /work/logs/doh-1.jsonl 2>/dev/null || true"
  echo "--- new resolver doh-2 slow lines ---"
  docker exec "$B" sh -c "grep '$SLOW_Q' /work/logs/doh-2.jsonl 2>/dev/null || true"
} > "$EVID/05-slow-swap.txt"
for _ in $(seq 1 80); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done
probe_check "S3 new resolver serves the next query" NOERROR 203.0.113.201 --server 203.0.113.53 --name s3-new-resolver.canary-r16i.invalid --qtype A --timeout 4
DOH2="$(docker exec "$B" cat /work/logs/doh-2.jsonl 2>/dev/null)"
check_contains "S3 new resolver received the new query" "$DOH2" "s3-new-resolver.canary-r16i.invalid"
if docker exec "$B" grep -q "s3-new-resolver" /work/logs/doh-1.jsonl 2>/dev/null; then fail "S3 new query replayed to old resolver"; else pass "S3 old resolver received no new query"; fi
if docker exec "$B" grep -q "s3-new-resolver" /work/logs/direct-dns.log 2>/dev/null; then fail "S3 resolver change leaked direct"; else pass "S3 resolver change zero direct canary"; fi

# Exit selection change: old exit receives no further query; new exit sees TLS target only.
BEFORE_A="$(docker exec "$B" grep -c socks_connect /work/logs/socks-a.jsonl 2>/dev/null || true)"
rl pool select "$BID" >/dev/null 2>&1
for _ in $(seq 1 40); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done
probe_check "S3 query after exit selection change succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name s3-exit-beta.canary-r16i.invalid --qtype A --timeout 4
AFTER_A="$(docker exec "$B" grep -c socks_connect /work/logs/socks-a.jsonl 2>/dev/null || true)"
if [ "$BEFORE_A" = "$AFTER_A" ]; then pass "S3 old exit received no query after selection change"; else fail "S3 old exit connections changed $BEFORE_A->$AFTER_A after selection change"; fi
SOCKSB="$(docker exec "$B" cat /work/logs/socks-b.jsonl 2>/dev/null)"
check_contains "S3 new exit saw TLS target resolver:8447" "$SOCKSB" '"target":"172.31.77.20:8447"'
check_absent "S3 new exit saw no query name" "$SOCKSB" "s3-exit-beta"
rl pool select "$AID" >/dev/null 2>&1
for _ in $(seq 1 40); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done

# ---------------------------------------------------------------- scenario 4: failure matrix
log "scenario 4: fail-closed matrix"
set_resolver() { # url
  RL="$(rl config set dns.resolver "$1")"
  if [ "$(jval "$RL" 'd["ok"]')" != "True" ]; then fail "S4 config set resolver failed: $RL"; fi
  for _ in $(seq 1 100); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done
}
set_resolver https://172.31.77.20:8443/dns-query

# NXDOMAIN / NODATA pass-through without failure warning.
probe_check "S4 NXDOMAIN passes through" NXDOMAIN - --server 203.0.113.53 --name nx.canary-r16i.invalid --qtype A --timeout 4
probe_check "S4 NODATA passes through" NOERROR - --server 203.0.113.53 --name nodata.canary-r16i.invalid --qtype A --timeout 4
T="$(rl status)"
check_eq "S4 NXDOMAIN/NODATA keep path applied" "$T" 'd["data"]["dns"]["state"]' "applied"
if printf '%s' "$(jval "$T" '",".join(d["data"]["warnings"])')" | grep -q 'dns_pool_unavailable'; then fail "S4 NXDOMAIN/NODATA raised dns_pool_unavailable"; else pass "S4 NXDOMAIN/NODATA raise no failure warning"; fi

# Protocol/HTTP failures: malformed, mismatched, bad status/media-type.
for label in malformed wrongid wrongq status500 badtype; do
  probe_check "S4 $label response is rejected with SERVFAIL" SERVFAIL - --server 203.0.113.53 --name "$label.canary-r16i.invalid" --qtype A --timeout 4
done
T="$(rl status)"
check_eq "S4 protocol failure status actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
check_eq "S4 protocol failure status state=error" "$T" 'd["data"]["dns"]["state"]' "error"
if printf '%s' "$(jval "$T" '",".join(d["data"]["warnings"])')" | grep -q 'dns_pool_unavailable'; then pass "S4 protocol failure warns dns_pool_unavailable"; else fail "S4 protocol failure missing dns_pool_unavailable warning"; fi
if docker exec "$B" grep -Eq "(malformed|wrongid|wrongq|status500|badtype)" /work/logs/direct-dns.log 2>/dev/null; then fail "S4 protocol failures leaked direct"; else pass "S4 protocol failures zero direct canary"; fi
# no cache: badonce fails once then succeeds; every query reaches upstream.
probe_check "S4 badonce first attempt SERVFAIL (no cache)" SERVFAIL - --server 203.0.113.53 --name badonce.canary-r16i.invalid --qtype A --timeout 4
probe_check "S4 badonce second attempt succeeds (no stale failure)" NOERROR 203.0.113.201 --server 203.0.113.53 --name badonce.canary-r16i.invalid --qtype A --timeout 4
BONCE="$(docker exec "$B" grep -c '"behavior":"badonce"' /work/logs/doh-1.jsonl 2>/dev/null || true)"
if [ "${BONCE:-0}" -eq 2 ]; then pass "S4 repeated query hit upstream twice (no cache)"; else fail "S4 badonce upstream hits=$BONCE, want 2"; fi
probe_check "S4 duplicate success query first answer (no positive cache)" NOERROR 203.0.113.201 --server 203.0.113.53 --name nocache.canary-r16i.invalid --qtype A --timeout 4
probe_check "S4 duplicate success query second answer (no positive cache)" NOERROR 203.0.113.201 --server 203.0.113.53 --name nocache.canary-r16i.invalid --qtype A --timeout 4
NOCACHE="$(docker exec "$B" sh -c "grep '\"event\":\"doh_query\"' /work/logs/doh-1.jsonl 2>/dev/null | grep -cF '\"name\":\"nocache.canary-r16i.invalid'" 2>/dev/null | tr -d ' \r\n' || true)"
if [ "${NOCACHE:-0}" -eq 2 ]; then pass "S4 duplicate successful query hit upstream twice (no positive cache)"; else fail "S4 duplicate successful query upstream hits=$NOCACHE, want 2"; fi
if docker exec "$B" grep -q "nocache.canary-r16i.invalid" /work/logs/direct-dns.log 2>/dev/null; then fail "S4 duplicate successful query leaked direct"; else pass "S4 duplicate successful query zero direct canary"; fi

# Timeout is bounded and SERVFAILs without retry/other resolver.
set_resolver https://172.31.77.20:8443/dns-query
probe_check "S4 slow upstream times out to SERVFAIL" SERVFAIL - --server 203.0.113.53 --name slow.canary-r16i.invalid --qtype A --timeout 7
if docker exec "$B" grep -Eq "slow\.canary" /work/logs/direct-dns.log 2>/dev/null; then fail "S4 timeout leaked direct"; else pass "S4 timeout zero direct canary"; fi

# Wrong certificate / IP SAN fails closed with tls warning.
set_resolver https://172.31.77.20:8444/dns-query
probe_check "S4 wrong IP SAN certificate SERVFAIL" SERVFAIL - --server 203.0.113.53 --name s4-badtls.canary-r16i.invalid --qtype A --timeout 5
T="$(rl status)"
check_eq "S4 wrong SAN status actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
if printf '%s' "$(jval "$T" '",".join(d["data"]["warnings"])')" | grep -q 'dns_resolver_tls_invalid'; then pass "S4 wrong SAN warns dns_resolver_tls_invalid"; else fail "S4 wrong SAN warning: $(jval "$T" '\",\".join(d[\"data\"][\"warnings\"])')"; fi
if docker exec "$B" grep -q "s4-badtls" /work/logs/doh-wrong.jsonl 2>/dev/null; then fail "S4 wrong SAN reached DoH HTTP handler"; else pass "S4 wrong SAN rejected before HTTP exchange"; fi
if docker exec "$B" grep -Eq "s4-badtls" /work/logs/direct-dns.log 2>/dev/null; then fail "S4 wrong SAN leaked direct"; else pass "S4 wrong SAN zero direct canary"; fi

# GOAWAY / REFUSED_STREAM: single request attempt per query on one connection
# and SERVFAIL, with fixture HEADERS counts exposing any HTTP/2 replay.
set_resolver https://172.31.77.20:8445/dns-query
probe_check "S4 GOAWAY returns SERVFAIL" SERVFAIL - --server 203.0.113.53 --name s4-goaway.canary-r16i.invalid --qtype A --timeout 5
for _ in $(seq 1 30); do docker exec "$B" grep -q '"event":"doh_goaway_done"' /work/logs/doh-goaway.jsonl 2>/dev/null && break; sleep 0.1; done
GOAWAY_CONN="$(docker exec "$B" grep -c '"event":"doh_goaway_conn"' /work/logs/doh-goaway.jsonl 2>/dev/null || true)"
GOAWAY_REQ="$(docker exec "$B" grep -c '"event":"doh_goaway_request"' /work/logs/doh-goaway.jsonl 2>/dev/null || true)"
if [ "${GOAWAY_CONN:-0}" -eq 1 ] && [ "${GOAWAY_REQ:-0}" -eq 1 ]; then pass "S4 GOAWAY one connection and exactly one request attempt (no replay)"; else fail "S4 GOAWAY conn=$GOAWAY_CONN requests=$GOAWAY_REQ"; fi
set_resolver https://172.31.77.20:8446/dns-query
probe_check "S4 REFUSED_STREAM returns SERVFAIL" SERVFAIL - --server 203.0.113.53 --name s4-refused.canary-r16i.invalid --qtype A --timeout 5
for _ in $(seq 1 30); do docker exec "$B" grep -q '"event":"doh_refused_done"' /work/logs/doh-refused.jsonl 2>/dev/null && break; sleep 0.1; done
REF_CONN="$(docker exec "$B" grep -c '"event":"doh_refused_conn"' /work/logs/doh-refused.jsonl 2>/dev/null || true)"
REF_REQ="$(docker exec "$B" grep -c '"event":"doh_refused_request"' /work/logs/doh-refused.jsonl 2>/dev/null || true)"
REF_RST="$(docker exec "$B" grep -c '"event":"doh_refused_rst"' /work/logs/doh-refused.jsonl 2>/dev/null || true)"
if [ "${REF_CONN:-0}" -eq 1 ] && [ "${REF_REQ:-0}" -eq 1 ] && [ "${REF_RST:-0}" -eq 1 ]; then pass "S4 REFUSED_STREAM one connection, exactly one request attempt and one reset (no replay)"; else fail "S4 REFUSED_STREAM conn=$REF_CONN requests=$REF_REQ rst=$REF_RST"; fi
{
  echo "--- doh-goaway.jsonl ---"
  docker exec "$B" cat /work/logs/doh-goaway.jsonl 2>/dev/null || true
  echo "--- doh-refused.jsonl ---"
  docker exec "$B" cat /work/logs/doh-refused.jsonl 2>/dev/null || true
} > "$EVID/04-request-attempts.txt"
if docker exec "$B" grep -Eq "(s4-goaway|s4-refused)" /work/logs/direct-dns.log 2>/dev/null; then fail "S4 GOAWAY/REFUSED leaked direct"; else pass "S4 GOAWAY/REFUSED zero direct canary"; fi

# EDNS min(client,1232), TC, TCP retry.
set_resolver https://172.31.77.20:8443/dns-query
probe_check "S4 large TXT over UDP returns TC at EDNS cap" NOERROR TC --server 203.0.113.53 --name large.canary-r16i.invalid --qtype TXT --edns-size 4096 --timeout 4
probe_check "S4 TC retries over TCP and returns full TXT" NOERROR TXT_LARGE --server 203.0.113.53 --name large.canary-r16i.invalid --qtype TXT --edns-size 4096 --tcp-on-tc --timeout 4
probe_check "S4 medium TXT over UDP returns TC" NOERROR TC --server 203.0.113.53 --name medium.canary-r16i.invalid --qtype TXT --edns-size 4096 --timeout 4

# Exit without IPv6: IPv6 resolver fails closed, no fallback to another transport/resolver.
V4ADD="$(rl pool add 'socks5://172.31.77.20:1082#exit-v4only-r16i3.invalid')"
PLIST="$(rl pool list)"
VID="$(jval "$PLIST" 'next(r["id"] for r in d["data"]["records"] if r["port"]==1082)')"
if [ -n "$VID" ]; then rl pool select "$VID" >/dev/null 2>&1; else fail "S4 could not import IPv4-only exit"; fi
set_resolver https://[fd00:77::20]:8443/dns-query
probe_check "S4 IPv6 resolver via IPv4-only exit fails closed" SERVFAIL - --server 203.0.113.53 --name s4-exit4only.canary-r16i.invalid --qtype A --timeout 5
if docker exec "$B" grep -q socks_deny_ipv6 /work/logs/socks-v4only.jsonl 2>/dev/null; then pass "S4 IPv4-only exit refused the IPv6 resolver target"; else fail "S4 IPv4-only exit did not see the IPv6 target"; fi
if docker exec "$B" grep -Eq "s4-exit4only" /work/logs/direct-dns.log 2>/dev/null; then fail "S4 IPv6 exit failure leaked direct"; else pass "S4 IPv6 exit failure zero direct canary"; fi
rl pool select "$AID" >/dev/null 2>&1
set_resolver https://172.31.77.20:8443/dns-query

# Legacy fixture redirect returns the resolver's own canonical URL: under the
# follow-up contract that is a canonical visited loop, so it fails closed with
# the new fixed reason rather than the old pool-unavailable mapping.
set_resolver https://172.31.77.20:8443/dns-query
probe_check "S4 self-redirect loop is rejected SERVFAIL" SERVFAIL - --server 203.0.113.53 --name redir.canary-r16i.invalid --qtype A --timeout 4
T="$(rl status)"
check_eq "S4 redirect-invalid status actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
check_eq "S4 redirect-invalid status state=error" "$T" 'd["data"]["dns"]["state"]' "error"
check_eq "S4 redirect-invalid last_error" "$T" 'd["data"]["dns"]["last_error"]' "dns_resolver_redirect_invalid"
if printf '%s' "$(jval "$T" '",".join(d["data"]["warnings"])')" | grep -q 'dns_resolver_redirect_invalid'; then pass "S4 redirect-invalid warns dns_resolver_redirect_invalid"; else fail "S4 redirect-invalid missing warning"; fi
if printf '%s' "$(jval "$T" '",".join(d["data"]["warnings"])')" | grep -q 'dns_pool_unavailable'; then fail "S4 redirect-invalid downgraded to dns_pool_unavailable"; else pass "S4 redirect-invalid is not downgraded to pool unavailable"; fi
if docker exec "$B" grep -q "redir.canary" /work/logs/direct-dns.log 2>/dev/null; then fail "S4 redirect-invalid leaked direct"; else pass "S4 redirect-invalid zero direct canary"; fi

# Dead exit then empty pool: SERVFAIL, zero direct, honest status.
docker exec "$B" sh -c 'pkill -f "[f]ixture socks -addr :1080" || true; pkill -f "[f]ixture socks -addr :1081" || true'
sleep 0.4
probe_check "S4 dead exit SERVFAIL (fail closed)" SERVFAIL - --server 203.0.113.53 --name s4-deadexit.canary-r16i.invalid --qtype A --timeout 5
T="$(rl status)"
check_eq "S4 dead exit status actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
if docker exec "$B" grep -Eq "s4-deadexit" /work/logs/direct-dns.log 2>/dev/null; then fail "S4 dead exit leaked direct"; else pass "S4 dead exit zero direct canary"; fi
start_b_proc /work/fixture socks -addr :1080 -log /work/logs/socks-a.jsonl
start_b_proc /work/fixture socks -addr :1081 -log /work/logs/socks-b.jsonl
sleep 0.6
set_resolver https://172.31.77.20:8443/dns-query
probe_check "S4 recovered exit serves pooled DNS" NOERROR 203.0.113.201 --server 203.0.113.53 --name s4-recovered.canary-r16i.invalid --qtype A --timeout 4
rl pool remove "$AID" >/dev/null 2>&1
rl pool remove "$BID" >/dev/null 2>&1
rl pool remove "$VID" >/dev/null 2>&1
T="$(rl status)"
check_eq "S4 empty pool status actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
if printf '%s' "$(jval "$T" '",".join(d["data"]["warnings"])')" | grep -q 'dns_pool_unavailable'; then pass "S4 empty pool warns dns_pool_unavailable"; else fail "S4 empty pool missing warning"; fi
probe_check "S4 empty pool SERVFAIL" SERVFAIL - --server 203.0.113.53 --name s4-emptypool.canary-r16i.invalid --qtype A --timeout 4
if docker exec "$B" grep -Eq "s4-emptypool" /work/logs/direct-dns.log 2>/dev/null; then fail "S4 empty pool leaked direct"; else pass "S4 empty pool zero direct canary"; fi
# Re-import for the next scenarios.
rl import file /work/nodes.txt >/dev/null 2>&1
PLIST="$(rl pool list)"
AID="$(jval "$PLIST" 'next(r["id"] for r in d["data"]["records"] if r["port"]==1080)')"
BID="$(jval "$PLIST" 'next(r["id"] for r in d["data"]["records"] if r["port"]==1081)')"
rl pool select "$AID" >/dev/null 2>&1
set_resolver https://172.31.77.20:8443/dns-query
probe_check "S4 restored pool serves pooled DNS" NOERROR 203.0.113.201 --server 203.0.113.53 --name s4-restored.canary-r16i.invalid --qtype A --timeout 4

# ---------------------------------------------------------------- scenario 5: live lifecycle
log "scenario 5: live DNS swap, TUN off/on, engine crash, persisted resolver, adopt"
T0="$(rl status)"
UDP_BEFORE="$(jval "$T0" '[d["data"]["tun"].get(k) for k in ("udp","udp_mode","udp_desired","udp_state","udp_applied_route")]')"
LEASE0="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
RELAY0="$(jval "$LEASE0" 'd.get("dns_relay_target","")')"
OFF="$(rl dns off)"
check_eq "S5 live dns off desired=direct" "$OFF" 'd["data"]["dns"]["desired"]' "direct"
check_eq "S5 live dns off actual=direct" "$OFF" 'd["data"]["dns"]["actual"]' "direct"
check_eq "S5 live dns off state=off" "$OFF" 'd["data"]["dns"]["state"]' "off"
T1="$(rl status)"
check_eq "S5 dns off keeps TUN on" "$T1" 'd["data"]["tun"]["state"]' "on"
check_eq "S5 dns off mirrors status.tun.dns=direct" "$T1" 'd["data"]["tun"]["dns"]' "direct"
UDP_AFTER="$(jval "$T1" '[d["data"]["tun"].get(k) for k in ("udp","udp_mode","udp_desired","udp_state","udp_applied_route")]')"
if [ "$UDP_BEFORE" = "$UDP_AFTER" ]; then pass "S5 tun.configure DNS swap preserved UDP route/dead-route state"; else fail "S5 UDP state changed across DNS swap: before=$UDP_BEFORE after=$UDP_AFTER"; fi
LEASE1="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
check_eq "S5 live dns off lease desired=on" "$LEASE1" 'd["desired"]' "on"
check_eq "S5 live dns off lease dns_mode=direct" "$LEASE1" 'd.get("dns_mode","")' "direct"
RELAY1="$(jval "$LEASE1" 'd.get("dns_relay_target","")')"
if [ -n "$RELAY1" ] && [ "$RELAY1" = "$RELAY0" ]; then pass "S5 relay socket stayed bound for the core lifetime"; else fail "S5 relay target changed/lost on dns off: before=$RELAY0 after=$RELAY1"; fi
probe_check "S5 live dns off restores phase-one direct DNS" NOERROR 203.0.113.201 --server 203.0.113.53 --name s5-off-direct.canary-r16i.invalid --qtype A --timeout 4
if docker exec "$B" grep -q "s5-off-direct" /work/logs/direct-dns.log 2>/dev/null; then pass "S5 direct resolver saw the post-off query"; else fail "S5 post-off query did not reach direct DNS"; fi
if docker exec "$B" grep -q "s5-off-direct" /work/logs/doh-1.jsonl 2>/dev/null; then fail "S5 post-off query reached DoH"; else pass "S5 post-off query made zero DoH query"; fi
if [ -n "$RELAY1" ]; then
  probe_check "S5 relay remains inert after live dns off" NONE - --server "${RELAY1%%:*}" --port "${RELAY1##*:}" --name s5-relay-off.canary-r16i.invalid --qtype A --timeout 2
fi
ON2="$(rl dns on)"
RC=$?
if [ "$RC" -eq 0 ]; then pass "S5 live dns on exits 0"; else fail "S5 live dns on failed: $ON2"; fi
for _ in $(seq 1 100); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done
check_eq "S5 live dns on applied" "$T" 'd["data"]["dns"]["state"]' "applied"
probe_check "S5 live dns on re-applies pooled DNS" NOERROR 203.0.113.201 --server 203.0.113.53 --name s5-on-live.canary-r16i.invalid --qtype A --timeout 4
if docker exec "$B" grep -q "s5-on-live" /work/logs/direct-dns.log 2>/dev/null; then fail "S5 re-enabled pool query leaked direct"; else pass "S5 re-enabled pool query zero direct canary"; fi

# TUN off with DNS wish pool: direct mapping, no listener, then TUN on applies pool without a direct window.
TUNOFF="$(rl tun off)"
RC=$?
if [ "$RC" -eq 0 ]; then pass "S5 tun off with dns wish exits 0"; else fail "S5 tun off failed: $TUNOFF"; fi
sleep 0.5
T="$(rl status)"
check_eq "S5 TUN off state=off" "$T" 'd["data"]["tun"]["state"]' "off"
check_eq "S5 TUN off desired dns stays pool" "$T" 'd["data"]["dns"]["desired"]' "pool"
check_eq "S5 TUN off actual=direct" "$T" 'd["data"]["dns"]["actual"]' "direct"
check_eq "S5 TUN off dns state=off" "$T" 'd["data"]["dns"]["state"]' "off"
check_contains "S5 TUN off warns dns_pool_requires_tun" "$(jval "$T" '",".join(d["data"]["warnings"])')" "dns_pool_requires_tun"
no_dns_serving_listeners "S5 no DNS forwarder/listener UDP or TCP after TUN off"
if [ "$(docker exec "$A" sha256sum /etc/resolv.conf | awk '{print $1}')" = "$RESOLV_BASE" ]; then pass "S5 /etc/resolv.conf unchanged after TUN off"; else fail "S5 /etc/resolv.conf changed"; fi
# leave no stale helper socket semantics; start fresh helper as socket activation would.
if ! docker exec "$A" test -S /run/routelatch-tun/control.sock; then start_helper || die "helper restart failed after TUN off"; fi
TUNON2="$(rl tun on)"
RC=$?
if [ "$RC" -eq 0 ]; then pass "S5 tun on after off exits 0"; else fail "S5 tun on after off failed: $TUNON2"; fi
for _ in $(seq 1 100); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done
check_eq "S5 TUN on re-applies pool applied" "$T" 'd["data"]["dns"]["state"]' "applied"
LEASE2="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
check_eq "S5 tun enable fresh lease token on-pool" "$LEASE2" 'd["desired"]' "on-pool"
probe_check "S5 pooled DNS after TUN off/on" NOERROR 203.0.113.201 --server 203.0.113.53 --name s5-reon.canary-r16i.invalid --qtype A --timeout 4
if docker exec "$B" grep -q "s5-reon" /work/logs/direct-dns.log 2>/dev/null; then fail "S5 TUN off/on pool query leaked direct"; else pass "S5 TUN off/on pool query zero direct canary"; fi

# Engine crash while TUN stays up: no fake SERVFAIL from relay, timeout/failure, zero direct.
EOLD="$(engine_pid)"
stop_engine
sleep 0.3
if docker exec "$A" ip link show rl-tun0 >/dev/null 2>&1; then pass "S5 engine crash leaves TUN link up"; else fail "S5 engine crash removed TUN link"; fi
probe_check "S5 engine crash gives timeout/failure (no fake SERVFAIL)" NONE - --server 203.0.113.53 --name s5-enginecrash.canary-r16i.invalid --qtype A --timeout 3
if docker exec "$B" grep -q "s5-enginecrash" /work/logs/direct-dns.log 2>/dev/null; then fail "S5 engine crash leaked direct"; else pass "S5 engine crash zero direct canary"; fi
LEASE3="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
check_eq "S5 engine crash preserves on-pool lease" "$LEASE3" 'd["desired"]' "on-pool"
start_engine || die "engine did not restart after crash"
for _ in $(seq 1 100); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.15; done
check_eq "S5 engine restart reconciles pool path" "$T" 'd["data"]["dns"]["state"]' "applied"
probe_check "S5 pooled DNS after engine restart" NOERROR 203.0.113.201 --server 203.0.113.53 --name s5-engine-recovered.canary-r16i.invalid --qtype A --timeout 4

# Persisted missing/invalid resolver with desired=pool and active TUN: SERVFAIL, zero direct, status error.
edit_config_dns() { # resolver url [optional server-name; "" clears]
  docker exec "$A" setpriv --reuid=1000 --regid=1000 --clear-groups python3 -c '
import json, sys
p = "/work/a-data/config.json"
d = json.load(open(p))
d["dns_via_pool"] = True
d["dns_resolver"] = sys.argv[1]
if len(sys.argv) > 2:
    d["dns_resolver_server_name"] = sys.argv[2]
open(p, "w").write(json.dumps(d, indent=2) + "\n")
' "$@"
}
stop_engine
edit_config_dns ""
start_engine || die "engine did not start with missing resolver"
T="$(rl status)"
check_eq "S5 persisted missing resolver desired=pool" "$T" 'd["data"]["dns"]["desired"]' "pool"
check_eq "S5 persisted missing resolver actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
check_eq "S5 persisted missing resolver state=error" "$T" 'd["data"]["dns"]["state"]' "error"
check_eq "S5 persisted missing resolver enum=missing" "$T" 'd["data"]["dns"]["resolver"]' "missing"
check_contains "S5 persisted missing resolver warning" "$(jval "$T" '",".join(d["data"]["warnings"])')" "dns_resolver_missing"
check_eq "S5 persisted missing resolver last_error" "$T" 'd["data"]["dns"]["last_error"]' "dns_resolver_missing"
check_eq "S5 persisted missing resolver tun mirror=unavailable" "$T" 'd["data"]["tun"]["dns"]' "unavailable"
probe_check "S5 missing resolver gives SERVFAIL on pool rule" SERVFAIL - --server 203.0.113.53 --name s5-missing-resolver.canary-r16i.invalid --qtype A --timeout 4
if docker exec "$B" grep -q "s5-missing-resolver" /work/logs/direct-dns.log 2>/dev/null; then fail "S5 missing resolver leaked direct"; else pass "S5 missing resolver zero direct canary"; fi
stop_engine
edit_config_dns "https://localhost/dns-query"
start_engine || die "engine did not start with invalid resolver"
T="$(rl status)"
check_eq "S5 persisted invalid resolver actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
check_eq "S5 persisted invalid resolver state=error" "$T" 'd["data"]["dns"]["state"]' "error"
check_eq "S5 persisted invalid resolver enum=invalid" "$T" 'd["data"]["dns"]["resolver"]' "invalid"
check_contains "S5 persisted invalid resolver warning" "$(jval "$T" '",".join(d["data"]["warnings"])')" "dns_resolver_invalid"
probe_check "S5 invalid resolver gives SERVFAIL on pool rule" SERVFAIL - --server 203.0.113.53 --name s5-invalid-resolver.canary-r16i.invalid --qtype A --timeout 4
if docker exec "$B" grep -q "s5-invalid-resolver" /work/logs/direct-dns.log 2>/dev/null; then fail "S5 invalid resolver leaked direct"; else pass "S5 invalid resolver zero direct canary"; fi
# Persisted invalid server-name override with a valid IP resolver fails closed
# as dns_resolver_invalid and never reverts to IP-SAN/no-SNI.
stop_engine
edit_config_dns "https://172.31.77.20:8443/dns-query" "bad_name.example"
start_engine || die "engine did not start with persisted invalid server-name pair"
T="$(rl status)"
check_eq "S5 persisted invalid server-name pair actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
check_eq "S5 persisted invalid server-name pair state=error" "$T" 'd["data"]["dns"]["state"]' "error"
check_eq "S5 persisted invalid server-name pair enum=invalid" "$T" 'd["data"]["dns"]["resolver"]' "invalid"
check_contains "S5 persisted invalid server-name pair warning" "$(jval "$T" '",".join(d["data"]["warnings"])')" "dns_resolver_invalid"
probe_check "S5 invalid server-name pair gives SERVFAIL" SERVFAIL - --server 203.0.113.53 --name s5-invalid-sn.canary-r16i.invalid --qtype A --timeout 4
if docker exec "$B" grep -q "s5-invalid-sn" /work/logs/direct-dns.log 2>/dev/null; then fail "S5 invalid server-name pair leaked direct"; else pass "S5 invalid server-name pair zero direct canary"; fi
check_absent "S5 status hides persisted invalid server-name value" "$T" "bad_name.example"
stop_engine
edit_config_dns "https://172.31.77.20:8443/dns-query" ""
start_engine || die "engine did not restart with valid resolver"
for _ in $(seq 1 100); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.15; done
check_eq "S5 valid resolver restored applied" "$T" 'd["data"]["dns"]["state"]' "applied"
probe_check "S5 valid resolver serves pooled DNS" NOERROR 203.0.113.201 --server 203.0.113.53 --name s5-valid-restored.canary-r16i.invalid --qtype A --timeout 4

# TUN service restart/adopt: fresh relay bind, stale engine target fail-closed, then engine ready.
LEASE_PRE="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
RELAY_PRE="$(jval "$LEASE_PRE" 'd.get("dns_relay_target","")')"
FWD_PRE="$(jval "$LEASE_PRE" 'd.get("dns_forwarder_target","")')"
stop_engine
HPID="$(helper_pid)"
docker exec "$A" sh -c "kill -9 $HPID 2>/dev/null || true"
for _ in $(seq 1 50); do docker exec "$A" sh -c "kill -0 $HPID 2>/dev/null" || break; sleep 0.1; done
sleep 0.2
if docker exec "$A" ip link show rl-tun0 >/dev/null 2>&1; then fail "S5 killed helper left link"; else pass "S5 killed helper removed link"; fi
# Probe bound to rl-tun0 runs from before adopt through the lease rebuild,
# the dead-engine-target fail-closed window and the ready pool path: it must
# fail closed or be answered via pool, never reach the direct fixture.
start_transition_probe s5-adopt
sleep 0.1
if ! start_helper; then fail "S5 helper did not restart for adopt"; fi
for _ in $(seq 1 80); do docker exec "$A" ip link show rl-tun0 >/dev/null 2>&1 && break; sleep 0.1; done
if docker exec "$A" ip link show rl-tun0 >/dev/null 2>&1; then pass "S5 restarted helper adopted the pool lease"; else fail "S5 restarted helper did not adopt lease"; fi
LEASE_ADOPT="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
check_eq "S5 adopted lease keeps on-pool" "$LEASE_ADOPT" 'd["desired"]' "on-pool"
check_eq "S5 adopted lease keeps dns_mode=pool" "$LEASE_ADOPT" 'd.get("dns_mode","")' "pool"
RELAY_ADOPT="$(jval "$LEASE_ADOPT" 'd.get("dns_relay_target","")')"
FWD_ADOPT="$(jval "$LEASE_ADOPT" 'd.get("dns_forwarder_target","")')"
if [ -n "$RELAY_ADOPT" ] && [ "$RELAY_ADOPT" != "$RELAY_PRE" ]; then pass "S5 adopt rebound the relay to a fresh loopback target"; else fail "S5 adopt relay target not rebound: pre=$RELAY_PRE adopt=$RELAY_ADOPT"; fi
if [ "$FWD_ADOPT" = "$FWD_PRE" ]; then pass "S5 adopted lease retains the (now dead) engine target"; else fail "S5 adopt forwarder target changed unexpectedly: pre=$FWD_PRE adopt=$FWD_ADOPT"; fi
probe_check "S5 adopt with dead engine target fails closed" NONE - --server 203.0.113.53 --name s5-adopt-dead.canary-r16i.invalid --qtype A --timeout 3
if docker exec "$B" grep -q "s5-adopt-dead" /work/logs/direct-dns.log 2>/dev/null; then fail "S5 adopt dead target leaked direct"; else pass "S5 adopt dead target zero direct canary"; fi
start_engine || die "engine did not restart after helper adopt"
for _ in $(seq 1 100); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.15; done
check_eq "S5 engine ready after adopt applies pool" "$T" 'd["data"]["dns"]["state"]' "applied"
probe_check "S5 pooled DNS after adopt + engine ready" NOERROR 203.0.113.201 --server 203.0.113.53 --name s5-adopt-ready.canary-r16i.invalid --qtype A --timeout 4
sleep 0.2
stop_transition_probe s5-adopt
check_transition_window s5-adopt "S5 concurrent query started before lease adopt entered TUN and failed closed or used the pool"
if docker exec "$B" grep -q "s5-adopt-" /work/logs/direct-dns.log 2>/dev/null; then fail "S5 lease adopt transition query leaked direct"; else pass "S5 zero direct canary across the lease adopt transition window"; fi
if docker exec "$B" grep -q "s5-adopt-ready" /work/logs/direct-dns.log 2>/dev/null; then fail "S5 adopt-ready query leaked direct"; else pass "S5 adopt-ready query zero direct canary"; fi

# ---------------------------------------------------------------- scenario 6: policy, D13, warnings, mode mapping
log "scenario 6: policy modes, udp_mode independence, D13 non-DNS connection, warnings"
ensure_pool_on() {
  for _ in $(seq 1 100); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && return 0; sleep 0.1; done
  return 1
}
# DNS-only switch does not bump PolicyVersion.
PV_DNS="$(jval "$(rl status)" 'd["data"]["policy_version"]')"
rl dns off >/dev/null 2>&1
check_eq "S6 dns off does not bump PolicyVersion" "$(rl status)" 'd["data"]["policy_version"]' "$PV_DNS"
rl dns on >/dev/null 2>&1
if ensure_pool_on; then pass "S6 dns on live re-applies pool"; else fail "S6 dns on live did not apply"; fi
check_eq "S6 dns on does not bump PolicyVersion" "$(rl status)" 'd["data"]["policy_version"]' "$PV_DNS"

# Non-DNS connection remains untouched across a DNS-only resolver change.
cat >"$WORK/hold_echo.py" <<'PY'
#!/usr/bin/env python3
import json, os, socket, struct, subprocess, sys
def socks_connect(host, port):
    s = socket.create_connection(("127.0.0.1", 8318), timeout=5)
    s.sendall(b"\x05\x01\x00")
    if s.recv(2) != b"\x05\x00":
        raise RuntimeError("socks greeting failed")
    ip = socket.inet_aton(host)
    s.sendall(b"\x05\x01\x00\x01" + ip + struct.pack("!H", port))
    rep = s.recv(10)
    if not rep or rep[1] != 0:
        raise RuntimeError("socks connect failed: %r" % rep)
    return s
env = os.environ.copy()
env["HOME"] = "/work/a-home"
env["XDG_CONFIG_HOME"] = "/work/a-xdg/config"
env["XDG_STATE_HOME"] = "/work/a-xdg/state"
env["XDG_RUNTIME_DIR"] = "/work/a-xdg/run"
env["TMPDIR"] = "/work/a-tmp"
s = socks_connect("172.31.77.20", 9000)
s.settimeout(5)
s.sendall(b"before-dns-change")
if s.recv(64) != b"before-dns-change":
    raise SystemExit("before echo mismatch")
cmd = ["/usr/local/bin/routelatch", "--json", "--data-dir", "/work/a-data", "config", "set", "dns.resolver", "https://172.31.77.20:8447/dns-query"]
r = subprocess.run(cmd, env=env, capture_output=True, text=True, timeout=20)
if r.returncode != 0:
    raise SystemExit("resolver change failed: " + r.stdout + r.stderr)
s.sendall(b"after-dns-change")
if s.recv(64) != b"after-dns-change":
    raise SystemExit("connection broke across DNS-only resolver change")
print(json.dumps({"ok": True, "non_dns_echo": "preserved"}))
PY
chmod +x "$WORK/hold_echo.py"
HE="$(docker exec "$A" setpriv --reuid=1000 --regid=1000 --clear-groups env HOME=/work/a-home python3 /work/hold_echo.py 2>&1)"
if printf '%s' "$HE" | grep -q '"ok": true'; then pass "S6 non-DNS connection untouched across DNS-only resolver change"; else fail "S6 non-DNS connection changed: $HE"; fi
rl config set dns.resolver https://172.31.77.20:8443/dns-query >/dev/null 2>&1
ensure_pool_on || fail "S6 pool not applied after restoring resolver"

# Modes: targeted -> all-proxy -> all-direct -> stopped.
rl mode all-proxy >/dev/null 2>&1
sleep 0.3
T="$(rl status)"
check_eq "S6 all-proxy mode active" "$T" 'd["data"]["mode"]' "all-proxy"
check_eq "S6 all-proxy keeps dns applied" "$T" 'd["data"]["dns"]["state"]' "applied"
if printf '%s' "$(jval "$T" '",".join(d["data"]["warnings"])')" | grep -q 'dns_pool_unapproved_visible'; then fail "S6 all-proxy kept targeted DNS warning"; else pass "S6 all-proxy drops targeted DNS warning"; fi
probe_check "S6 pool DNS works in all-proxy" NOERROR 203.0.113.201 --server 203.0.113.53 --name s6-allproxy.canary-r16i.invalid --qtype A --timeout 4
if docker exec "$B" grep -q "s6-allproxy" /work/logs/direct-dns.log 2>/dev/null; then fail "S6 all-proxy DNS leaked direct"; else pass "S6 all-proxy zero direct canary"; fi
rl mode all-direct >/dev/null 2>&1
sleep 0.3
T="$(rl status)"
check_eq "S6 all-direct mode active" "$T" 'd["data"]["mode"]' "all-direct"
check_eq "S6 all-direct keeps dns applied" "$T" 'd["data"]["dns"]["state"]' "applied"
check_contains "S6 all-direct warns dns_pool_all_direct" "$(jval "$T" '",".join(d["data"]["warnings"])')" "dns_pool_all_direct"
probe_check "S6 pool DNS works in all-direct" NOERROR 203.0.113.201 --server 203.0.113.53 --name s6-alldirect.canary-r16i.invalid --qtype A --timeout 4
if docker exec "$B" grep -q "s6-alldirect" /work/logs/direct-dns.log 2>/dev/null; then fail "S6 all-direct DNS leaked direct"; else pass "S6 all-direct zero direct canary"; fi
# all-direct with no usable exit fails closed.
docker exec "$B" sh -c 'pkill -f "[f]ixture socks -addr :1080" || true; pkill -f "[f]ixture socks -addr :1081" || true'
sleep 0.3
probe_check "S6 all-direct without usable exit fails closed" SERVFAIL - --server 203.0.113.53 --name s6-alldirect-nopool.canary-r16i.invalid --qtype A --timeout 5
if docker exec "$B" grep -q "s6-alldirect-nopool" /work/logs/direct-dns.log 2>/dev/null; then fail "S6 all-direct no-pool leaked direct"; else pass "S6 all-direct no-pool zero direct canary"; fi
start_b_proc /work/fixture socks -addr :1080 -log /work/logs/socks-a.jsonl
start_b_proc /work/fixture socks -addr :1081 -log /work/logs/socks-b.jsonl
sleep 0.8
rl dns off >/dev/null 2>&1
sleep 0.2
rl dns on >/dev/null 2>&1
ensure_pool_on || fail "S6 pool not restored after all-direct no-pool"

# udp_mode independence: DNS never uses SOCKS UDP ASSOCIATE.
for um in off on-block on-fallback; do
  rl udp mode "$um" >/dev/null 2>&1
  sleep 0.2
  T="$(rl status)"
  check_eq "S6 udp_mode=$um status shows configured wish" "$T" 'd["data"]["udp_mode"]' "$um"
  check_eq "S6 udp_mode=$um keeps DNS pool applied" "$T" 'd["data"]["dns"]["state"]' "applied"
  probe_check "S6 DNS works independently of udp_mode=$um" NOERROR 203.0.113.201 --server 203.0.113.53 --name "s6-udp-$um.canary-r16i.invalid" --qtype A --timeout 4
done
if docker exec "$B" sh -c 'grep -Eq "socks_unsupported_cmd|\"cmd\":3" /work/logs/socks-a.jsonl /work/logs/socks-b.jsonl 2>/dev/null'; then fail "S6 DNS/53 opened a SOCKS UDP ASSOCIATE"; else pass "S6 DNS used zero SOCKS UDP ASSOCIATE across udp_mode changes"; fi
rl udp mode on-block >/dev/null 2>&1
sleep 0.2

# Warning placement: dns status returns top-level warnings and no status.dns.warnings.
D6="$(rl dns status)"
check_eq "S6 dns status payload has no inner warnings field" "$D6" '"warnings" in d["data"]["dns"]' "False"
check_eq "S6 dns status has top-level warnings array" "$D6" 'isinstance(d["data"].get("warnings"), list)' "True"

# stopped mode: no capture/listener, pinned mapping desired=pool actual=direct state=off.
rl mode stopped >/dev/null 2>&1
sleep 0.6
# The installed helper exits after disable and is socket-activated; emulate the
# next status request waking a fresh helper that adopts the off lease.
if ! docker exec "$A" test -S /run/routelatch-tun/control.sock; then start_helper || true; sleep 0.2; fi
T="$(rl status)"
check_eq "S6 stopped mode active" "$T" 'd["data"]["mode"]' "stopped"
check_eq "S6 stopped TUN off" "$T" 'd["data"]["tun"]["state"]' "off"
check_eq "S6 stopped dns desired stays pool" "$T" 'd["data"]["dns"]["desired"]' "pool"
check_eq "S6 stopped dns actual=direct" "$T" 'd["data"]["dns"]["actual"]' "direct"
check_eq "S6 stopped dns state=off" "$T" 'd["data"]["dns"]["state"]' "off"
check_contains "S6 stopped warns dns_pool_requires_tun" "$(jval "$T" '",".join(d["data"]["warnings"])')" "dns_pool_requires_tun"
if docker exec "$A" ip link show rl-tun0 >/dev/null 2>&1; then fail "S6 stopped left TUN link"; else pass "S6 stopped removed TUN link"; fi
no_dns_serving_listeners "S6 stopped has no DNS forwarder/listener UDP or TCP"
probe_check "S6 stopped does not capture DNS (direct phase-one)" NOERROR 203.0.113.201 --server 203.0.113.53 --name s6-stopped.canary-r16i.invalid --qtype A --timeout 3
if docker exec "$B" grep -q "s6-stopped" /work/logs/direct-dns.log 2>/dev/null; then pass "S6 stopped DNS goes direct (no capture)"; else fail "S6 stopped DNS did not reach direct resolver"; fi
# A process that entered stopped needs a restart; a fresh process may leave
# stored stopped mode once (docs/contracts.md §2.7).
stop_engine
start_engine || die "engine did not restart after stopped"
LEAVE="$(rl mode all-proxy)"
RC=$?
if [ "$RC" -eq 0 ]; then pass "S6 fresh process leaves stopped mode"; else fail "S6 leaving stopped mode failed: $LEAVE"; fi
sleep 0.4
T="$(rl status)"
if [ "$(jval "$T" 'd["data"]["tun"]["state"]')" != "on" ]; then
  if ! docker exec "$A" test -S /run/routelatch-tun/control.sock; then start_helper || die "helper restart after stopped failed"; fi
  rl tun on >/dev/null 2>&1
  sleep 0.5
fi
if ensure_pool_on; then pass "S6 pool re-applied after leaving stopped"; else fail "S6 pool not applied after leaving stopped"; fi

# ---------------------------------------------------------------- scenario 7: D21 and State-only backup/restore
log "scenario 7: D21 canary scan and State-only backup/restore"
T="$(rl status)"
check_eq "S7 log_level is none" "$(rl config get)" 'd["data"]["values"]["log_level"]' "none"
CANARY_Q="ip249.canary-r16i.invalid"
CANARY_A="203.0.113.249"
RESOLVER_URL="https://172.31.77.20:8443/dns-query"
EXIT_NAME="exit-alpha-r16i3.invalid"
probe_check "S7 canary query through the pool resolves" NOERROR "$CANARY_A" --server 203.0.113.53 --name "$CANARY_Q" --qtype A --timeout 4
S7="$(rl status)"
D7="$(rl dns status)"
TUN7="$(rl tun status)"
DOC7="$(rl doctor)"
DIAG7="$(rl diagnose 127.0.0.1:8317)"
printf '%s\n' "$S7" >"$WORK/s7-status.json"
printf '%s\n' "$D7" >"$WORK/s7-dns-status.json"
printf '%s\n' "$TUN7" >"$WORK/s7-tun-status.json"
printf '%s\n' "$DOC7" >"$WORK/s7-doctor.json"
printf '%s\n' "$DIAG7" >"$WORK/s7-diagnose.json"
LOG7="$(docker exec "$A" cat /work/a-data/log/routelatch.log 2>/dev/null || true)"
HELPERLOG="$(docker exec "$A" cat /work/a-logs/helper.log 2>/dev/null || true)"
ENGINELOG="$(docker exec "$A" cat /work/a-logs/engine.log 2>/dev/null || true)"
LEASE7="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
STATE7="$(docker exec "$A" cat /work/a-data/state.json 2>/dev/null)"
for label in status dns_status tun_status doctor diagnose helper_log engine_log relay_lease logfile; do
  case "$label" in
    status) text="$S7";; dns_status) text="$D7";; tun_status) text="$TUN7";; doctor) text="$DOC7";;
    diagnose) text="$DIAG7";; helper_log) text="$HELPERLOG";; engine_log) text="$ENGINELOG";;
    relay_lease) text="$LEASE7";; logfile) text="$LOG7";;
  esac
  check_absent "S7 D21 $label has no query name" "$text" "$CANARY_Q"
  check_absent "S7 D21 $label has no answer IP" "$text" "$CANARY_A"
  check_absent "S7 D21 $label has no resolver URL" "$text" "$RESOLVER_URL"
  check_absent "S7 D21 $label has no exit display name" "$text" "$EXIT_NAME"
done
check_absent "S7 D21 state.json has no query name" "$STATE7" "$CANARY_Q"
check_absent "S7 D21 state.json has no answer IP" "$STATE7" "$CANARY_A"
check_absent "S7 D21 state.json has no resolver URL" "$STATE7" "$RESOLVER_URL"
check_absent "S7 D21 lease has no resolver URL" "$LEASE7" "172.31.77.20:8443"
check_eq "S7 state scan target is non-empty schema-2 state" "$STATE7" 'd.get("schema_version")' "2"
check_eq "S7 lease scan target is a real on-pool lease" "$LEASE7" 'd["desired"]' "on-pool"
if [ -n "$HELPERLOG" ]; then pass "S7 helper log scan target is non-empty"; else fail "S7 helper log scan target is empty"; fi
if [ -n "$ENGINELOG" ]; then pass "S7 engine log scan target is non-empty"; else fail "S7 engine log scan target is empty"; fi
if docker exec "$A" test -f /work/a-data/log/routelatch.log; then pass "S7 logLevel none log file exists and is empty (no query metadata)"; else fail "S7 logLevel none log file is missing"; fi
if [ -z "$LOG7" ]; then pass "S7 logLevel none log content is empty (no query metadata)"; else fail "S7 log file not empty at logLevel none: ${#LOG7} bytes"; fi
# S7 stays at log_level=none by design; non-empty log redaction is covered in S10 at info.

# Backup covers State only; Config (resolver/switch) is untouched by backup+restore.
CFG_BEFORE="$(docker exec "$A" cat /work/a-data/config.json)"
BK="$(rl backup)"
BKPATH="$(jval "$BK" 'd["data"]["ref"]["path"]')"
if [ -n "$BKPATH" ]; then pass "S7 backup produced a path"; else fail "S7 backup failed: $BK"; fi
BKRAW="$(docker exec "$A" cat "$BKPATH" 2>/dev/null)"
check_absent "S7 backup has no query name" "$BKRAW" "$CANARY_Q"
check_absent "S7 backup has no answer IP" "$BKRAW" "$CANARY_A"
check_absent "S7 backup has no resolver URL" "$BKRAW" "$RESOLVER_URL"
check_absent "S7 backup has no DNS config keys" "$BKRAW" '"dns_resolver"'
check_absent "S7 backup has no DNS server-name key" "$BKRAW" '"dns_resolver_server_name"'
check_absent "S7 backup has no DNS switch key" "$BKRAW" '"dns_via_pool"'
CFG_AFTER_BK="$(docker exec "$A" cat /work/a-data/config.json)"
if [ "$CFG_BEFORE" = "$CFG_AFTER_BK" ]; then pass "S7 backup left Config untouched"; else fail "S7 backup changed Config"; fi
# Change Config explicitly (live resolver change), then restore State-only backup.
NEWRES="https://172.31.77.20:8447/dns-query"
rl config set dns.resolver "$NEWRES" >/dev/null 2>&1
for _ in $(seq 1 80); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done
CFG_CHANGED="$(docker exec "$A" cat /work/a-data/config.json)"
if printf '%s' "$CFG_CHANGED" | grep -qF "$NEWRES"; then pass "S7 config changed before restore"; else fail "S7 resolver change not persisted"; fi
RS="$(rl restore "$BKPATH")"
RC=$?
if [ "$RC" -eq 0 ]; then pass "S7 restore exits 0"; else fail "S7 restore failed: $RS"; fi
CFG_AFTER_RS="$(docker exec "$A" cat /work/a-data/config.json)"
if [ "$CFG_CHANGED" = "$CFG_AFTER_RS" ]; then pass "S7 restore left Config (resolver/switch) untouched"; else fail "S7 restore changed Config"; fi
if printf '%s' "$CFG_AFTER_RS" | grep -qF "$NEWRES"; then pass "S7 restore kept the changed resolver in Config"; else fail "S7 restore lost resolver in Config"; fi
# DNS path still uses the live Config resolver after State-only restore.
for _ in $(seq 1 100); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.1; done
probe_check "S7 post-restore query still uses pool DNS" NOERROR 203.0.113.201 --server 203.0.113.53 --name s7-postrestore.canary-r16i.invalid --qtype A --timeout 4
if docker exec "$B" grep -q "s7-postrestore" /work/logs/doh-2.jsonl 2>/dev/null; then pass "S7 post-restore query used the unchanged Config resolver"; else fail "S7 post-restore query did not use the Config resolver"; fi
rl config set dns.resolver "$RESOLVER_URL" >/dev/null 2>&1
ensure_pool_on || fail "S7 pool not applied after restoring resolver"

# ---------------------------------------------------------------- scenario 10: follow-up runtime proof
log "scenario 10: follow-up hostname resolver, server-name override and bounded redirects"
LOGSET="$(rl config set log_level info)"
if [ "$(jval "$LOGSET" 'd["ok"]')" = "True" ]; then pass "S10 log_level info enabled for non-empty D21 log scan"; else fail "S10 log_level info failed: $LOGSET"; fi
cat >"$WORK/followup_check.py" <<'PY'
#!/usr/bin/env python3
import json, sys

def load(path, offset=0):
    out = []
    try:
        with open(path) as f:
            for lineno, raw in enumerate(f):
                if lineno < offset:
                    continue
                raw = raw.strip()
                if not raw:
                    continue
                try:
                    out.append(json.loads(raw))
                except Exception:
                    pass
    except FileNotFoundError:
        pass
    return out

mode = sys.argv[1]
def norm_name(value):
    return value.rstrip(".") if isinstance(value, str) else value
if mode == "doh":
    log, q = sys.argv[2], sys.argv[3]
    offset = int(sys.argv[4]) if len(sys.argv) > 4 else 0
    q = norm_name(q)
    events = load(log, max(0, offset))
    qs = [e for e in events if e.get("event") == "followup_query" and norm_name(e.get("name")) == q]
    remotes = []
    for e in qs:
        if e.get("remote") not in remotes:
            remotes.append(e.get("remote"))
    hs = [e for e in events if e.get("event") == "followup_tls_handshake" and e.get("remote") in remotes]
    q_sni = {e.get("remote"): e.get("sni") for e in qs}
    h_sni = {}
    h_count = {}
    for e in hs:
        r = e.get("remote")
        h_count[r] = h_count.get(r, 0) + 1
        h_sni[r] = e.get("sni")
    print(json.dumps({
        "count": len(qs),
        "paths": [e.get("path") for e in qs],
        "request_uris": [e.get("request_uri") for e in qs],
        "hosts": [e.get("host") for e in qs],
        "methods": [e.get("method") for e in qs],
        "body_shas": [e.get("body_sha256") for e in qs],
        "snis": [e.get("sni") for e in qs],
        "protos": [e.get("proto") for e in qs],
        "qids": [e.get("qid") for e in qs],
        "content_types": [e.get("content_type") for e in qs],
        "accepts": [e.get("accept") for e in qs],
        "remotes": remotes,
        "unique_remotes": len(remotes),
        "remotes_one_each": all(sum(1 for x in qs if x.get("remote") == r) == 1 for r in remotes),
        "handshakes": len(hs),
        "handshake_snis": [e.get("sni") for e in hs],
        "handshake_remotes": [e.get("remote") for e in hs],
        "handshake_one_per_remote": all(h_count.get(r, 0) == 1 for r in remotes),
        "remote_sni_match": all(h_sni.get(r) == q_sni.get(r) for r in remotes),
        "slow_aborted": [e for e in events if e.get("event") == "followup_slow_aborted" and norm_name(e.get("name")) == q],
        "slow_completed": [e for e in events if e.get("event") == "followup_slow_completed" and norm_name(e.get("name")) == q],
        "total_queries": sum(1 for e in events if e.get("event") == "followup_query"),
    }, sort_keys=True))
elif mode == "socks":
    log, target = sys.argv[2], sys.argv[3]
    events = load(log)
    hits = [e for e in events if e.get("event") in ("socks_connect", "socks_connect_failed") and e.get("target") == target]
    print(json.dumps({
        "count": len(hits),
        "atyp": [e.get("atyp") for e in hits],
        "mapped": [e.get("mapped") for e in hits],
        "dial_targets": [e.get("dial_target") for e in hits],
        "events": [e.get("event") for e in hits],
    }, sort_keys=True))
elif mode == "redirectbody":
    log, q = sys.argv[2], sys.argv[3]
    q = norm_name(q)
    events = load(log)
    ev = [e for e in events if e.get("event") == "followup_redirect_body" and norm_name(e.get("name")) == q]
    print(json.dumps({"events": ev}, sort_keys=True))
elif mode == "canary":
    hits = load(sys.argv[2])
    print(json.dumps({"count": len(hits), "hits": hits}, sort_keys=True))
else:
    raise SystemExit("unknown mode")
PY
cat >"$WORK/local_canary_dns.py" <<'PY'
#!/usr/bin/env python3
import json, socket, struct, sys, threading, time

log = sys.argv[1]

def qname(data):
    try:
        off = 12
        labels = []
        while off < len(data):
            ln = data[off]
            if ln == 0:
                break
            if ln & 0xC0:
                break
            labels.append(data[off + 1:off + 1 + ln].decode("latin1"))
            off += 1 + ln
        return ".".join(labels)
    except Exception:
        return ""

def record(proto, src, data):
    with open(log, "a") as f:
        f.write(json.dumps({"proto": proto, "src": src, "name": qname(data), "bytes": len(data), "ts": time.time()}) + "\n")

def nxdomain(data):
    if len(data) < 12:
        return b""
    try:
        off = 12
        while off < len(data) and data[off] != 0:
            if data[off] & 0xC0 == 0xC0:
                off += 2
                break
            off += 1 + data[off]
        if off < len(data) and data[off] == 0:
            off += 1
        end = off + 4
    except Exception:
        return b""
    if end > len(data):
        return b""
    flags = struct.unpack("!H", data[2:4])[0]
    flags = 0x8000 | (flags & 0x0100) | 0x0080 | 3
    return data[:2] + struct.pack("!HHHHH", flags, 1, 0, 0, 0) + data[12:end]

def udp_loop():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind(("127.0.0.1", 53))
    while True:
        data, addr = s.recvfrom(4096)
        record("udp", "%s:%d" % addr, data)
        try:
            resp = nxdomain(data)
            if resp:
                s.sendto(resp, addr)
        except OSError:
            pass

def tcp_loop():
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind(("127.0.0.1", 53))
    s.listen(8)
    while True:
        c, addr = s.accept()
        try:
            hdr = c.recv(2)
            if len(hdr) == 2:
                ln = struct.unpack("!H", hdr)[0]
                data = b""
                while len(data) < ln:
                    chunk = c.recv(ln - len(data))
                    if not chunk:
                        break
                    data += chunk
                record("tcp", "%s:%d" % addr, data)
                resp = nxdomain(data)
                if resp:
                    c.sendall(struct.pack("!H", len(resp)) + resp)
        except OSError:
            pass
        finally:
            c.close()

threading.Thread(target=tcp_loop, daemon=True).start()
udp_loop()
PY
cat >"$WORK/hold_echo_sn.py" <<'PY'
#!/usr/bin/env python3
import json, os, socket, struct, subprocess

def socks_connect(host, port):
    s = socket.create_connection(("127.0.0.1", 8318), timeout=5)
    s.sendall(b"\x05\x01\x00")
    if s.recv(2) != b"\x05\x00":
        raise SystemExit("socks greeting failed")
    ip = socket.inet_aton(host)
    s.sendall(b"\x05\x01\x00\x01" + ip + struct.pack("!H", port))
    rep = s.recv(10)
    if not rep or rep[1] != 0:
        raise SystemExit("socks connect failed: %r" % rep)
    return s

env = os.environ.copy()
env.update({
    "HOME": "/work/a-home",
    "XDG_CONFIG_HOME": "/work/a-xdg/config",
    "XDG_STATE_HOME": "/work/a-xdg/state",
    "XDG_RUNTIME_DIR": "/work/a-xdg/run",
    "TMPDIR": "/work/a-tmp",
})
s = socks_connect("172.31.77.20", 9000)
s.settimeout(5)
s.sendall(b"before-server-name-change")
if s.recv(64) != b"before-server-name-change":
    raise SystemExit("before echo mismatch")
cmd = ["/usr/local/bin/routelatch", "--json", "--data-dir", "/work/a-data",
       "config", "set", "dns.resolver_server_name", "Override-V2.R16I3D.test"]
r = subprocess.run(cmd, env=env, capture_output=True, text=True, timeout=20)
if r.returncode != 0:
    raise SystemExit("server-name change failed: " + r.stdout + r.stderr)
s.sendall(b"after-server-name-change")
if s.recv(64) != b"after-server-name-change":
    raise SystemExit("connection broke across DNS-only server-name change")
print(json.dumps({"ok": True, "non_dns_echo": "preserved", "set_stdout": r.stdout, "set_stderr": r.stderr}))
PY
chmod +x "$WORK/followup_check.py" "$WORK/local_canary_dns.py" "$WORK/hold_echo_sn.py"

DOH_OFF1=0
DOH_OFF2=0
capture_doh_offsets() {
  local o1 o2
  o1="$(docker exec "$B" sh -c 'if [ -f /work/logs/doh-follow-1.jsonl ]; then wc -l < /work/logs/doh-follow-1.jsonl; else echo 0; fi' 2>/dev/null | tr -d ' \r\n')"
  o2="$(docker exec "$B" sh -c 'if [ -f /work/logs/doh-follow-2.jsonl ]; then wc -l < /work/logs/doh-follow-2.jsonl; else echo 0; fi' 2>/dev/null | tr -d ' \r\n')"
  case "$o1" in ''|*[!0-9]*) o1=0;; esac
  case "$o2" in ''|*[!0-9]*) o2=0;; esac
  DOH_OFF1="$o1"
  DOH_OFF2="$o2"
}
doh_offset_for_log() {
  case "$1" in
    *doh-follow-1.jsonl) printf '%s' "$DOH_OFF1";;
    *doh-follow-2.jsonl) printf '%s' "$DOH_OFF2";;
    *) printf '0';;
  esac
}
followup_summary() {
  local log="$1" q="$2" off="${3:-}"
  [ -n "$off" ] || off="$(doh_offset_for_log "$log")"
  docker exec "$B" python3 /work/followup_check.py doh "$log" "$q" "$off"
}
socks_summary() { docker exec "$B" python3 /work/followup_check.py socks "$1" "$2"; }
canary_summary() { docker exec "$A" python3 /work/followup_check.py canary "$2" 2>/dev/null || echo '{"count":0,"hits":[]}'; }
reset_socks_log() { docker exec "$B" sh -c ': > /work/logs/socks-followup.jsonl'; }

followup_assert() { # label log q want_count want_paths want_hosts want_snis
  local label="$1" log="$2" q="$3" want_count="$4" want_paths="$5" want_hosts="$6" want_snis="$7"
  local s; s="$(followup_summary "$log" "$q")"
  if SUM="$s" WANT_COUNT="$want_count" WANT_PATHS="$want_paths" WANT_HOSTS="$want_hosts" WANT_SNIS="$want_snis" python3 - <<'PY'
import json, os, sys
try:
    d = json.loads(os.environ["SUM"])
except Exception:
    sys.exit(1)
ok = True
ok &= d.get("count") == int(os.environ["WANT_COUNT"])
ok &= ",".join(d.get("paths", [])) == os.environ["WANT_PATHS"]
ok &= ",".join(d.get("hosts", [])) == os.environ["WANT_HOSTS"]
ok &= ",".join(d.get("snis", [])) == os.environ["WANT_SNIS"]
ok &= d.get("unique_remotes") == d.get("count")
ok &= d.get("handshakes") == d.get("count")
ok &= bool(d.get("remotes_one_each"))
ok &= bool(d.get("handshake_one_per_remote"))
ok &= bool(d.get("remote_sni_match"))
ok &= all(m == "POST" for m in d.get("methods", []))
ok &= all(str(qid) == "0" for qid in d.get("qids", []))
ok &= all(c == "application/dns-message" for c in d.get("content_types", []))
ok &= all(a == "application/dns-message" for a in d.get("accepts", []))
ok &= len(set(d.get("body_shas", []))) == 1 and all(d.get("body_shas", []))
sys.exit(0 if ok else 1)
PY
  then pass "$label"; else fail "$label (summary=$s)"; fi
}

socks_assert() { # label log target want_count want_atyp want_mapped want_dial
  local label="$1" log="$2" target="$3" want_count="$4" want_atyp="$5" want_mapped="$6" want_dial="$7"
  local s; s="$(socks_summary "$log" "$target")"
  if SUM="$s" WANT_COUNT="$want_count" WANT_ATYP="$want_atyp" WANT_MAPPED="$want_mapped" WANT_DIAL="$want_dial" python3 - <<'PY'
import json, os, sys
try:
    d = json.loads(os.environ["SUM"])
except Exception:
    sys.exit(1)
ok = True
ok &= d.get("count") == int(os.environ["WANT_COUNT"])
ok &= ",".join(str(x) for x in d.get("atyp", [])) == os.environ["WANT_ATYP"]
ok &= ",".join(str(x).lower() for x in d.get("mapped", [])) == os.environ["WANT_MAPPED"].lower()
ok &= ",".join(str(x) for x in d.get("dial_targets", [])) == os.environ["WANT_DIAL"]
ok &= all(e == "socks_connect" for e in d.get("events", []))
sys.exit(0 if ok else 1)
PY
  then pass "$label"; else fail "$label (summary=$s)"; fi
}

canary_assert_zero() { # label log
  local c; c="$(canary_summary "" "$2")"
  if C="$c" python3 - <<'PY'
import json, os, sys
try:
    d = json.loads(os.environ["C"])
except Exception:
    sys.exit(1)
sys.exit(0 if d.get("count") == 0 else 1)
PY
  then pass "$1"; else fail "$1 (local canary hits: $c)"; fi
}

check_redirect_invalid_status() { # label
  local label="$1" T W
  T="$(rl status)"
  check_eq "$label status last_error" "$T" 'd["data"]["dns"]["last_error"]' "dns_resolver_redirect_invalid"
  check_eq "$label status actual unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
  check_eq "$label status state error" "$T" 'd["data"]["dns"]["state"]' "error"
  W="$(jval "$T" '",".join(d["data"]["warnings"])')"
  if printf '%s' "$W" | grep -q 'dns_resolver_redirect_invalid'; then pass "$label warns dns_resolver_redirect_invalid"; else fail "$label missing warning (warnings=$W)"; fi
  if printf '%s' "$W" | grep -q 'dns_pool_unavailable'; then fail "$label warning downgraded to pool unavailable ($W)"; else pass "$label not downgraded to pool unavailable"; fi
}

RESOLV_B_BASE="$(docker exec "$B" sha256sum /etc/resolv.conf | awk '{print $1}')"
CANARY_LOG="/work/a-logs/local-canary-dns.jsonl"
docker exec "$A" rm -f "$CANARY_LOG"
docker exec -d "$A" python3 /work/local_canary_dns.py "$CANARY_LOG"
sleep 0.3
if docker exec "$A" sh -c 'ss -lun | grep -q "127.0.0.1:53 " && ss -lnt | grep -q "127.0.0.1:53 "'; then pass "S10 local canary DNS fixture listens at 127.0.0.1:53 inside disposable container"; else fail "S10 local canary DNS fixture not listening"; fi
start_b_proc /work/fixture doh-follow -addr :8450 -cert /work/server.pem -key /work/server.key -log /work/logs/doh-follow-1.jsonl
start_b_proc /work/fixture doh-follow -addr :8451 -cert /work/server.pem -key /work/server.key -log /work/logs/doh-follow-2.jsonl
start_b_proc /work/fixture socks -addr :1083 -map resolver-v2.r16i3d.test:8450=127.0.0.1:8450,redirect-v2.r16i3d.test:8451=127.0.0.1:8451,tlsfail-v2.r16i3d.test:8444=127.0.0.1:8444 -log /work/logs/socks-followup.jsonl
sleep 1
if docker exec "$B" sh -c 'ss -lnt | grep -Eq ":(8450|8451|1083) "'; then pass "S10 local follow-up DoH (:8450/:8451) and mapped exit (:1083) fixtures listen"; else fail "S10 follow-up fixtures not listening"; fi

ADD="$(rl pool add 'socks5://172.31.77.20:1083#followup-exit')"
if [ "$(jval "$ADD" 'd["ok"]')" = "True" ]; then pass "S10 mapped follow-up exit imported into pool"; else fail "S10 follow-up exit import failed: $ADD"; fi
PLIST="$(rl pool list)"
FID="$(jval "$PLIST" 'next(r["id"] for r in d["data"]["records"] if r["port"]==1083)')"
if [ -n "$FID" ]; then pass "S10 follow-up exit has pool id"; else fail "S10 follow-up exit id missing"; fi
rl pool select "$FID" >/dev/null 2>&1
ensure_pool_on || fail "S10 follow-up exit pin not applied"
PV_S10="$(jval "$(rl status)" 'd["data"]["policy_version"]')"
LEASE_S10_PRE="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
RELAY_S10_PRE="$(jval "$LEASE_S10_PRE" 'd.get("dns_relay_target","")')"
check_eq "S10 pre-swap lease token on-pool" "$LEASE_S10_PRE" 'd["desired"]' "on-pool"
check_eq "S10 pre-swap lease dns_mode=pool" "$LEASE_S10_PRE" 'd.get("dns_mode","")' "pool"

# --- baseline IP-literal resolver, no server-name override.
RIP="https://172.31.77.20:8450/dns-query"
SET="$(rl config set dns.resolver "$RIP")"
if [ "$(jval "$SET" 'd["ok"]')" = "True" ]; then pass "S10 IP-literal resolver :8450 accepted"; else fail "S10 IP-literal resolver rejected: $SET"; fi
check_absent "S10 resolver set response hides URL" "$SET" "172.31.77.20:8450"
check_eq "S10 config get is the explicit IP resolver display" "$(rl config get)" 'd["data"]["values"].get("dns_resolver","")' "$RIP"
ensure_pool_on || fail "S10 IP resolver not applied"
check_eq "S10 DNS-only resolver set did not bump PolicyVersion" "$(rl status)" 'd["data"]["policy_version"]' "$PV_S10"
Q="s10-ip-plain.canary-r16i.invalid"
S10_CAPTURE=1
reset_socks_log
probe_check "S10 IP resolver without override query succeeds via pool" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 IP-literal request has IP authority, empty SNI, POST/body, fresh connection" /work/logs/doh-follow-1.jsonl "$Q" 1 "/dns-query" "172.31.77.20:8450" ""
socks_assert "S10 exit sees IP-literal destination with ATYP IPv4" /work/logs/socks-followup.jsonl "172.31.77.20:8450" 1 "1" "false" "172.31.77.20:8450"

# --- non-DNS connection survives a DNS-only server-name change.
HE="$(docker exec "$A" setpriv --reuid=1000 --regid=1000 --clear-groups env HOME=/work/a-home python3 /work/hold_echo_sn.py 2>&1)"
if printf '%s' "$HE" | grep -q '"ok": true'; then pass "S10 non-DNS connection untouched across DNS-only server-name change"; else fail "S10 non-DNS connection changed across server-name change: $HE"; fi
check_absent "S10 server-name set echo hides uppercase override" "$HE" "Override-V2.R16I3D.test"
check_absent "S10 server-name set echo hides override" "$HE" "override-v2.r16i3d.test"
check_absent "S10 server-name set echo hides resolver URL" "$HE" "172.31.77.20:8450"
GET="$(rl config get)"
check_eq "S10 server-name canonical lowercase persisted" "$GET" 'd["data"]["values"].get("dns_resolver_server_name","")' "override-v2.r16i3d.test"
check_eq "S10 server-name set preserves existing IP resolver" "$GET" 'd["data"]["values"].get("dns_resolver","")' "$RIP"
ensure_pool_on || fail "S10 server-name override not applied"
check_eq "S10 server-name set did not bump PolicyVersion" "$(rl status)" 'd["data"]["policy_version"]' "$PV_S10"
Q="s10-ip-override.canary-r16i.invalid"
reset_socks_log
probe_check "S10 IP resolver with server-name override query succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 server-name override sets Host/authority and SNI on fresh connection" /work/logs/doh-follow-1.jsonl "$Q" 1 "/dns-query" "override-v2.r16i3d.test:8450" "override-v2.r16i3d.test"
socks_assert "S10 override dial still targets configured resolver IP via exit" /work/logs/socks-followup.jsonl "172.31.77.20:8450" 1 "1" "false" "172.31.77.20:8450"
ST="$(rl status)"
DS="$(rl dns status)"
check_absent "S10 status hides resolver URL" "$ST" "172.31.77.20:8450"
check_absent "S10 status hides server-name override" "$ST" "override-v2.r16i3d.test"
check_absent "S10 dns status hides resolver URL" "$DS" "172.31.77.20:8450"
check_absent "S10 dns status hides server-name override" "$DS" "override-v2.r16i3d.test"

# State-only backup with the override present carries neither value/key.
CFG_BEFORE_OV="$(docker exec "$A" cat /work/a-data/config.json)"
BK="$(rl backup)"
BKPATH="$(jval "$BK" 'd["data"]["ref"]["path"]')"
BKRAW="$(docker exec "$A" cat "$BKPATH" 2>/dev/null)"
check_absent "S10 backup hides resolver URL" "$BKRAW" "172.31.77.20:8450"
check_absent "S10 backup hides server-name override" "$BKRAW" "override-v2.r16i3d.test"
check_absent "S10 backup has no dns_resolver key" "$BKRAW" '"dns_resolver"'
check_absent "S10 backup has no dns_resolver_server_name key" "$BKRAW" '"dns_resolver_server_name"'
RS="$(rl restore "$BKPATH")"; RC=$?
if [ "$RC" -eq 0 ]; then pass "S10 State-only restore exits 0"; else fail "S10 restore failed: $RS"; fi
if [ "$CFG_BEFORE_OV" = "$(docker exec "$A" cat /work/a-data/config.json)" ]; then pass "S10 State-only restore leaves Config with resolver/override untouched"; else fail "S10 restore changed Config"; fi
PV_S10="$(jval "$(rl status)" 'd["data"]["policy_version"]')"

# --- clearing override swaps with no direct window and no PolicyVersion bump.
start_transition_probe s10-sn-clear
sleep 0.05
CLR="$(rl config set dns.resolver_server_name '')"
if [ "$(jval "$CLR" 'd["ok"]')" = "True" ]; then pass "S10 explicit empty-string server-name clear accepted"; else fail "S10 clear server-name failed: $CLR"; fi
ensure_pool_on || fail "S10 clear server-name not applied"
sleep 0.2
stop_transition_probe s10-sn-clear
check_transition_window s10-sn-clear "S10 clearing server-name swaps without a direct-fallback window"
check_eq "S10 server-name clear did not bump PolicyVersion" "$(rl status)" 'd["data"]["policy_version"]' "$PV_S10"
GET="$(rl config get)"
check_eq "S10 cleared server name is empty/absent" "$GET" 'd["data"]["values"].get("dns_resolver_server_name","")' ""
if docker exec "$B" grep -q "s10-sn-clear-" /work/logs/direct-dns.log 2>/dev/null; then fail "S10 server-name clear leaked direct DNS"; else pass "S10 server-name clear zero direct canary"; fi

# --- setting a hostname resolver swaps without direct window or PV bump.
start_transition_probe s10-resolver-host
sleep 0.05
HOSTDNS="https://resolver-v2.r16i3d.test:8450/dns-query"
SET="$(rl config set dns.resolver 'https://Resolver-V2.r16i3d.test:8450/dns-query')"
if [ "$(jval "$SET" 'd["ok"]')" = "True" ]; then pass "S10 hostname resolver accepted with uppercase input"; else fail "S10 hostname resolver rejected: $SET"; fi
check_absent "S10 hostname resolver set echo hides URL/host" "$SET" "Resolver-V2.r16i3d.test"
check_absent "S10 hostname resolver set echo hides canonical host" "$SET" "resolver-v2.r16i3d.test"
ensure_pool_on || fail "S10 hostname resolver not applied"
sleep 0.2
stop_transition_probe s10-resolver-host
check_transition_window s10-resolver-host "S10 hostname resolver change swaps without a direct-fallback window"
check_eq "S10 hostname resolver change did not bump PolicyVersion" "$(rl status)" 'd["data"]["policy_version"]' "$PV_S10"
GET="$(rl config get)"
check_eq "S10 hostname resolver canonical lowercase persisted" "$GET" 'd["data"]["values"].get("dns_resolver","")' "$HOSTDNS"
check_eq "S10 hostname resolver has no server-name override" "$GET" 'd["data"]["values"].get("dns_resolver_server_name","")' ""
if docker exec "$B" grep -q "s10-resolver-host-" /work/logs/direct-dns.log 2>/dev/null; then fail "S10 hostname resolver change leaked direct DNS"; else pass "S10 hostname resolver change zero direct canary"; fi
Q="s10-host-baseline.canary-r16i.invalid"
reset_socks_log
probe_check "S10 hostname resolver baseline query succeeds via exit" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 hostname resolver sends hostname authority/SNI and fresh TLS" /work/logs/doh-follow-1.jsonl "$Q" 1 "/dns-query" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
socks_assert "S10 exit receives unresolved hostname destination (DestDomain ATYP3) and resolves it" /work/logs/socks-followup.jsonl "resolver-v2.r16i3d.test:8450" 1 "3" "true" "127.0.0.1:8450"
canary_assert_zero "S10 hostname resolver query produced zero local canary DNS hits" "$CANARY_LOG"
if [ "$(docker exec "$A" sha256sum /etc/resolv.conf | awk '{print $1}')" = "$RESOLV_BASE" ]; then pass "S10 hostname resolver left /etc/resolv.conf unchanged"; else fail "S10 /etc/resolv.conf changed"; fi
if [ "$(docker exec "$B" sha256sum /etc/resolv.conf | awk '{print $1}')" = "$RESOLV_B_BASE" ]; then pass "S10 exit container /etc/resolv.conf unchanged (fixture map, no DNS lookup)"; else fail "S10 exit container /etc/resolv.conf changed"; fi

# --- override/hostname pair validation.
REJ="$(rl config set dns.resolver_server_name override-v2.r16i3d.test)"; RC=$?
if [ "$RC" -ne 0 ]; then pass "S10 non-empty override rejected while resolver is a hostname"; else fail "S10 override accepted with hostname resolver"; fi
check_absent "S10 rejected override hides its value" "$REJ" "override-v2.r16i3d.test"
GET="$(rl config get)"
check_eq "S10 rejected override left hostname resolver" "$GET" 'd["data"]["values"].get("dns_resolver","")' "$HOSTDNS"
check_eq "S10 rejected override left server name empty" "$GET" 'd["data"]["values"].get("dns_resolver_server_name","")' ""

IPS="https://172.31.77.20:8450/start"
SET="$(rl config set dns.resolver "$IPS")"
if [ "$(jval "$SET" 'd["ok"]')" = "True" ]; then pass "S10 IP resolver /start accepted"; else fail "S10 IP resolver /start rejected: $SET"; fi
ensure_pool_on || fail "S10 IP /start not applied"
SETSN="$(rl config set dns.resolver_server_name Override-V2.r16i3d.test)"
if [ "$(jval "$SETSN" 'd["ok"]')" = "True" ]; then pass "S10 server-name override set on IP resolver"; else fail "S10 server-name set failed: $SETSN"; fi
check_absent "S10 server-name set response hides override" "$SETSN" "Override-V2.r16i3d.test"
check_absent "S10 server-name set response hides resolver URL" "$SETSN" "172.31.77.20:8450"
ensure_pool_on || fail "S10 IP /start override not applied"
REJ="$(rl config set dns.resolver 'https://resolver-v2.r16i3d.test:8450/dns-query')"; RC=$?
if [ "$RC" -ne 0 ]; then pass "S10 hostname resolver rejected while override stored"; else fail "S10 hostname resolver accepted with stored override"; fi
check_absent "S10 rejected hostname resolver hides hostname" "$REJ" "resolver-v2.r16i3d.test"
check_absent "S10 rejected hostname resolver hides override" "$REJ" "override-v2.r16i3d.test"
GET="$(rl config get)"
check_eq "S10 rejected resolver change kept IP resolver" "$GET" 'd["data"]["values"].get("dns_resolver","")' "$IPS"
check_eq "S10 rejected resolver change kept override" "$GET" 'd["data"]["values"].get("dns_resolver_server_name","")' "override-v2.r16i3d.test"
check_eq "S10 rejected resolver change did not bump PolicyVersion" "$(rl status)" 'd["data"]["policy_version"]' "$PV_S10"

# --- override applies to same-origin redirects and never to a different IP/port/hostname.
Q="sameorigin.s10-sameorigin.canary-r16i.invalid"
reset_socks_log
probe_check "S10 same-origin path redirect with override succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 same-origin redirect keeps override Host/SNI and opens fresh connection" /work/logs/doh-follow-1.jsonl "$Q" 2 "/start,/final" "override-v2.r16i3d.test:8450,override-v2.r16i3d.test:8450" "override-v2.r16i3d.test,override-v2.r16i3d.test"
socks_assert "S10 same-origin redirect dials configured IP through exit twice" /work/logs/socks-followup.jsonl "172.31.77.20:8450" 2 "1,1" "false,false" "172.31.77.20:8450,172.31.77.20:8450"

Q="diffport.s10-diffport.canary-r16i.invalid"
reset_socks_log
probe_check "S10 cross-port redirect succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 cross-port redirect initial hop uses override" /work/logs/doh-follow-1.jsonl "$Q" 1 "/start" "override-v2.r16i3d.test:8450" "override-v2.r16i3d.test"
followup_assert "S10 cross-port redirect target drops override (IP authority, empty SNI)" /work/logs/doh-follow-2.jsonl "$Q" 1 "/final" "172.31.77.20:8451" ""
socks_assert "S10 cross-port redirect dials initial IP" /work/logs/socks-followup.jsonl "172.31.77.20:8450" 1 "1" "false" "172.31.77.20:8450"
socks_assert "S10 cross-port redirect dials new IP/port through exit" /work/logs/socks-followup.jsonl "172.31.77.20:8451" 1 "1" "false" "172.31.77.20:8451"

Q="diffhost.s10-diffhost.canary-r16i.invalid"
reset_socks_log
probe_check "S10 cross-host redirect succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 cross-host redirect initial hop uses override" /work/logs/doh-follow-1.jsonl "$Q" 1 "/start" "override-v2.r16i3d.test:8450" "override-v2.r16i3d.test"
followup_assert "S10 cross-host redirect target uses its own hostname SNI/authority" /work/logs/doh-follow-2.jsonl "$Q" 1 "/final" "redirect-v2.r16i3d.test:8451" "redirect-v2.r16i3d.test"
socks_assert "S10 cross-host redirect exit receives target hostname (DestDomain ATYP3)" /work/logs/socks-followup.jsonl "redirect-v2.r16i3d.test:8451" 1 "3" "true" "127.0.0.1:8451"

# A failure while the override is active must produce a non-empty log line
# without echoing the resolver URL or server-name override.
Q="redirbadmissing.s10-override-log.canary-r16i.invalid"
probe_check "S10 override-active invalid redirect fails closed while logging" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
LOG_OV="$(docker exec "$A" cat /work/a-data/log/routelatch.log 2>/dev/null || true)"
check_contains "S10 override-active log is non-empty" "$LOG_OV" "dns.upstream_failed"
check_absent "S10 override-active log hides override" "$LOG_OV" "override-v2.r16i3d.test"
check_absent "S10 override-active log hides resolver URL" "$LOG_OV" "172.31.77.20:8450"

start_transition_probe s10-override-clear
sleep 0.05
CLR="$(rl config set dns.resolver_server_name '')"
if [ "$(jval "$CLR" 'd["ok"]')" = "True" ]; then pass "S10 override cleared before hostname testing"; else fail "S10 override clear failed: $CLR"; fi
ensure_pool_on || fail "S10 override clear not applied"
sleep 0.2
stop_transition_probe s10-override-clear
check_transition_window s10-override-clear "S10 clearing IP-resolver override swaps without direct window"
check_eq "S10 override clear did not bump PolicyVersion" "$(rl status)" 'd["data"]["policy_version"]' "$PV_S10"

# --- hostname resolver bounded redirects: every followable status, POST body, fresh TLS.
set_resolver "$HOSTDNS"
ensure_pool_on || fail "S10 hostname /dns-query not applied"
for st in 301 302 303 307 308; do
  Q="status${st}.s10-status${st}.canary-r16i.invalid"
  reset_socks_log
  probe_check "S10 redirect status $st resolves through exit" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
  followup_assert "S10 status $st follows redirect preserving POST/body/Host/SNI with fresh handshake per hop" /work/logs/doh-follow-1.jsonl "$Q" 2 "/dns-query,/done-${st}" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"
  socks_assert "S10 status $st exit saw hostname destination on both fresh hops" /work/logs/socks-followup.jsonl "resolver-v2.r16i3d.test:8450" 2 "3,3" "true,true" "127.0.0.1:8450,127.0.0.1:8450"
done

# --- redirect cap: 3 hops/4 requests succeed, a 4th redirect fails after 4 requests.
set_resolver 'https://resolver-v2.r16i3d.test:8450/hop/0'
ensure_pool_on || fail "S10 hop/0 not applied"
HOPLOG="/work/logs/doh-follow-1.jsonl"
Q="hop3.s10-hop3.canary-r16i.invalid"
probe_check "S10 three redirects (four requests) succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 three redirects use four fresh POST hops" "$HOPLOG" "$Q" 4 "/hop/0,/hop/1,/hop/2,/hop/3" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test,resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"
Q="hop4.s10-hop4.canary-r16i.invalid"
probe_check "S10 fourth redirect exceeds cap and fails SERVFAIL" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 redirect cap stops after four requests (no fifth request)" "$HOPLOG" "$Q" 4 "/hop/0,/hop/1,/hop/2,/hop/3" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test,resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"
check_redirect_invalid_status "S10 redirect cap"

# --- relative/absolute Location resolution and canonical path equality.
set_resolver 'https://resolver-v2.r16i3d.test:8450/base/dns-query'
ensure_pool_on || fail "S10 base/dns-query not applied"
Q="absnext.s10-absnext.canary-r16i.invalid"
probe_check "S10 absolute-path Location redirect succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 absolute-path Location resolves against canonical current URL" "$HOPLOG" "$Q" 2 "/base/dns-query,/abs/final" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"
Q="netpath.s10-netpath.canary-r16i.invalid"
probe_check "S10 network-path Location redirect succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 network-path Location keeps target origin/path" "$HOPLOG" "$Q" 2 "/base/dns-query,/final" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"

set_resolver 'https://resolver-v2.r16i3d.test:8450/dns-query'
ensure_pool_on || fail "S10 /dns-query cross-host resolver not applied"
Q="crosshost.s10-crosshost.canary-r16i.invalid"
reset_socks_log
probe_check "S10 hostname-resolver cross-host redirect succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 hostname resolver initial hop uses its own SNI/Host" "$HOPLOG" "$Q" 1 "/dns-query" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
followup_assert "S10 hostname redirect target uses target hostname SNI/Host" /work/logs/doh-follow-2.jsonl "$Q" 1 "/final" "redirect-v2.r16i3d.test:8451" "redirect-v2.r16i3d.test"
socks_assert "S10 cross-host redirect target exit destination is target hostname (ATYP3)" /work/logs/socks-followup.jsonl "redirect-v2.r16i3d.test:8451" 1 "3" "true" "127.0.0.1:8451"

Q="crossip.s10-crossip.canary-r16i.invalid"
reset_socks_log
probe_check "S10 IP-literal redirect target from hostname resolver succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 IP-literal redirect target uses IP authority and empty SNI" /work/logs/doh-follow-2.jsonl "$Q" 1 "/final" "172.31.77.20:8451" ""
socks_assert "S10 IP-literal redirect target exit destination is IP ATYP1" /work/logs/socks-followup.jsonl "172.31.77.20:8451" 1 "1" "false" "172.31.77.20:8451"

set_resolver 'https://resolver-v2.r16i3d.test:8450/base/start'
ensure_pool_on || fail "S10 base/start not applied"
Q="relnext.s10-relnext.canary-r16i.invalid"
probe_check "S10 relative Location redirect succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 relative Location resolves under current directory" "$HOPLOG" "$Q" 2 "/base/start,/base/next" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"
Q="relparent.s10-relparent.canary-r16i.invalid"
probe_check "S10 parent-relative Location redirect succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 parent-relative Location resolves with dot-segment removal" "$HOPLOG" "$Q" 2 "/base/start,/next" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"
Q="absurl.s10-absurl.canary-r16i.invalid"
probe_check "S10 absolute HTTPS Location redirect succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 absolute Location resolves to canonical target path" "$HOPLOG" "$Q" 2 "/base/start,/final" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"
Q="relows.s10-relows.canary-r16i.invalid"
probe_check "S10 OWS-padded Location fixture resolves relative absolute-path target (HTTP/2 preserves OWS; product trim exercised; unit test also covers)" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 OWS-padded Location fixture follows product-trimmed target path end to end" "$HOPLOG" "$Q" 2 "/base/start,/abs/trimmed" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"

# --- single canonical path rule in request target and visited key.
set_resolver 'https://resolver-v2.r16i3d.test:8450'
ensure_pool_on || fail "S10 default-path resolver not applied"
check_eq "S10 omitted resolver path canonicalizes to /dns-query in config" "$(rl config get)" 'd["data"]["values"].get("dns_resolver","")' 'https://resolver-v2.r16i3d.test:8450/dns-query'
Q="s10-init-default.canary-r16i.invalid"
probe_check "S10 default-path resolver query succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 default path sends /dns-query as actual request target" "$HOPLOG" "$Q" 1 "/dns-query" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"

set_resolver 'https://resolver-v2.r16i3d.test:8450/a/../b/./c%2e%2f%2F/'
ensure_pool_on || fail "S10 canonical dot/hex resolver not applied"
check_eq "S10 dot-segment/hex-case/percent-encoded canonical path persisted" "$(rl config get)" 'd["data"]["values"].get("dns_resolver","")' 'https://resolver-v2.r16i3d.test:8450/b/c%2E%2F%2F/'
Q="s10-init-canon.canary-r16i.invalid"
probe_check "S10 canonical-path resolver query succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 initial canonical path is exact request target (dot-segment/hex-case/%2e preserved)" "$HOPLOG" "$Q" 1 "/b/c%2E%2F%2F/" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"

Q="canonre.s10-canonre.canary-r16i.invalid"
probe_check "S10 redirect target canonical path succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 redirect request target equals its canonical path (dot-segment+%2e+hex case)" "$HOPLOG" "$Q" 2 "/b/c%2E%2F%2F/,/b/d%2F" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"

Q="canonloop.s10-canonloop.canary-r16i.invalid"
probe_check "S10 canonical-equivalent redirect (dot/%2e/hex case) loops and fails" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 canonical loop detected before second request; actual target is canonical path" "$HOPLOG" "$Q" 1 "/b/c%2E%2F%2F/" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
check_redirect_invalid_status "S10 canonical redirect loop"

set_resolver 'https://resolver-v2.r16i3d.test:8450/x/%2e%2e/y/'
ensure_pool_on || fail "S10 encoded-dot resolver not applied"
check_eq "S10 percent-encoded dot path canonicalized without decoding" "$(rl config get)" 'd["data"]["values"].get("dns_resolver","")' 'https://resolver-v2.r16i3d.test:8450/x/%2E%2E/y/'
Q="s10-init-enc.canary-r16i.invalid"
probe_check "S10 percent-encoded-dot resolver query succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 percent-encoded dots stay literal and trailing slash preserved in request target" "$HOPLOG" "$Q" 1 "/x/%2E%2E/y/" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
set_resolver 'https://resolver-v2.r16i3d.test:8450/a/.'
ensure_pool_on || fail "S10 trailing-dot-slash resolver not applied"
check_eq "S10 /a/. canonicalizes to /a/ in config" "$(rl config get)" 'd["data"]["values"].get("dns_resolver","")' 'https://resolver-v2.r16i3d.test:8450/a/'
Q="s10-init-dotslash.canary-r16i.invalid"
probe_check "S10 /a/. resolver query succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 /a/. request target is canonical /a/" "$HOPLOG" "$Q" 1 "/a/" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
set_resolver 'https://resolver-v2.r16i3d.test:8450/x/%2e%2e/y'
ensure_pool_on || fail "S10 hexloop resolver not applied"
Q="hexloop.s10-hexloop.canary-r16i.invalid"
probe_check "S10 %2e-hex-case loop fails closed before second request" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 hex-case visited loop uses canonical path and sends one request" "$HOPLOG" "$Q" 1 "/x/%2E%2E/y" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
check_redirect_invalid_status "S10 hex-case redirect loop"
set_resolver 'https://resolver-v2.r16i3d.test:8450'
ensure_pool_on || fail "S10 defaultloop resolver not applied"
Q="defaultloop.s10-defaultloop.canary-r16i.invalid"
probe_check "S10 redirect to / canonicalizing to /dns-query loops and fails" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 default-path loop uses /dns-query visited key; one request sent" "$HOPLOG" "$Q" 1 "/dns-query" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
check_redirect_invalid_status "S10 default-path redirect loop"
Q="slashnonloop.s10-slashnonloop.canary-r16i.invalid"
probe_check "S10 trailing slash is significant and not a redirect loop" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 /dns-query -> /dns-query/ succeeds with both canonical paths" "$HOPLOG" "$Q" 2 "/dns-query,/dns-query/" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"
set_resolver 'https://resolver-v2.r16i3d.test:8450/a'
ensure_pool_on || fail "S10 /a resolver not applied"
Q="abloop.s10-abloop.canary-r16i.invalid"
probe_check "S10 A->B->A redirect loop fails closed" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 two-hop loop rejects A->B->A before third request" "$HOPLOG" "$Q" 2 "/a,/b" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"
check_redirect_invalid_status "S10 A->B->A loop"

# --- shared query timeout across hops and redirect hop failure classifications.
set_resolver 'https://resolver-v2.r16i3d.test:8450/start'
ensure_pool_on || fail "S10 /start timeout resolver not applied"
Q="slowhop.s10-slowhop.canary-r16i.invalid"
capture_doh_offsets
START_MS="$(date +%s%3N)"
SLOWOUT="$(probe --server 203.0.113.53 --name "$Q" --qtype A --timeout 7)"
END_MS="$(date +%s%3N)"
ELAPSED_MS=$((END_MS-START_MS))
if OUT="$SLOWOUT" WANT_RC="SERVFAIL" python3 - <<'PY'
import json, os, sys
raw = os.environ["OUT"].strip().splitlines()
obj = None
for line in raw:
    try:
        obj = json.loads(line)
    except Exception:
        pass
ok = obj is not None and obj.get("ok") and obj.get("rcode") == os.environ["WANT_RC"]
sys.exit(0 if ok else 1)
PY
then pass "S10 shared timeout across redirect hops returns SERVFAIL"; else fail "S10 shared timeout response: $SLOWOUT"; fi
if [ "$ELAPSED_MS" -ge 3000 ] && [ "$ELAPSED_MS" -le 4800 ]; then pass "S10 shared timeout bounded ~3.5s (${ELAPSED_MS}ms), not a fresh per-hop timeout"; else fail "S10 shared timeout elapsed=${ELAPSED_MS}ms"; fi
HOP_SUM="$(followup_summary "$HOPLOG" "$Q")"
if SUM="$HOP_SUM" python3 - <<'PY'
import json, os, sys
d = json.loads(os.environ["SUM"])
phases = {x.get("phase") for x in d.get("slow_aborted", [])}
ok = d.get("count") == 2 and d.get("paths") == ["/start", "/slow"]
ok &= d.get("handshakes") == 2 and d.get("unique_remotes") == 2
ok &= "hop2" in phases and not d.get("slow_completed")
ok &= len(set(d.get("body_shas", []))) == 1
sys.exit(0 if ok else 1)
PY
then pass "S10 shared timeout aborted second hop; only two requests, no retry"; else fail "S10 shared timeout hop summary=$HOP_SUM"; fi
T="$(rl status)"
check_eq "S10 shared timeout maps to dns_pool_unavailable" "$T" 'd["data"]["dns"]["last_error"]' "dns_pool_unavailable"
check_contains "S10 shared timeout warns dns_pool_unavailable" "$(jval "$T" '",".join(d["data"]["warnings"])')" "dns_pool_unavailable"

Q="redirfailstatus.s10-targetfail.canary-r16i.invalid"
probe_check "S10 target hop HTTP 500 fails whole query SERVFAIL" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 target HTTP failure makes no retry (exactly two requests)" "$HOPLOG" "$Q" 2 "/start,/fail" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"
T="$(rl status)"
check_eq "S10 target HTTP failure maps dns_pool_unavailable" "$T" 'd["data"]["dns"]["last_error"]' "dns_pool_unavailable"

Q="redirtlsbad.s10-targettls.canary-r16i.invalid"
reset_socks_log
probe_check "S10 redirect target TLS/SAN failure fails whole query SERVFAIL" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 5
followup_assert "S10 TLS-failing redirect target never receives an HTTP request" "$HOPLOG" "$Q" 1 "/start" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
T="$(rl status)"
check_eq "S10 redirect target TLS failure maps dns_resolver_tls_invalid" "$T" 'd["data"]["dns"]["last_error"]' "dns_resolver_tls_invalid"
socks_assert "S10 TLS-failing redirect target reached exit as hostname DestDomain" /work/logs/socks-followup.jsonl "tlsfail-v2.r16i3d.test:8444" 1 "3" "true" "127.0.0.1:8444"
if docker exec "$B" grep -q "s10-targettls" /work/logs/doh-wrong.jsonl 2>/dev/null; then fail "S10 TLS-failing redirect target reached HTTP handler"; else pass "S10 TLS-failing redirect target rejected before HTTP exchange"; fi

# --- oversized redirect body is bounded/discarded and followed over a fresh hop.
Q="redirbigbody.s10-bigbody.canary-r16i.invalid"
probe_check "S10 oversized redirect body is bounded and followed" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 5
followup_assert "S10 oversized redirect body opens a fresh final hop" /work/logs/doh-follow-1.jsonl "$Q" 2 "/start,/final" "resolver-v2.r16i3d.test:8450,resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test,resolver-v2.r16i3d.test"
BODY="$(docker exec "$B" python3 /work/followup_check.py redirectbody /work/logs/doh-follow-1.jsonl "$Q")"
if SUM="$BODY" python3 - <<'PY'
import json, os, sys
try:
    d = json.loads(os.environ["SUM"])
except Exception:
    sys.exit(1)
ev = d.get("events") or []
ok = len(ev) == 1
ok = ok and ev[0].get("total_bytes") == (2 << 20)
ok = ok and bool(ev[0].get("complete")) is False
ok = ok and int(ev[0].get("bytes_written", 0)) < (2 << 20)
sys.exit(0 if ok else 1)
PY
then pass "S10 oversized redirect body was not drained (bounded discard)"; else fail "S10 oversized redirect body summary=$BODY"; fi

# --- invalid redirect Location/targets -> dns_resolver_redirect_invalid (no request beyond initial).
set_resolver "$HOSTDNS"
ensure_pool_on || fail "S10 invalid redirect resolver not applied"
for lbl in redirbadmissing redirbadempty redirbadspace redirbadmulti redirbadhttp redirbadhttpsupper redirbadquery redirbademptyquery redirbadfragment redirbademptyfragment redirbaduserinfo redirbadip redirbadport redirbadnumeric redirbadhostname redirbadbackslash; do
  Q="${lbl}.s10-invalid-${lbl}.canary-r16i.invalid"
  probe_check "S10 redirect invalid $lbl fails SERVFAIL" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
  followup_assert "S10 redirect invalid $lbl sends only initial request (fresh connection)" "$HOPLOG" "$Q" 1 "/dns-query" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
  check_redirect_invalid_status "S10 redirect invalid $lbl"
done
# Other 3xx is not followed and keeps the existing protocol failure mapping.
Q="redirbadstatus300.s10-status300.canary-r16i.invalid"
probe_check "S10 non-followable 300 is not followed and fails SERVFAIL" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 300 redirect sends only initial request" "$HOPLOG" "$Q" 1 "/dns-query" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
T="$(rl status)"
check_eq "S10 non-followable 300 maps dns_pool_unavailable" "$T" 'd["data"]["dns"]["last_error"]' "dns_pool_unavailable"

# --- D21/redaction canaries for resolver, override, redirect Location/target and status mapping.
Q="redircanary.s10-canary-location.canary-r16i.invalid"
probe_check "S10 redirect with canary Location fails SERVFAIL" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 canary redirect sends only initial request" "$HOPLOG" "$Q" 1 "/dns-query" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
T="$(rl status)"
check_eq "S10 canary redirect last_error redirect_invalid" "$T" 'd["data"]["dns"]["last_error"]' "dns_resolver_redirect_invalid"
W="$(jval "$T" '",".join(d["data"]["warnings"])')"
check_contains "S10 status.warnings includes redirect_invalid" "$W" "dns_resolver_redirect_invalid"
D10="$(rl dns status)"
check_eq "S10 dns status has top-level redirect_invalid warning" "$D10" '"dns_resolver_redirect_invalid" in ",".join(d["data"]["warnings"])' "True"
check_eq "S10 dns status inner dns has no warnings field" "$D10" '"warnings" in d["data"]["dns"]' "False"
check_eq "S10 dns status dns.last_error redirect_invalid" "$D10" 'd["data"]["dns"].get("last_error","")' "dns_resolver_redirect_invalid"
DOC10="$(rl doctor)"
check_contains "S10 doctor reports redirect_invalid without Location" "$DOC10" "dns_resolver_redirect_invalid"
# diagnose is always policy_denied in all-proxy; switch briefly to targeted so
# the D21 scan covers a real successful diagnose/proposal rather than a refusal,
# then restore all-proxy before the rest of S10.
MODET="$(rl mode targeted)"
if [ "$(jval "$MODET" 'd["ok"]')" = "True" ]; then pass "S10 D21 diagnose cell entered targeted mode"; else fail "S10 targeted mode for diagnose failed: $MODET"; fi
sleep 0.3
DIAG10="$(rl diagnose 203.0.113.53:23456)"
check_eq "S10 diagnose succeeds in targeted mode" "$DIAG10" 'd["ok"]' "True"
check_eq "S10 diagnose emits an eligible proposal" "$DIAG10" 'bool(d["data"].get("eligible")) and bool(d["data"].get("proposal_id"))' "True"
check_absent "S10 diagnose hides resolver hostname" "$DIAG10" "resolver-v2.r16i3d.test"
rl mode all-proxy >/dev/null 2>&1
check_eq "S10 D21 diagnose cell restored all-proxy" "$(rl status)" 'd["data"]["mode"]' "all-proxy"
ensure_pool_on || fail "S10 DNS not applied after diagnose mode restore"
PV_S10="$(jval "$(rl status)" 'd["data"]["policy_version"]')"
TUN10="$(rl tun status)"
LOG10="$(docker exec "$A" cat /work/a-data/log/routelatch.log 2>/dev/null || true)"
STATE10="$(docker exec "$A" cat /work/a-data/state.json 2>/dev/null || true)"
LEASE10="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null || true)"
HELPERLOG10="$(docker exec "$A" cat /work/a-logs/helper.log 2>/dev/null || true)"
ENGINELOG10="$(docker exec "$A" cat /work/a-logs/engine.log 2>/dev/null || true)"
BK10="$(rl backup)"
BKPATH10="$(jval "$BK10" 'd["data"]["ref"]["path"]')"
BKRAW10="$(docker exec "$A" cat "$BKPATH10" 2>/dev/null || true)"
CFG10="$(docker exec "$A" cat /work/a-data/config.json 2>/dev/null || true)"
GET10="$(rl config get)"
{
  printf '%s\n' "$T"
  printf '%s\n' "$D10"
  printf '%s\n' "$TUN10"
  printf '%s\n' "$DOC10"
  printf '%s\n' "$DIAG10"
} >"$EVID/06-followup-status-doctor.txt"
for label in status dns_status tun_status doctor diagnose log state lease helper_log engine_log backup; do
  case "$label" in
    status) text="$T";; dns_status) text="$D10";; tun_status) text="$TUN10";; doctor) text="$DOC10";;
    diagnose) text="$DIAG10";; log) text="$LOG10";; state) text="$STATE10";; lease) text="$LEASE10";;
    helper_log) text="$HELPERLOG10";; engine_log) text="$ENGINELOG10";; backup) text="$BKRAW10";;
  esac
  for leak in "$HOSTDNS" "resolver-v2.r16i3d.test" "override-v2.r16i3d.test" "redirect-v2.r16i3d.test" "tlsfail-v2.r16i3d.test" "canary-r16i3d.invalid" "canary-path" "canary-location-query" "172.31.77.20:8450"; do
    check_absent "S10 D21 $label hides $leak" "$text" "$leak"
  done
done
check_absent "S10 backup has no dns_resolver key" "$BKRAW10" '"dns_resolver"'
check_absent "S10 backup has no dns_resolver_server_name key" "$BKRAW10" '"dns_resolver_server_name"'
check_absent "S10 backup has no redirect Location canary" "$BKRAW10" "canary-r16i3d.invalid"
check_contains "S10 config get remains explicit resolver display" "$GET10" "$HOSTDNS"
# The absence scans above must cover real content, not missing or empty files.
check_eq "S10 D21 state scan target is non-empty schema-2 state" "$STATE10" 'd.get("schema_version")' "2"
check_eq "S10 D21 lease scan target is a real on-pool lease" "$LEASE10" 'd["desired"]' "on-pool"
check_contains "S10 D21 log scan target is non-empty at log_level info" "$LOG10" "diagnose: kind=direct eligible=true"
check_contains "S10 D21 log scan captured a DNS failure warning" "$LOG10" "dns.upstream_failed"
if [ -n "$HELPERLOG10" ]; then pass "S10 D21 helper log scan target is non-empty"; else fail "S10 D21 helper log scan target is empty"; fi
if [ -n "$ENGINELOG10" ]; then pass "S10 D21 engine log scan target is non-empty"; else fail "S10 D21 engine log scan target is empty"; fi
if [ -n "$BKPATH10" ] && [ -n "$BKRAW10" ]; then pass "S10 D21 backup scan target exists and is non-empty"; else fail "S10 D21 backup scan target missing (path=$BKPATH10)"; fi
check_contains "S10 D21 backup scan target is a state envelope" "$BKRAW10" '"checksum"'
check_contains "S10 config file is the explicit resolver exception" "$CFG10" "$HOSTDNS"

# --- dead pool fails closed through hostname resolver with zero direct fallback.
docker exec "$B" sh -c 'pkill -f "[f]ixture socks" || true'
sleep 0.5
Q="s10-deadpool.canary-r16i.invalid"
probe_check "S10 dead pool with hostname resolver fails SERVFAIL" SERVFAIL - --server 203.0.113.53 --name "$Q" --qtype A --timeout 5
T="$(rl status)"
check_eq "S10 dead pool actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
check_eq "S10 dead pool state=error" "$T" 'd["data"]["dns"]["state"]' "error"
check_eq "S10 dead pool last_error=dns_pool_unavailable" "$T" 'd["data"]["dns"]["last_error"]' "dns_pool_unavailable"
W="$(jval "$T" '",".join(d["data"]["warnings"])')"
if printf '%s' "$W" | grep -q 'dns_pool_unavailable'; then pass "S10 dead pool warns dns_pool_unavailable"; else fail "S10 dead pool missing warning ($W)"; fi
if docker exec "$B" grep -q "s10-deadpool" /work/logs/direct-dns.log 2>/dev/null; then fail "S10 dead pool leaked direct DNS"; else pass "S10 dead pool zero direct DNS canary"; fi
canary_assert_zero "S10 dead pool query produced zero local canary DNS hits" "$CANARY_LOG"
LEASE_DEAD="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
check_eq "S10 dead pool keeps on-pool lease" "$LEASE_DEAD" 'd["desired"]' "on-pool"
check_eq "S10 dead pool keeps pool relay lease mode" "$LEASE_DEAD" 'd.get("dns_mode","")' "pool"

# Restore exits, lifecycle and original resolver/selection for later scenarios.
start_b_proc /work/fixture socks -addr :1080 -log /work/logs/socks-a.jsonl
start_b_proc /work/fixture socks -addr :1081 -log /work/logs/socks-b.jsonl
start_b_proc /work/fixture socks -addr :1083 -map resolver-v2.r16i3d.test:8450=127.0.0.1:8450,redirect-v2.r16i3d.test:8451=127.0.0.1:8451,tlsfail-v2.r16i3d.test:8444=127.0.0.1:8444 -log /work/logs/socks-followup.jsonl
sleep 1
rl dns off >/dev/null 2>&1
sleep 0.2
ON10="$(rl dns on)"
if [ "$(jval "$ON10" 'd["ok"]')" = "True" ]; then pass "S10 dns off/on recovers pool path after dead exit"; else fail "S10 recovery dns on failed: $ON10"; fi
ensure_pool_on || fail "S10 recovered DNS not applied"
Q="s10-recovered.canary-r16i.invalid"
probe_check "S10 recovered hostname resolver query succeeds" NOERROR 203.0.113.201 --server 203.0.113.53 --name "$Q" --qtype A --timeout 4
followup_assert "S10 recovered hostname query uses exit domain destination" "$HOPLOG" "$Q" 1 "/dns-query" "resolver-v2.r16i3d.test:8450" "resolver-v2.r16i3d.test"
if docker exec "$B" grep -q "s10-recovered" /work/logs/direct-dns.log 2>/dev/null; then fail "S10 recovery leaked direct"; else pass "S10 recovery query zero direct canary"; fi
check_eq "S10 lifecycle did not bump PolicyVersion" "$(rl status)" 'd["data"]["policy_version"]' "$PV_S10"
LEASE_S10_POST="$(docker exec "$A" cat /run/routelatch-tun/lease.json 2>/dev/null)"
RELAY_S10_POST="$(jval "$LEASE_S10_POST" 'd.get("dns_relay_target","")')"
if [ -n "$RELAY_S10_POST" ] && [ "$RELAY_S10_POST" = "$RELAY_S10_PRE" ]; then pass "S10 relay target stayed bound across DNS-only swaps"; else fail "S10 relay target changed: pre=$RELAY_S10_PRE post=$RELAY_S10_POST"; fi
check_eq "S10 lease remains on-pool after swaps" "$LEASE_S10_POST" 'd["desired"]' "on-pool"
check_eq "S10 status.tun.dns mirrors pool" "$(rl status)" 'd["data"]["tun"]["dns"]' "pool"
canary_assert_zero "S10 end-to-end local canary DNS received zero hits" "$CANARY_LOG"
if [ "$(docker exec "$A" sha256sum /etc/resolv.conf | awk '{print $1}')" = "$RESOLV_BASE" ]; then pass "S10 product container /etc/resolv.conf unchanged after all swaps"; else fail "S10 product /etc/resolv.conf changed"; fi
if [ "$(docker exec "$B" sha256sum /etc/resolv.conf | awk '{print $1}')" = "$RESOLV_B_BASE" ]; then pass "S10 exit container /etc/resolv.conf unchanged after all swaps"; else fail "S10 exit /etc/resolv.conf changed"; fi

# Restore original IP resolver and pool selection for S8/S9.
S10_CAPTURE=0
rl pool select "$AID" >/dev/null 2>&1 || true
rl pool remove "$FID" >/dev/null 2>&1 || true
BOOT10="$(rl config set dns.resolver "$RESOLVER_URL")"
if [ "$(jval "$BOOT10" 'd["ok"]')" = "True" ]; then pass "S10 restored original IP resolver for later scenarios"; else fail "S10 restore resolver failed: $BOOT10"; fi
LOGOFF="$(rl config set log_level none)"
if [ "$(jval "$LOGOFF" 'd["ok"]')" = "True" ]; then pass "S10 restored log_level none for later scenarios"; else fail "S10 restore log_level failed: $LOGOFF"; fi
ensure_pool_on || fail "S10 restore resolver not applied"
docker exec "$A" sh -c 'pkill -f "[f]local_canary_dns.py" || true' >/dev/null 2>&1 || true

# ---------------------------------------------------------------- scenario 8: engine.external
log "scenario 8: engine.external unsupported and fail-closed"
start_engine_ext() {
  docker exec -d "$A" sh -c "echo \$\$ > /work/a-logs/engine.pid; exec setpriv --reuid=1000 --regid=1000 --clear-groups env $RL_ENV $PROXY_ENV ROUTELATCH_XRAY_EXEC=/work/xray-external /usr/local/bin/routelatch --data-dir /work/a-data run --headless >>/work/a-logs/engine.log 2>&1"
  for _ in $(seq 1 120); do
    if rl status >/dev/null 2>&1; then return 0; fi
    sleep 0.25
  done
  return 1
}
edit_config() { # python dict snippet assignment lines via env values
  docker exec "$A" setpriv --reuid=1000 --regid=1000 --clear-groups python3 -c '
import json, sys
p = "/work/a-data/config.json"
d = json.load(open(p))
exec(sys.argv[1])
open(p, "w").write(json.dumps(d, indent=2) + "\n")
' "$1"
}
rl udp mode off >/dev/null 2>&1
rl tun off >/dev/null 2>&1
sleep 0.4
stop_engine
edit_config 'd["engine_external"]=True; d["udp_mode"]="off"; d["dns_via_pool"]=False; d["dns_resolver"]="https://172.31.77.20:8443/dns-query"; d["tun_enabled"]=False'
EXTOK=0
if start_engine_ext; then EXTOK=1; else echo "external engine start log: $(docker exec "$A" tail -20 /work/a-logs/engine.log 2>/dev/null)" >>"$EVID/run.log"; fi
if [ "$EXTOK" = "1" ]; then
  T="$(rl status)"
  check_eq "S8 engine.external reports external mode" "$T" 'd["data"]["engine"]["mode"]' "external"
  ON8="$(rl dns on)"; RC=$?
  if [ "$RC" -ne 0 ] && printf '%s' "$ON8" | grep -q '"dns_pool_unsupported"'; then pass "S8 dns on refused under engine.external (unsupported/dns_pool_unsupported)"; else fail "S8 dns on under external: rc=$RC out=$ON8"; fi
  check_eq "S8 engine.external leaves desired direct after refused dns on" "$(rl status)" 'd["data"]["dns"]["desired"]' "direct"
  stop_engine
  edit_config 'd["dns_via_pool"]=True'
  if start_engine_ext; then
    T="$(rl status)"
    check_eq "S8 persisted desired=pool under external actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
    check_eq "S8 persisted desired=pool under external state=error" "$T" 'd["data"]["dns"]["state"]' "error"
    check_contains "S8 persisted desired=pool under external warning" "$(jval "$T" '",".join(d["data"]["warnings"])')" "dns_pool_unsupported"
    check_eq "S8 external tun mirror=unavailable" "$T" 'd["data"]["tun"]["dns"]' "unavailable"
    if docker exec "$A" ip link show rl-tun0 >/dev/null 2>&1; then fail "S8 external created TUN"; else pass "S8 external creates no TUN/capture"; fi
    no_dns_serving_listeners "S8 external creates no DNS forwarder/listener UDP or TCP"
    if [ "$(docker exec "$A" sha256sum /etc/resolv.conf | awk '{print $1}')" = "$RESOLV_BASE" ]; then pass "S8 external left /etc/resolv.conf unchanged"; else fail "S8 external changed /etc/resolv.conf"; fi
  else
    fail "S8 external engine did not restart with persisted pool wish"
  fi
else
  blocked "S8 engine.external runtime cells (external engine binary did not start in this environment; see run.log)"
fi

# Restore normal embedded engine + pool for the compatibility scenario.
if [ "$EXTOK" = "1" ]; then stop_engine; fi
edit_config 'd["engine_external"]=False; d["udp_mode"]="on-block"; d["dns_via_pool"]=True; d["dns_resolver"]="https://172.31.77.20:8443/dns-query"'
start_engine || die "embedded engine did not restart after external checks"
if ! docker exec "$A" test -S /run/routelatch-tun/control.sock; then start_helper || die "helper did not start after external checks"; fi
rl tun on >/dev/null 2>&1 || true
for _ in $(seq 1 100); do T="$(rl status)"; [ "$(jval "$T" 'd["data"]["dns"]["state"]')" = "applied" ] && break; sleep 0.15; done
check_eq "S8 embedded pool restored after external checks" "$T" 'd["data"]["dns"]["state"]' "applied"

# ---------------------------------------------------------------- scenario 9: old helper / lease skew
log "scenario 9: old helper and lease incompatibility"
cat >"$WORK/old_helper.py" <<'PY'
#!/usr/bin/env python3
# Source-faithful old (pre-DNS) helper protocol fixture: reads only
# desired=on|off from the lease, rejects unknown DNS fields with bad_request,
# advertises no DNS capability, and reports phase-one direct DNS.
import json, os, socket, sys
SOCK = "/run/routelatch-tun/control.sock"
LEASE = "/run/routelatch-tun/lease.json"
LOG = "/work/a-logs/old-helper.log"
state = "off"
def log(obj):
    with open(LOG, "a") as f:
        f.write(json.dumps(obj) + "\n")
try:
    rec = json.load(open(LEASE))
    if rec.get("desired") in ("on", "off"):
        state = "on" if rec.get("desired") == "on" else "off"
        log({"event": "lease_accepted", "desired": rec.get("desired")})
    else:
        log({"event": "lease_rejected", "desired": rec.get("desired")})
except Exception as e:
    log({"event": "lease_none", "error": type(e).__name__})
try: os.unlink(SOCK)
except FileNotFoundError: pass
srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
srv.bind(SOCK)
os.chmod(SOCK, 0o600)
srv.listen(8)
log({"event": "listen", "initial_state": state})
def status_obj():
    return {"desired": state == "on", "state": state, "dns": "direct"}
def udp_view(mode="on-block"):
    route = {"off": "direct", "on-block": "proxied", "on-fallback": "proxied"}.get(mode, "blocked")
    return {"udp_mode": mode, "udp_applied_route": route, "udp_state": "applied", "udp_last": {}}
while True:
    c, _ = srv.accept()
    try:
        data = b""
        while not data.endswith(b"\n"):
            chunk = c.recv(4096)
            if not chunk: break
            data += chunk
        req = json.loads(data.decode())
        log({"event": "request", "cmd": req.get("cmd"), "has_dns_fields": "dns_mode" in req or "dns_target" in req})
        if "dns_mode" in req or "dns_target" in req:
            resp = {"ok": False, "error": "bad_request", "status": status_obj(), "socks_address": "127.0.0.1:8318"}
        else:
            cmd = req.get("cmd")
            if cmd == "status":
                resp = {"ok": True, "status": status_obj(), "socks_address": "127.0.0.1:8318"}
            elif cmd == "enable":
                state = "on"
                resp = {"ok": True, "status": status_obj(), "socks_address": "127.0.0.1:8318"}
            elif cmd == "disable":
                state = "off"
                resp = {"ok": True, "status": status_obj(), "socks_address": "127.0.0.1:8318"}
            elif cmd == "configure":
                mode = req.get("udp_mode") or "on-block"
                resp = {"ok": True, "status": status_obj(), "socks_address": "127.0.0.1:8318", "udp": udp_view(mode)}
            else:
                resp = {"ok": False, "error": "unknown_command", "status": status_obj(), "socks_address": "127.0.0.1:8318"}
        c.sendall((json.dumps(resp) + "\n").encode())
    except Exception as e:
        log({"event": "error", "error": type(e).__name__})
    finally:
        c.close()
PY
chmod +x "$WORK/old_helper.py"
# Stop the real helper and engine; seed a pool lease for the old helper.
stop_engine
HP="$(helper_pid)"; docker exec "$A" sh -c "kill -9 $HP 2>/dev/null || true"; sleep 0.3
docker exec "$A" rm -f /run/routelatch-tun/control.sock
POOL_LEASE='{"desired":"on-pool","dns_mode":"pool","dns_relay_target":"127.0.0.1:53535","dns_forwarder_target":"127.0.0.1:53536","dns_capability":"dns-v1","boot_id":"testboot","pid":1,"interface":"rl-tun0","since":"2026-12-21T00:00:00Z"}'
printf '%s\n' "$POOL_LEASE" | docker exec -i "$A" sh -c 'cat > /run/routelatch-tun/lease.json; chown 1000:1000 /run/routelatch-tun/lease.json'
docker exec "$A" rm -f /work/a-logs/old-helper.log
docker exec -d "$A" sh -c 'echo $$ > /work/a-logs/old-helper.pid; exec setpriv --reuid=1000 --regid=1000 --clear-groups python3 /work/old_helper.py'
for _ in $(seq 1 40); do docker exec "$A" test -S /run/routelatch-tun/control.sock && break; sleep 0.1; done
sleep 0.2
OLDLOG="$(docker exec "$A" cat /work/a-logs/old-helper.log 2>/dev/null)"
check_contains "S9 old helper rejected the pool lease instead of adopting it" "$OLDLOG" "lease_rejected"
if docker exec "$A" ip link show rl-tun0 >/dev/null 2>&1; then fail "S9 old helper created direct DNS coverage from pool lease"; else pass "S9 old helper created no TUN coverage from pool lease"; fi
# New engine + old helper with DNS off works phase-one and omits DNS fields.
edit_config 'd["dns_via_pool"]=False; d["dns_resolver"]="https://172.31.77.20:8443/dns-query"; d["tun_enabled"]=False'
start_engine || die "engine did not start against old helper"
ON9="$(rl dns on)"; RC=$?
if [ "$RC" -ne 0 ] && printf '%s' "$ON9" | grep -q '"dns_pool_unsupported"'; then pass "S9 dns on with old helper is unsupported/dns_pool_unsupported"; else fail "S9 dns on with old helper: rc=$RC out=$ON9"; fi
check_eq "S9 old helper status has no pool DNS support (desired stays direct)" "$(rl status)" 'd["data"]["dns"]["desired"]' "direct"
TUN9="$(rl tun on)"; RC=$?
if [ "$RC" -eq 0 ]; then pass "S9 new engine + old helper tun on (phase-one) exits 0"; else fail "S9 tun on with old helper failed: $TUN9"; fi
sleep 0.3
T="$(rl status)"
check_eq "S9 phase-one TUN state on via old helper" "$T" 'd["data"]["tun"]["state"]' "on"
check_eq "S9 phase-one status.tun.dns=direct" "$T" 'd["data"]["tun"]["dns"]' "direct"
OLDLOG="$(docker exec "$A" cat /work/a-logs/old-helper.log 2>/dev/null)"
if printf '%s' "$OLDLOG" | grep -q '"cmd": "enable"'; then pass "S9 old helper accepted phase-one enable"; else fail "S9 old helper did not receive enable: $OLDLOG"; fi
if printf '%s' "$OLDLOG" | grep -q '"has_dns_fields": true'; then fail "S9 new engine sent DNS fields to old helper while DNS off"; else pass "S9 new engine omitted DNS fields from old-helper requests"; fi
# New engine with persisted desired=pool while old helper holds phase-one TUN:
# unsupported, no direct fallback. Keep the old helper's on state across the
# engine restart (its process is still alive) and persist the pool wish.
stop_engine
edit_config 'd["dns_via_pool"]=True; d["tun_enabled"]=True'
start_engine || die "engine did not start with persisted pool wish against old helper"
T="$(rl status)"
check_eq "S9 persisted pool wish with old helper actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
check_eq "S9 persisted pool wish with old helper state=error" "$T" 'd["data"]["dns"]["state"]' "error"
check_contains "S9 persisted pool wish with old helper warns dns_pool_unsupported" "$(jval "$T" '",".join(d["data"]["warnings"])')" "dns_pool_unsupported"
check_eq "S9 old helper pool wish mirror=unavailable" "$T" 'd["data"]["tun"]["dns"]' "unavailable"
OLDLOG="$(docker exec "$A" cat /work/a-logs/old-helper.log 2>/dev/null)"
if printf '%s' "$OLDLOG" | grep -Eq '"cmd": "(enable|configure)".*"has_dns_fields": true'; then fail "S9 engine sent DNS pool fields to old helper instead of refusing"; else pass "S9 engine refused pool DNS before sending DNS fields to old helper"; fi

# ---------------------------------------------------------------- gated tests and unit seams
log "gated Go tests and seam coverage"
mkdir -p "$WORK/gocache"
sed "s#$REPO#/repo#g" "$REPO/.build/xray-core/overlay.json" > "$WORK/overlay-container.json"
docker run --rm --privileged --network none \
  -v "$REPO:/repo:ro" -v "$WORK/gocache:/gocache" -v "$WORK/overlay-container.json:/overlay.json:ro" \
  -w /repo \
  -e PATH=/repo/.toolchain/go/bin:/usr/sbin:/usr/bin:/sbin:/bin -e GOTOOLCHAIN=local \
  -e GOMODCACHE=/repo/.toolchain/modcache -e GOCACHE=/gocache -e GOFLAGS= -e CGO_ENABLED=0 \
  -e RL_TUN_TEST=1 -e RL_TUN_ISOLATED_NETNS=1 \
  "$IMG" go test -count=1 -v -mod=readonly \
    -modfile=/repo/.build/xray-core/overlay.mod -overlay=/overlay.json \
    -run '^(TestR16I1FRelayBindFailureAbortsEnableAndAdoptWithRealCore|TestServiceRelayBindFailureAbortsEnableAndAdopt|TestClientOldHelperPhaseOneAndPoolSkew|TestLeaseDesiredTokenAndHelperCompatibility)$' \
    ./internal/tun >"$EVID/80-gated-internal-tun.txt" 2>&1
if grep -q '^ok' "$EVID/80-gated-internal-tun.txt" && grep -q '^--- PASS: TestR16I1FRelayBindFailureAbortsEnableAndAdoptWithRealCore' "$EVID/80-gated-internal-tun.txt"; then
  pass "S5 relay bind failure aborts enable/adopt without core/TUN or direct fallback (gated real-core + unit)"
  pass "S9 old-helper/lease protocol skew seam tests pass (unit)"
else
  fail "gated internal/tun relay bind / skew tests failed (see 80-gated-internal-tun.txt)"
fi
mkdir -p "$WORK/repo-build" "$WORK/accept-gocache"
docker run --rm --init --user 1000:1000 --network none \
  -v "$REPO:/repo:ro" -v "$WORK/repo-build:/repo/.build" -v "$WORK/accept-gocache:/gocache" \
  -w /repo \
  -e PATH=/repo/.toolchain/go/bin:/usr/sbin:/usr/bin:/sbin:/bin -e GOTOOLCHAIN=local \
  -e GOMODCACHE=/repo/.toolchain/modcache -e GOCACHE=/gocache -e GOFLAGS= -e CGO_ENABLED=0 \
  -e RL_ACCEPT_DNS_TEST=1 -e RL_ACCEPT_DNS_ISOLATED=1 \
  "$IMG" go test -count=1 -v -run '^(TestR16I1FCLIStatusD21BackupAndMapping|TestR16I3DDNSFollowupCLIStatusD21Backup)$' ./internal/acceptance >"$EVID/81-gated-acceptance.txt" 2>&1
if grep -q '^ok' "$EVID/81-gated-acceptance.txt" && grep -q '^PASS R16I3D' "$EVID/81-gated-acceptance.txt" && ! grep -qi 'SKIP' "$EVID/81-gated-acceptance.txt"; then
  pass "shipped-binary DNS acceptance cells pass (R16-I-1F mapping plus R16-I-3D CLI/status/D21/backup/server-name surface)"
else
  fail "gated acceptance DNS cell failed or skipped (see 81-gated-acceptance.txt)"
fi
( cd "$REPO" && GOFLAGS= CGO_ENABLED=0 "$GO" test -count=1 -v -run '^TestDNSMenu' ./internal/trayui ) >"$EVID/82-tray-dns.txt" 2>&1
if grep -q '^ok' "$EVID/82-tray-dns.txt"; then
  pass "tray DNS status line/toggle/D21 offline unit coverage"
else
  fail "tray DNS unit coverage failed (see 82-tray-dns.txt)"
fi

# ---------------------------------------------------------------- done
log "done"
if [ "$FAILS" -ne 0 ] || [ "$BLOCKED" -ne 0 ]; then
  echo "harness failed: fail=$FAILS blocked=$BLOCKED" >&2
  exit 1
fi
