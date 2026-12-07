#!/usr/bin/env python3
"""Destination-free AF_PACKET observer for TCP/UDP port 443 on loopback."""
import json
import signal
import socket
import struct
import sys
import time

stop = False


def _stop(*_):
    global stop
    stop = True


signal.signal(signal.SIGTERM, _stop)
signal.signal(signal.SIGINT, _stop)


def parse(frame):
    if len(frame) < 14:
        return None
    etype = struct.unpack("!H", frame[12:14])[0]
    off = 14
    if etype == 0x0800:
        if len(frame) < off + 20:
            return None
        ihl = (frame[off] & 0x0F) * 4
        proto = frame[off + 9]
        total = struct.unpack("!H", frame[off + 2:off + 4])[0]
        uoff = off + ihl
        payload_len = total - ihl
        family = "ipv4"
    elif etype == 0x86DD:
        if len(frame) < off + 40:
            return None
        proto = frame[off + 6]
        payload_len = struct.unpack("!H", frame[off + 4:off + 6])[0]
        uoff = off + 40
        family = "ipv6"
    else:
        return None
    if proto not in (6, 17) or len(frame) < uoff + (20 if proto == 6 else 8):
        return None
    sport, dport = struct.unpack("!HH", frame[uoff:uoff + 4])
    return proto, sport, dport, payload_len, uoff, family


def blank():
    return {"packets": 0, "client_to_server": 0, "server_to_client": 0,
            "payload_max": 0, "payload_bytes": 0}


def main():
    out = sys.argv[1]
    seconds = float(sys.argv[2]) if len(sys.argv) > 2 else 4.0
    summary = {
        "observer": "af_packet_lo",
        "filter": "port_443",
        "window_seconds": seconds,
        "udp": blank(),
        "tcp": dict(blank(), syn_packets=0, payload_packets=0, payload_lengths=[]),
        "quic_long_header_packets": 0,
        "quic_initial_packets": 0,
        "quic_versions": [],
        "family": {"ipv4": {"udp": blank(), "tcp": dict(blank(), syn_packets=0, payload_packets=0, payload_lengths=[])},
                   "ipv6": {"udp": blank(), "tcp": dict(blank(), syn_packets=0, payload_packets=0, payload_lengths=[])}},
    }
    sock = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(3))
    sock.bind(("lo", 0))
    sock.settimeout(0.25)
    deadline = time.monotonic() + seconds
    while not stop and time.monotonic() < deadline:
        try:
            frame = sock.recv(65535)
        except socket.timeout:
            continue
        except OSError:
            break
        parsed = parse(frame)
        if not parsed:
            continue
        proto, sport, dport, payload_len, uoff, family = parsed
        if dport != 443 and sport != 443:
            continue
        kind = "udp" if proto == 17 else "tcp"
        entry = summary[kind]
        fam = summary["family"][family][kind]
        entry["packets"] += 1
        fam["packets"] += 1
        to_server = dport == 443
        if kind == "udp":
            data_len = max(0, payload_len - 8)
            header = 8
        else:
            header = (frame[uoff + 12] >> 4) * 4
            data_len = max(0, payload_len - header)
        if to_server:
            entry["client_to_server"] += 1
            fam["client_to_server"] += 1
            entry["payload_max"] = max(entry["payload_max"], data_len)
            fam["payload_max"] = max(fam["payload_max"], data_len)
            if kind == "udp":
                entry["payload_bytes"] += data_len
                fam["payload_bytes"] += data_len
                data = frame[uoff + 8:]
                if data and data[0] & 0x80:
                    summary["quic_long_header_packets"] += 1
                    if len(data) >= 5:
                        version = data[1:5].hex()
                        if version not in summary["quic_versions"]:
                            summary["quic_versions"].append(version)
                        if (data[0] & 0x30) >> 4 == 0:
                            summary["quic_initial_packets"] += 1
            else:
                flags = frame[uoff + 13]
                if flags & 0x02:
                    entry["syn_packets"] += 1
                    fam["syn_packets"] = fam.get("syn_packets", 0) + 1
                if data_len > 0:
                    entry["payload_packets"] += 1
                    entry["payload_bytes"] += data_len
                    fam["payload_packets"] = fam.get("payload_packets", 0) + 1
                    fam["payload_bytes"] += data_len
                    if len(entry["payload_lengths"]) < 8:
                        entry["payload_lengths"].append(data_len)
        else:
            entry["server_to_client"] += 1
            fam["server_to_client"] += 1
    with open(out, "w", encoding="utf-8") as f:
        json.dump(summary, f, sort_keys=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
