#!/usr/bin/env python3
import argparse
import hashlib
import io
import json
import os
import re
from pathlib import Path
import subprocess
import tarfile
from datetime import datetime, timezone

ROOT = Path(__file__).resolve().parents[1]
DIST_DEFAULT = ROOT / "dist"

LEGACY_REPOSITORY = "Fifth-Ace/dns-monitor"
CANONICAL_REPOSITORY = "Fifth-Ace/routerforge"
ALLOWED_REPOSITORIES = {LEGACY_REPOSITORY, CANONICAL_REPOSITORY}
TARGETS = {"aarch64-3.10", "mips-3.4", "mipsel-3.4"}
SAFE_ASSET_VERSION = re.compile(r"^[A-Za-z0-9._+-]+$")


def load(path):
    with open(path, "r", encoding="utf-8") as fh:
        return json.load(fh)


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def run(cmd, env=None):
    subprocess.run(cmd, cwd=ROOT, env=env, check=True)


def candidate_index_name(channel, target):
    if target == "aarch64-3.10":
        return f"routerforge-{channel}-candidate-index.json"
    return f"routerforge-{channel}-candidate-index-{target}.json"


def release_asset_version(version):
    # opkg needs "~" for prerelease ordering, but GitHub release asset names
    # must stay on the portable filename subset used by RouterForge.
    value = str(version).replace("~", "-")
    if not value or not SAFE_ASSET_VERSION.fullmatch(value):
        raise SystemExit(f"unsafe release asset version {version!r}")
    return value


BETA_RELEASE_VERSION = re.compile(r"^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-beta\.([1-9][0-9]*)$")
BETA_COMPONENT_VERSION = re.compile(r"^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:~beta\.([1-9][0-9]*))?$")
BETA_IDS = ("routerforge-core", "dns", "admin", "monitoring", "network-tools", "nfqws-manager", "antiscan-manager", "port-access-manager", "crowdsec-manager", "dns-router", "profiling", "server-manager")


def beta_version_key(value):
    m = BETA_COMPONENT_VERSION.fullmatch(value) if isinstance(value, str) and len(value) <= 128 else None
    if not m:
        raise SystemExit("invalid Beta package/minimum Core version %r" % (value,))
    major, minor, patch = (int(m.group(i)) for i in (1, 2, 3))
    n = int(m.group(4) or 0)
    if max(major, minor, patch, n) > (1 << 64) - 1:
        raise SystemExit("Beta version component out of range")
    return major, minor, patch, int(m.group(4) is None), n


def validate_release_train(config, channel, components):
    if channel != "beta":
        return
    release = config.get("release_version")
    if not isinstance(release, str) or not BETA_RELEASE_VERSION.fullmatch(release):
        raise SystemExit("invalid Beta release train")
    if config.get("schema_version") != 1 or config.get("channel") != channel:
        raise SystemExit("invalid Beta schema/channel")
    if tuple(c.get("id") for c in components) != BETA_IDS:
        raise SystemExit("Beta component set/order mismatch")
    core = beta_version_key(components[0].get("version"))
    ceiling = beta_version_key(release.replace("-beta.", "~beta."))
    if core > ceiling or core[0] < 1 or core[3] != 0:
        raise SystemExit("invalid Beta Core version")
    for i, row in enumerate(components):
        cid = row["id"]
        pkg = cid if cid == "routerforge-core" else "routerforge-" + cid
        if row.get("package") != pkg:
            raise SystemExit("Beta package identity mismatch: " + cid)
        key = beta_version_key(row.get("version"))
        if key[0] < 1:
            raise SystemExit("Beta package version predates 1.0: " + cid)
        # Per-component versions are independent of both Core and the release
        # train serial. The minimum Core is a separate compatibility field.
        if i and beta_version_key(row.get("min_core_version")) > core:
            raise SystemExit("Beta minimum Core newer than configured Core: " + cid)
        if not i and row.get("min_core_version"):
            raise SystemExit("Core cannot depend on itself")


def parse_control_fields(raw):
    fields = {}
    current = None
    for line in raw.splitlines():
        if not line:
            current = None
            continue
        if line[:1].isspace() and current:
            fields[current] = fields[current] + "\n" + line.strip()
            continue
        if ":" not in line:
            continue
        key, value = line.split(":", 1)
        current = key.strip()
        fields[current] = value.strip()
    return fields


def package_names(raw):
    out = []
    seen = set()
    for clause in (raw or "").split(","):
        for alternative in clause.split("|"):
            token = alternative.strip()
            if not token:
                continue
            token = token.split()[0].strip("()")
            if token and token not in seen:
                seen.add(token)
                out.append(token)
    return out


def _tar_member(archive, basename):
    for member in archive.getmembers():
        if member.name.lstrip("./") == basename:
            return member
    raise SystemExit(f"IPK is missing {basename}")


def read_ipk_metadata(path):
    with tarfile.open(path, "r:gz") as outer:
        control_member = _tar_member(outer, "control.tar.gz")
        data_member = _tar_member(outer, "data.tar.gz")

        control_payload = outer.extractfile(control_member)
        data_payload = outer.extractfile(data_member)
        if control_payload is None or data_payload is None:
            raise SystemExit(f"{path.name}: invalid IPK archive")

        with tarfile.open(fileobj=io.BytesIO(control_payload.read()), mode="r:gz") as control_tar:
            control_file = _tar_member(control_tar, "control")
            handle = control_tar.extractfile(control_file)
            if handle is None:
                raise SystemExit(f"{path.name}: missing control metadata")
            fields = parse_control_fields(handle.read().decode("utf-8", errors="strict"))

        with tarfile.open(fileobj=io.BytesIO(data_payload.read()), mode="r:gz") as data_tar:
            installed_size = sum(
                member.size
                for member in data_tar.getmembers()
                if member.isfile()
            )

    return {
        "package": fields.get("Package", ""),
        "version": fields.get("Version", ""),
        "architecture": fields.get("Architecture", ""),
        "depends": package_names(fields.get("Depends", "")),
        "conflicts": package_names(fields.get("Conflicts", "")),
        "installed_size_bytes": installed_size,
    }


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--config", required=True)
    ap.add_argument("--dist", default=str(DIST_DEFAULT))
    ap.add_argument(
        "--target",
        default=os.environ.get("ROUTERFORGE_TARGET", "aarch64-3.10"),
        choices=sorted(TARGETS),
    )
    args = ap.parse_args()
    target = args.target

    config = load(args.config)
    if config.get("schema_version") != 1:
        raise SystemExit("channel config schema_version must be 1")
    channel = config.get("channel")
    if channel not in {"dev", "beta", "stable"}:
        raise SystemExit("channel must be dev, beta or stable")
    if channel == "dev" and target != "aarch64-3.10":
        raise SystemExit("dev channel is ARM64-only")

    repository = os.environ.get("GITHUB_REPOSITORY", CANONICAL_REPOSITORY).strip()
    if repository not in ALLOWED_REPOSITORIES:
        raise SystemExit(f"unexpected GITHUB_REPOSITORY {repository!r}")

    components = config.get("components") or []
    ids = [c.get("id") for c in components]
    if channel == "dev":
        required = [
            "routerforge-core",
            "dns",
            "admin",
            "monitoring",
            "network-tools",
            "nfqws-manager",
            "antiscan-manager",
            "port-access-manager",
            "crowdsec-manager",
            "dns-router",
            "profiling",
            "server-manager",
        ]
    elif channel == "beta":
        required = list(BETA_IDS)
    elif channel == "stable":
        required = [
            "routerforge-core",
            "dns",
            "admin",
            "monitoring",
            "network-tools",
            "nfqws-manager",
            "antiscan-manager",
            "port-access-manager",
            "crowdsec-manager",
            "dns-router",
            "profiling",
        ]
    else:
        required = ["routerforge-core", "dns", "admin", "monitoring", "profiling"]
    if ids != required:
        raise SystemExit(f"components for {channel} must be ordered exactly as {required}")

    validate_release_train(config, channel, components)

    # Full 12-package Beta matrix on all three targets. Hardware validation
    # remains a separate, explicit gate; no release claims it has passed.
    target_components = components

    dist = Path(args.dist)
    dist.mkdir(parents=True, exist_ok=True)
    for old in dist.glob(f"routerforge-*_{target}.ipk"):
        old.unlink()

    env = dict(os.environ)
    env["ROUTERFORGE_CHANNEL"] = channel
    env["ROUTERFORGE_TARGET"] = target
    # CI channel contract: DEV is plain ARM64; every Beta/Stable target is packed.
    # Ignore inherited compression overrides rather than permitting a plain release.
    env["ROUTERFORGE_UPX"] = "0" if channel == "dev" else "1"
    print("CHANNEL_UPX_POLICY: %s / %s / UPX=%s" %
          (channel, target, env["ROUTERFORGE_UPX"]), flush=True)


    for component in target_components:
        cid = component["id"]
        pkg = component["package"]
        version = component["version"]
        if not version or "/" in version or ".." in version:
            raise SystemExit(f"{cid}: invalid version")
        asset_version = release_asset_version(version)
        if cid == "routerforge-core":
            run(["./scripts/build-opkg.sh", version], env=env)
        elif cid == "admin":
            run(["./scripts/build-admin-opkg.sh", version], env=env)
        elif cid == "network-tools":
            run(["./scripts/build-network-tools-opkg.sh", version], env=env)
        elif cid == "port-access-manager":
            run(["./scripts/build-port-access-manager-opkg.sh", version], env=env)
        elif cid == "crowdsec-manager":
            run(["./scripts/build-crowdsec-manager-opkg.sh", version], env=env)
        elif cid == "dns-router":
            if channel not in {"dev", "beta", "stable"}:
                raise SystemExit("DNS Router service is not supported by this release channel")
            # Reuse the tested independent-DNS service packaging path.
            run(["./scripts/build-dns-router-experimental.sh", version, target],
                env={**env, "ROUTERFORGE_CHANNEL": "dev"})
        else:
            run(["./scripts/build-module-opkg.sh", cid, version], env=env)

        raw_asset = f"{pkg}_{version}_{target}.ipk"
        asset = f"{pkg}_{asset_version}_{target}.ipk"
        raw_path = dist / raw_asset
        path = dist / asset

        if not raw_path.is_file():
            raise SystemExit(f"missing built asset {raw_asset}")
        if raw_path != path:
            if path.exists():
                raise SystemExit(f"safe release asset already exists {asset}")
            raw_path.rename(path)

        # Verify every Go ELF inside the actual nested-IPK payload, not source flags.
        run(["python3", "scripts/verify-channel-upx.py", str(path),
             "--channel", channel, "--target", target], env=env)

    tag = f"routerforge-{channel}"
    legacy_base = f"https://github.com/{LEGACY_REPOSITORY}/releases/download/{tag}"
    canonical_base = f"https://github.com/{repository}/releases/download/{tag}"

    entries = []
    for component in target_components:
        pkg = component["package"]
        version = component["version"]
        asset_version = release_asset_version(version)
        asset = f"{pkg}_{asset_version}_{target}.ipk"
        path = dist / asset
        if not path.is_file():
            raise SystemExit(f"missing built asset {asset}")

        metadata = read_ipk_metadata(path)
        if metadata["package"] != pkg:
            raise SystemExit(f"{asset}: control package {metadata['package']!r} != {pkg!r}")
        if metadata["version"] != version:
            raise SystemExit(f"{asset}: control version {metadata['version']!r} != {version!r}")
        if metadata["architecture"] != target:
            raise SystemExit(f"{asset}: control architecture {metadata['architecture']!r} != {target!r}")

        entries.append({
            "id": component["id"],
            "package": pkg,
            "version": version,
            # Keep url on the historical repository indefinitely so pre-bridge
            # Core versions can still consume new indexes after the rename.
            "url": f"{legacy_base}/{asset}",
            # New Core versions prefer canonical_url. Before rename this equals
            # url; after rename CI automatically emits Fifth-Ace/routerforge.
            "canonical_url": f"{canonical_base}/{asset}",
            "asset": asset,
            "sha256": sha256(path),
            "min_core_version": component.get("min_core_version", ""),
            "architecture": metadata["architecture"],
            "size_bytes": path.stat().st_size,
            "installed_size_bytes": metadata["installed_size_bytes"],
            "depends": metadata["depends"],
            "conflicts": metadata["conflicts"],
        })

    candidate = {
        "schema_version": 1,
        "channel": channel,
        "target": target,
        "generated_at": datetime.now(timezone.utc).isoformat().replace("+00:00", "Z"),
        "commit": os.environ.get("GITHUB_SHA", ""),
        "components": entries,
    }
    out = dist / candidate_index_name(channel, target)
    out.write_text(json.dumps(candidate, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(out)


if __name__ == "__main__":
    main()
