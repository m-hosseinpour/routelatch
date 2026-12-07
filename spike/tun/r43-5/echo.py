#!/usr/bin/env python3
"""Disposable UDP echo fixture for R43-5. Logs only datagram lengths."""
import json
import socket
import sys

addr, port, label = sys.argv[1], int(sys.argv[2]), sys.argv[3]
family = socket.AF_INET6 if ":" in addr else socket.AF_INET
sock = socket.socket(family, socket.SOCK_DGRAM)
sock.bind((addr, port))
print(json.dumps({"event": "listening", "label": label, "family": family.name}), flush=True)
while True:
    data, peer = sock.recvfrom(65535)
    print(json.dumps({"event": "datagram", "label": label, "len": len(data)}), flush=True)
    sock.sendto(data, peer)
