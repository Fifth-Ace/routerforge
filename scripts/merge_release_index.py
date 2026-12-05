#!/usr/bin/env python3
import argparse
import json
from pathlib import Path

TARGETS = {"aarch64-3.10", "mips-3.4", "mipsel-3.4"}


def load(path):
    if not path or not Path(path).is_file():
        return None
    with open(path, "r", encoding="utf-8") as fh:
        return json.load(fh)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--candidate", required=True)
    ap.add_argument("--previous")
    ap.add_argument("--output", required=True)
    ap.add_argument("--changed-list", required=True)
    ap.add_argument("--checksums", required=True)
    args = ap.parse_args()

    candidate = load(args.candidate)
    previous = load(args.previous)
    if not candidate:
        raise SystemExit("candidate index missing")
    channel = candidate["channel"]
    target = candidate.get("target")
    if target not in TARGETS:
        raise SystemExit(f"candidate index has unsupported target {target!r}")

    old_by_id = {}
    if previous and previous.get("schema_version") == 1 and previous.get("channel") == channel:
        previous_target = previous.get("target")
        if not previous_target and target == "aarch64-3.10":
            previous_target = target
        if previous_target != target:
            raise SystemExit(
                f"previous index target {previous.get('target')!r} does not match candidate target {target!r}"
            )
        old_by_id = {x["id"]: x for x in previous.get("components", [])}

    final = dict(candidate)
    merged = []
    changed = []
    # One-time complete rebuild of the first all-11 Stable 1.0.0.
    # This explicitly replaces the previously published mixed-version rolling set.
    # The immutable v1.0.0 tag must not exist before this build (separate preflight).
    components = candidate.get("components", [])
    force_all11_v100 = (
        channel == 'stable'
        and len(components) == 11
        and len({item.get('id') for item in components}) == 11
        and all(item.get('version') == '1.0.0' for item in components)
    )
    for current in components:
        old = old_by_id.get(current["id"])
        if old and old.get("version") == current.get("version") and not force_all11_v100:
            # A freshly rebuilt IPK is not guaranteed to be byte-for-byte
            # identical because archive metadata can change between builds.
            # Same-version candidates therefore keep the already-published
            # asset/checksum and all byte-derived size metadata.
            if channel == "beta" and any(old.get(k, "") != current.get(k, "") for k in ("id", "package", "asset", "min_core_version", "architecture", "depends", "conflicts")):
                raise SystemExit("same-version Beta metadata changed: " + current["id"])
            preserved = dict(old)
            for key in ("url", "canonical_url", "architecture", "depends", "conflicts"):
                if key in current:
                    preserved[key] = current[key]
            merged.append(preserved)
        else:
            merged.append(current)
            changed.append(current["asset"])
    final["components"] = merged

    Path(args.output).write_text(
        json.dumps(final, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )
    Path(args.changed_list).write_text(
        "".join(asset + "\n" for asset in changed),
        encoding="utf-8",
    )
    Path(args.checksums).write_text(
        "".join(f"{item['sha256']}  {item['asset']}\n" for item in merged),
        encoding="utf-8",
    )
    print(f"{channel}/{target}: {len(changed)} changed component(s)")


if __name__ == "__main__":
    main()
