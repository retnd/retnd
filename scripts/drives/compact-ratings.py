#!/usr/bin/env python3
import json
import sys

KEEP = (
    "brand",
    "series",
    "kind",
    "capacity_gb",
    "model_patterns",
    "tbw_tb",
    "workload_tb_per_year",
    "source_url",
    "confidence",
)


def main(source_path, out_path):
    with open(source_path, encoding="utf-8") as f:
        source = json.load(f)
    entries = []
    for e in source["entries"]:
        if not e.get("model_patterns"):
            continue
        if e.get("tbw_tb") is None and e.get("workload_tb_per_year") is None:
            continue
        entries.append({k: e.get(k) for k in KEEP})
    entries.sort(key=lambda e: (e["brand"], e["series"], e["capacity_gb"] or 0, e["model_patterns"]))
    out = {
        "schema": 1,
        "collected_on": source["collected_on"],
        "units": {"tb": "10^12 bytes", "capacity_gb": "10^9 bytes"},
        "entries": entries,
    }
    with open(out_path, "w", encoding="utf-8") as f:
        json.dump(out, f, indent=1, ensure_ascii=False)
        f.write("\n")
    print(f"{len(entries)} of {len(source['entries'])} entries kept", file=sys.stderr)


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit("usage: compact-ratings.py <disk-ratings.json> <ratings.json>")
    main(sys.argv[1], sys.argv[2])
