#!/usr/bin/env python3
"""Validate the two rolling Dev endpoints against the exact same release build.
No network, no installation, no publication. Legacy projection remains permanent.
"""
import json
from pathlib import Path
import re
import sys

LEGACY = {"routerforge-" + n for n in ("core", "dns", "admin", "monitoring", "network-tools", "nfqws-manager", "antiscan-manager", "port-access-manager", "crowdsec-manager", "dns-router", "profiling")}
SERVER = "routerforge-server-manager"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def metadata(candidate, legacy, full):
    require(full == candidate, "full endpoint differs from build")
    require(full["schema_version"] == 1 and full["channel"] == "dev" and full["target"] == "aarch64-3.10", "index identity")
    rows = full["components"]
    require(len(rows) == 12 and {r["package"] for r in rows} == LEGACY | {SERVER}, "full package set")
    expected = dict(full, components=[r for r in rows if r["package"] != SERVER])
    require(legacy == expected, "legacy projection mismatch")
    def sums(entries):
        for row in entries:
            require(re.fullmatch(r"routerforge-[a-z0-9-]+_[A-Za-z0-9.+~-]+_aarch64-3\.10\.ipk", row["asset"]) and re.fullmatch(r"[0-9a-f]{64}", row["sha256"]), "unsafe asset or digest")
        require(len({r["asset"] for r in entries}) == len(entries), "duplicate asset")
        return "".join(r["sha256"] + "  " + r["asset"] + "\n" for r in entries)
    return sums(expected["components"]), sums(rows), "".join(r["asset"] + "\n" for r in rows)


def main():
    action, *args = sys.argv[1:]
    require(action in ("prepare", "verify") and len(args) == 6, "usage")
    candidate, legacy, full, old_sums, full_sums, assets = map(Path, args)
    require(full.read_bytes() == candidate.read_bytes(), "full index not byte-identical to candidate")
    expected = metadata(*(json.loads(p.read_text(encoding="utf-8")) for p in (candidate, legacy, full)))
    for path, value in zip((old_sums, full_sums, assets), expected):
        if action == "prepare":
            path.write_bytes(value.encode("ascii"))
        require(path.read_bytes() == value.encode("ascii"), "metadata mismatch: " + str(path))
    print("W4_DEV_DUAL_INDEX: PASS / 11 LEGACY + 12 FULL / SAME ARTIFACTS", flush=True)


if __name__ == "__main__":
    main()
