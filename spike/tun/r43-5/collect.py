#!/usr/bin/env python3
"""Collect one R43-5 scenario into destination-free aggregate evidence."""
import argparse
import json


def load(path):
    if not path:
        return None
    try:
        with open(path, encoding="utf-8") as f:
            return json.load(f)
    except (OSError, ValueError):
        return None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", required=True)
    ap.add_argument("--scenario", required=True)
    ap.add_argument("--probe")
    ap.add_argument("--sniff")
    ap.add_argument("--pcap")
    ap.add_argument("--echo")
    ap.add_argument("--product")
    ap.add_argument("--pool")
    ap.add_argument("--note")
    args = ap.parse_args()

    out = {"scenario": args.scenario}
    probe = load(args.probe)
    if probe is not None:
        out["probe"] = probe
    sniff = load(args.sniff)
    if sniff is not None:
        out["udp443_observer"] = sniff
    pcap = load(args.pcap)
    if pcap is not None:
        out["tcp443_udp443_observer"] = pcap
    if args.echo:
        events = []
        try:
            with open(args.echo, encoding="utf-8") as f:
                for line in f:
                    line = line.strip()
                    if not line:
                        continue
                    try:
                        events.append(json.loads(line))
                    except ValueError:
                        pass
        except OSError:
            pass
        datagrams = [e for e in events if e.get("event") == "datagram"]
        out["destination_echo"] = {
            "datagrams": len(datagrams),
            "lengths": [e.get("len") for e in datagrams],
        }
    product = load(args.product)
    if product is not None:
        data = product.get("data", product)
        out["product"] = {
            "mode": data.get("mode"),
            "udp_mode": data.get("udp_mode"),
            "selected_exit": data.get("selected_exit"),
            "pool": data.get("pool"),
            "udp_counters": data.get("udp_counters"),
        }
    pool = load(args.pool)
    if pool is not None:
        rows = []
        for row in pool.get("data", {}).get("records", []):
            rows.append({
                "display_name": row.get("display_name"),
                "protocol": row.get("protocol"),
                "port": row.get("port"),
                "status": row.get("status"),
                "udp_capability": row.get("udp_capability"),
            })
        out["pool"] = rows
    if args.note:
        out["note"] = args.note
    with open(args.out, "w", encoding="utf-8") as f:
        json.dump(out, f, indent=2, sort_keys=True)
        f.write("\n")


if __name__ == "__main__":
    main()
