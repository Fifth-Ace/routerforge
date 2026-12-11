#!/usr/bin/env python3
"""Reject private work products in the public product tree."""
import re
import subprocess
import sys
from public_documentation import ACTIVE

tracked = subprocess.check_output(["git", "ls-files", "-z"], text=False).decode("utf-8").split("\0")
forbidden = []
private_doc = re.compile(r"^(?:DEVELOPMENT[^/]*|ACTION_PLAN[^/]*|HANDOFF[^/]*|WORKLOG[^/]*|MASTER[^/]*|PRIVATE_[^/]*)\.(?:md|txt)$", re.I)
backup_suffix = re.compile(r"\.(?:backup|bak|orig|rej)$", re.I)
internal_doc_names = {
    "APP_CENTER_RELEASE_FEED_ADR.md", "CONFIG_VAULT.md", "DEV_DELIVERY.md",
    "DNS_MUTATION_SAFETY.md", "EXECUTABLE_COMPRESSION.md", "FORGEJO_FAILOVER.md",
    "FRONTEND_ARCHITECTURE.md", "MONITORING_MIGRATION.md",
    "NETWORK_TOOLS_CONSOLIDATION.md", "NFQWS2_MANAGER.md",
    "P17_NETWORK_DOCTOR_ROUTE_INSPECTOR.md", "P18_DNS_POLICY_ROUTER.md",
    "P29_ECOSYSTEM_POOL_2026-10-02.md", "PORT_ACCESS_K1.md",
    "RELEASE_PROCESS.md", "REPOSITORY_LAYOUT.md", "SUPPORT_RECOVERY_STORAGE.md",
    "THIRD_PARTY_SOURCES.md", "TRANSACTION_EVIDENCE.md", "UI_CONTRACT.md",
    "VNEXT_MODULES_DEV_FOUNDATION.md",
}
for path in tracked:
    if not path:
        continue
    low = path.lower()
    if (low.startswith((".routerforge-", "private/", "archive/"))
        or (low.startswith("routerforge-") and "/" in path)
        or private_doc.fullmatch(path.rsplit("/", 1)[-1])
        or (low.startswith("docs/") and path not in ACTIVE
            and not re.fullmatch(r"docs/RELEASE_(?:NOTES|SUMMARY)_\d+\.\d+\.\d+(?:-beta\.\d+)?\.md", path)
            and not re.fullmatch(r"docs/assets/[A-Za-z0-9._-]+\.(?:jpg|jpeg|png|svg|webp)", path))
        or any(part.lower() in {"node_modules", "__pycache__", ".codex"} for part in path.split("/"))
        or (low.startswith("docs/") and re.match(r"(?:dpr2_|f\d\d-|ui_p\d|adr_r\d|post_beta_consolidation|ui_unification_roadmap)", path.rsplit("/", 1)[-1], re.I))
        or re.fullmatch(r"(?:resume|next_step|test_evidence|master[_ -]?plan|engineering[_ -]?protocol)(?:[-_ ].*)?\.(?:md|txt|docx|pdf)", path.rsplit("/", 1)[-1], re.I)
        or backup_suffix.search(path)
        or (path.startswith("docs/") and path.rsplit("/", 1)[-1] in internal_doc_names)
    ):
        forbidden.append(path)
# Check documentation rather than wire fields or test fixture identifiers.
# These patterns detect working notes and private machine paths, not ordinary
# technical uses of words such as migration, recovery or process handoff.
private_prose = re.compile(r"(?im)(?:[A-Z]:[\\/](?:Temp[\\/]RF|Users[\\/][^\\/\s]+[\\/]\.codex)|^\s*#{1,6}\s*(?:master\s+plan|handoff|next\s+step|working\s+checkpoint|execution\s+plan)\b)")
for path in tracked:
    if not path or not path.lower().endswith((".md", ".txt")):
        continue
    if path.startswith(("docs/", "qa-runtime/")) or path in ACTIVE:
        try:
            body = subprocess.check_output(["git", "show", ":" + path]).decode("utf-8")
        except (OSError, UnicodeError, subprocess.CalledProcessError):
            forbidden.append(path)
            continue
        if private_prose.search(body):
            forbidden.append(path)
if forbidden:
    print("ERROR: internal/retired files in public tree:", file=sys.stderr)
    for path in sorted(forbidden):
        print(f"  {path}", file=sys.stderr)
    sys.exit(1)
print("Public repository hygiene: OK")
