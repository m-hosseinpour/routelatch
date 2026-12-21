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
# disposable container by run-gated-tests.sh so their evidence is captured too.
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
subjectAltName=IP:172.31.77.20,IP:fd00:77::20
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
expect_cli_fail "S2 hostname resolver rejected" config set dns.resolver https://example.com/dns-query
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

# Protocol/HTTP failures: malformed, mismatched, redirect, bad status/media-type.
for label in malformed wrongid wrongq redir status500 badtype; do
  probe_check "S4 $label response is rejected with SERVFAIL" SERVFAIL - --server 203.0.113.53 --name "$label.canary-r16i.invalid" --qtype A --timeout 4
done
T="$(rl status)"
check_eq "S4 protocol failure status actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
check_eq "S4 protocol failure status state=error" "$T" 'd["data"]["dns"]["state"]' "error"
if printf '%s' "$(jval "$T" '",".join(d["data"]["warnings"])')" | grep -q 'dns_pool_unavailable'; then pass "S4 protocol failure warns dns_pool_unavailable"; else fail "S4 protocol failure missing dns_pool_unavailable warning"; fi
if docker exec "$B" grep -Eq "(malformed|wrongid|wrongq|redir|status500|badtype)" /work/logs/direct-dns.log 2>/dev/null; then fail "S4 protocol failures leaked direct"; else pass "S4 protocol failures zero direct canary"; fi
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
edit_config_dns() { # resolver url (empty allowed)
  docker exec "$A" setpriv --reuid=1000 --regid=1000 --clear-groups python3 -c '
import json, sys
p = "/work/a-data/config.json"
d = json.load(open(p))
d["dns_via_pool"] = True
d["dns_resolver"] = sys.argv[1]
open(p, "w").write(json.dumps(d, indent=2) + "\n")
' "$1"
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
edit_config_dns "https://example.com/dns-query"
start_engine || die "engine did not start with invalid resolver"
T="$(rl status)"
check_eq "S5 persisted invalid resolver actual=unavailable" "$T" 'd["data"]["dns"]["actual"]' "unavailable"
check_eq "S5 persisted invalid resolver state=error" "$T" 'd["data"]["dns"]["state"]' "error"
check_eq "S5 persisted invalid resolver enum=invalid" "$T" 'd["data"]["dns"]["resolver"]' "invalid"
check_contains "S5 persisted invalid resolver warning" "$(jval "$T" '",".join(d["data"]["warnings"])')" "dns_resolver_invalid"
probe_check "S5 invalid resolver gives SERVFAIL on pool rule" SERVFAIL - --server 203.0.113.53 --name s5-invalid-resolver.canary-r16i.invalid --qtype A --timeout 4
if docker exec "$B" grep -q "s5-invalid-resolver" /work/logs/direct-dns.log 2>/dev/null; then fail "S5 invalid resolver leaked direct"; else pass "S5 invalid resolver zero direct canary"; fi
stop_engine
edit_config_dns "https://172.31.77.20:8443/dns-query"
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
if [ -z "$LOG7" ]; then pass "S7 logLevel none log file is empty (no query metadata)"; else fail "S7 log file not empty at logLevel none: ${#LOG7} bytes"; fi
# Log file exists is not required; when present it was scanned above.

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
docker run --rm --network none \
  -v "$REPO:/repo:ro" -v "$WORK/repo-build:/repo/.build" -v "$WORK/accept-gocache:/gocache" \
  -w /repo \
  -e PATH=/repo/.toolchain/go/bin:/usr/sbin:/usr/bin:/sbin:/bin -e GOTOOLCHAIN=local \
  -e GOMODCACHE=/repo/.toolchain/modcache -e GOCACHE=/gocache -e GOFLAGS= -e CGO_ENABLED=0 \
  -e RL_ACCEPT_DNS_TEST=1 \
  "$IMG" go test -count=1 -v -run '^TestR16I1FCLIStatusD21BackupAndMapping$' ./internal/acceptance >"$EVID/81-gated-acceptance.txt" 2>&1
if grep -q '^ok' "$EVID/81-gated-acceptance.txt"; then
  pass "shipped-binary DNS acceptance cell passes (CLI/status/D21/backup/restore/stopped mapping)"
else
  fail "gated acceptance DNS cell failed (see 81-gated-acceptance.txt)"
fi
( cd "$REPO" && GOFLAGS= CGO_ENABLED=0 "$GO" test -count=1 -v -run '^TestDNSMenu' ./internal/trayui ) >"$EVID/82-tray-dns.txt" 2>&1
if grep -q '^ok' "$EVID/82-tray-dns.txt"; then
  pass "tray DNS status line/toggle/D21 offline unit coverage"
else
  fail "tray DNS unit coverage failed (see 82-tray-dns.txt)"
fi

# ---------------------------------------------------------------- done
log "done"
