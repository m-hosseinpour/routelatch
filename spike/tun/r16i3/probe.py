#!/usr/bin/env python3
"""R16-I-2 disposable DNS client probe. It is not product code.

Sends one DNS query over UDP or TCP and prints one JSON result line. It can
optionally use the same interface pinning systemd-resolved applies
(IP_UNICAST_IF / IPV6_UNICAST_IF) to compare capture behavior.
"""
import argparse
import hashlib
import json
import os
import random
import socket
import struct
import sys
import time

RCODES = {0: "NOERROR", 1: "FORMERR", 2: "SERVFAIL", 3: "NXDOMAIN", 4: "NOTIMP", 5: "REFUSED"}
QTYPES = {"A": 1, "AAAA": 28, "TXT": 16, "MX": 15, "SRV": 33}


def build_query(qid, name, qtype, edns, do_bit):
    header = struct.pack("!HHHHHH", qid, 0x0100, 1, 0, 0, 1 if edns else 0)
    q = b"".join(bytes([len(p)]) + p.encode("ascii") for p in name.rstrip(".").split(".")) + b"\x00"
    msg = header + q + struct.pack("!HH", QTYPES[qtype], 1)
    if edns:
        ttl = 0x8000 if do_bit else 0
        msg += b"\x00" + struct.pack("!HHIH", 41, edns, ttl, 0)
    return msg


def skip_name(msg, off):
    labels = []
    jumped = False
    end = None
    while True:
        if off >= len(msg):
            raise ValueError("short name")
        ln = msg[off]
        if ln == 0:
            if not jumped:
                end = off + 1
            break
        if ln & 0xC0 == 0xC0:
            if off + 1 >= len(msg):
                raise ValueError("short pointer")
            if not jumped:
                end = off + 2
            ptr = ((ln & 0x3F) << 8) | msg[off + 1]
            if ptr >= off:
                raise ValueError("forward pointer")
            off = ptr
            jumped = True
            continue
        if ln & 0xC0:
            raise ValueError("bad label")
        labels.append(msg[off + 1:off + 1 + ln].decode("latin1"))
        off += 1 + ln
    return ".".join(labels), end


def parse_answer(msg, qid):
    if len(msg) < 12:
        raise ValueError("short response")
    rid, flags, qd, an, ns, ar = struct.unpack("!HHHHHH", msg[:12])
    off = 12
    for _ in range(qd):
        _, off = skip_name(msg, off)
        off += 4
    answers = []
    for _ in range(an):
        name, off = skip_name(msg, off)
        rtype, rclass, ttl, rdlen = struct.unpack("!HHIH", msg[off:off + 10])
        off += 10
        rdata = msg[off:off + rdlen]
        off += rdlen
        if rtype == 1 and rdlen == 4:
            answers.append({"name": name, "type": "A", "ttl": ttl, "value": socket.inet_ntop(socket.AF_INET, rdata)})
        elif rtype == 28 and rdlen == 16:
            answers.append({"name": name, "type": "AAAA", "ttl": ttl, "value": socket.inet_ntop(socket.AF_INET6, rdata)})
        elif rtype == 16:
            pos = 0
            chunks = []
            while pos < len(rdata):
                ln = rdata[pos]
                pos += 1
                chunks.append(rdata[pos:pos + ln])
                pos += ln
            data = b"".join(chunks)
            answers.append({
                "name": name, "type": "TXT", "ttl": ttl, "txt_len": len(data),
                "sha256": hashlib.sha256(data).hexdigest()[:16],
                "preview": data[:24].decode("latin1"),
            })
        else:
            answers.append({"name": name, "type": rtype, "ttl": ttl, "rdlen": rdlen})
    return {
        "rid": rid,
        "qid_matches": rid == qid,
        "rcode": RCODES.get(flags & 0xF, str(flags & 0xF)),
        "rcode_num": flags & 0xF,
        "tc": bool(flags & 0x0200),
        "ad": bool(flags & 0x0020),
        "answers": answers,
        "counts": {"qd": qd, "an": an, "ns": ns, "ar": ar},
        "response_bytes": len(msg),
    }


def apply_unicast_if(sock, args, family):
    if args.unicast_if:
        ifindex = socket.if_nametoindex(args.unicast_if)
        # socket_set_unicast_if(): both options take the ifindex in network byte order.
        be = struct.pack("!I", ifindex)
        if family == socket.AF_INET:
            sock.setsockopt(socket.IPPROTO_IP, 50, be)  # IP_UNICAST_IF
        else:
            sock.setsockopt(socket.IPPROTO_IPV6, 76, be)  # IPV6_UNICAST_IF


def bind_to_ifindex(sock, name):
    ifindex = socket.if_nametoindex(name)
    # socket_bind_to_ifindex(): SO_BINDTOIFINDEX with a native int ifindex.
    sock.setsockopt(socket.SOL_SOCKET, 62, struct.pack("=i", ifindex))


def unbind_from_ifindex(sock):
    # socket_bind_to_ifindex(fd, 0): SO_BINDTODEVICE with NULL/empty name.
    try:
        sock.setsockopt(socket.SOL_SOCKET, 25, b"")
    except OSError:
        pass


def tcp_query(args, packet, timeout):
    fam = socket.AF_INET6 if ":" in args.server else socket.AF_INET
    s = socket.socket(fam, socket.SOCK_STREAM)
    s.settimeout(timeout)
    try:
        apply_unicast_if(s, args, fam)
        if args.bind_ifindex:
            # Mirror resolved's TCP connect: temporarily bind ifindex around connect().
            bind_to_ifindex(s, args.bind_ifindex)
        try:
            s.connect((args.server, args.port))
        finally:
            if args.bind_ifindex:
                unbind_from_ifindex(s)
    except OSError as exc:
        s.close()
        return None, f"connect: {exc}"
    try:
        s.sendall(struct.pack("!H", len(packet)) + packet)
        hdr = b""
        while len(hdr) < 2:
            chunk = s.recv(2 - len(hdr))
            if not chunk:
                return None, "short length prefix"
            hdr += chunk
        ln = struct.unpack("!H", hdr)[0]
        data = b""
        while len(data) < ln:
            chunk = s.recv(ln - len(data))
            if not chunk:
                return None, "short tcp response"
            data += chunk
        return data, None
    except OSError as exc:
        return None, f"tcp: {exc}"
    finally:
        s.close()


def udp_query(args, packet, timeout):
    fam = socket.AF_INET6 if ":" in args.server else socket.AF_INET
    s = socket.socket(fam, socket.SOCK_DGRAM)
    s.settimeout(timeout)
    try:
        apply_unicast_if(s, args, fam)
        if args.unicast_if or args.bind_ifindex:
            # A connected socket lets IP_UNICAST_IF/SO_BINDTOIFINDEX take part in
            # the route decision, as resolved's connected UDP path does.
            if args.bind_ifindex:
                bind_to_ifindex(s, args.bind_ifindex)
            try:
                s.connect((args.server, args.port))
            finally:
                if args.bind_ifindex:
                    unbind_from_ifindex(s)
            s.send(packet)
            data = s.recv(65535)
        else:
            s.sendto(packet, (args.server, args.port))
            data, _ = s.recvfrom(65535)
        return data, None
    except OSError as exc:
        return None, f"udp: {exc}"
    finally:
        s.close()


def run_query(args):
    qid = args.qid if args.qid is not None else random.getrandbits(16)
    packet = build_query(qid, args.name, args.qtype, args.edns_size, args.do)
    started = time.time()
    transport = "tcp" if args.tcp else "udp"
    data, err = (tcp_query(args, packet, args.timeout) if args.tcp
                 else udp_query(args, packet, args.timeout))
    out = {
        "name": args.name, "qtype": args.qtype, "transport": transport,
        "unicast_if": args.unicast_if, "bind_ifindex": args.bind_ifindex,
        "qid": qid, "edns_size": args.edns_size,
    }
    if err:
        out.update({"ok": False, "stage": "exchange", "error": err,
                    "ms": int((time.time() - started) * 1000)})
        return out
    try:
        parsed = parse_answer(data, qid)
    except Exception as exc:
        out.update({"ok": False, "stage": "parse", "error": str(exc),
                    "ms": int((time.time() - started) * 1000)})
        return out
    out.update(parsed)
    out.update({"ok": True, "stage": "done", "ms": int((time.time() - started) * 1000)})
    if args.tcp_on_tc and not args.tcp and parsed["tc"]:
        targs = argparse.Namespace(**vars(args))
        targs.tcp = True
        targs.tcp_on_tc = False
        second = run_query(targs)
        second["udp_tc"] = True
        second["transport"] = "tcp-after-tc"
        return second
    return out


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--server", required=True)
    p.add_argument("--port", type=int, default=53)
    p.add_argument("--name", required=True)
    p.add_argument("--qtype", choices=list(QTYPES), default="A")
    p.add_argument("--tcp", action="store_true")
    p.add_argument("--tcp-on-tc", action="store_true")
    p.add_argument("--timeout", type=float, default=3.0)
    p.add_argument("--edns-size", type=int, default=0)
    p.add_argument("--do", action="store_true")
    p.add_argument("--qid", type=int, default=None)
    p.add_argument("--unicast-if", default="")
    p.add_argument("--bind-ifindex", default="")
    args = p.parse_args()
    print(json.dumps(run_query(args), sort_keys=True))


if __name__ == "__main__":
    main()
