#!/usr/bin/env python3
"""SOCKS5 UDP ASSOCIATE echo probe (disposable R43-5 fixture)."""
import json
import socket
import struct
import sys
import time


def recv_exact(sock, n):
    buf = b""
    while len(buf) < n:
        chunk = sock.recv(n - len(buf))
        if not chunk:
            raise ConnectionError("eof")
        buf += chunk
    return buf


def read_addr(sock, atyp):
    if atyp == 1:
        host = socket.inet_ntop(socket.AF_INET, recv_exact(sock, 4))
    elif atyp == 4:
        host = socket.inet_ntop(socket.AF_INET6, recv_exact(sock, 16))
    elif atyp == 3:
        ln = recv_exact(sock, 1)[0]
        host = recv_exact(sock, ln).decode("ascii", "replace")
    else:
        raise ValueError("unknown atyp %#x" % atyp)
    port = struct.unpack("!H", recv_exact(sock, 2))[0]
    return host, port


def header(host, port):
    out = bytearray([0, 0, 0])
    packed = socket.inet_pton(socket.AF_INET6 if ":" in host else socket.AF_INET, host)
    if len(packed) == 4:
        out += b"\x01" + packed
    else:
        out += b"\x04" + packed
    out += struct.pack("!H", port)
    return bytes(out)


def emit(obj):
    print(json.dumps(obj, sort_keys=True), flush=True)


def main():
    socks = sys.argv[1]
    dest = sys.argv[2]
    port = int(sys.argv[3])
    size = int(sys.argv[4])
    timeout = float(sys.argv[5]) if len(sys.argv) > 5 else 10.0
    shost, sport = socks.rsplit(":", 1)
    payload = bytes((i * 37 + 11) % 256 for i in range(size))

    stage = "control_connect"
    try:
        ctrl = socket.create_connection((shost, int(sport)), timeout=5)
        ctrl.settimeout(timeout)
        stage = "greeting"
        ctrl.sendall(b"\x05\x01\x00")
        greet = recv_exact(ctrl, 2)
        if greet != b"\x05\x00":
            emit({"ok": False, "stage": "greeting", "reply": greet.hex()})
            return 2
        stage = "associate"
        ctrl.sendall(b"\x05\x03\x00\x01\x00\x00\x00\x00\x00\x00")
        head = recv_exact(ctrl, 4)
        if head[0] != 5 or head[1] != 0:
            emit({"ok": False, "stage": "associate", "reply": head.hex()})
            return 2
        relay_host, relay_port = read_addr(ctrl, head[3])
        stage = "relay_setup"
        relay = socket.getaddrinfo(relay_host, relay_port, 0, socket.SOCK_DGRAM)[0][4]
        client = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        client.settimeout(timeout)
        packet = header(dest, port) + payload
        stage = "datagram"
        started = time.monotonic()
        client.sendto(packet, relay)
        raw = None
        while True:
            raw, _ = client.recvfrom(65535)
            # Ignore a relay packet that does not belong to this exchange.
            if len(raw) >= 4 and raw[3] in (1, 3, 4):
                break
        elapsed = (time.monotonic() - started) * 1000
    except socket.timeout:
        # Keep a control/associate timeout distinct from a genuine
        # no-datagram receive timeout; only the latter can support a
        # no-fallback control when paired with unchanged echo logs.
        sent = len(payload) if stage == "datagram" else 0
        emit({"ok": False, "stage": stage + "_timeout", "sent": sent, "received": 0})
        return 1
    except OSError as exc:
        emit({"ok": False, "stage": "socket_error", "error": exc.__class__.__name__})
        return 2

    off = 4
    if raw[3] == 1:
        off += 4
    elif raw[3] == 4:
        off += 16
    elif raw[3] == 3:
        off += 1 + raw[4]
    off += 2
    got = raw[off:]
    emit({
        "ok": got == payload,
        "stage": "echo",
        "sent": len(payload),
        "received": len(got),
        "byte_identical": got == payload,
        "rtt_ms": round(elapsed, 2),
    })
    return 0 if got == payload else 1


if __name__ == "__main__":
    sys.exit(main())
