# F10 — DNS diagnostics and reliability candidate

Pinned base: `322aa41ed88d15a0d35bb7b9977c39dd7181470a` (Dev r1566).
This candidate is an increment to the existing DNS Manager and DNS Router; it is not completion of the full F10 roadmap.

## Delivered source scope

- DNS Manager: compare up to eight configured resolvers against existing runtime observations. Distinguish stale or absent snapshots from observed values; do not report 100% without attempts. Secure windows and accumulated plain-DNS statistics remain explicitly different observations. Maximum of native entry p95 values is labelled as such, not a pooled percentile. No new network probe or collector.
- DNS Router: extend E09 read-only audit, keeping schema version 1 and the existing saved/applied policy distinction. Simulate an explicit query type and optional hypothetical client IP/MAC. Reuse the native policy decision, applied ACL, local-answer implementation and conservative per-device cache key. Saved ACL describes configured networks only; runtime topology and dynamic rate limiting are not predicted. No actual cache lookup, query or policy mutation during the audit.
- Lists: deterministic SHA256 of sorted per-rule hashes, including IDs because they break native ties. Display sum of encoded individual rule sizes (not heap usage), exact domain/match overlaps across list owners, and equivalent target/priority counts. Existing E09 rank remains authoritative; this is not a full suffix-shadowing analysis. The existing updater records bounded per-store RAM attempts with safe error codes, added/removed counts and unchanged revisions; existing CAS validation, HTTPS guard and draft-only update behavior are preserved. No new config fields, larger limits or persistent history.
- Existing trace ring: top 12 clients (MAC when observed, otherwise IP), domains and used paths; last matching trace by name/type and optional IP/MAC; time bounds. These are trace records, not unique requests. Confirmed serial fallback means a successful response after an earlier failed attempt in the same serial selection, never an alternate due solely to load balance/parallel selection.
- Runtime: fixed-size handler counters for client DO, observed reply AD, AAAA responses and actual DNS64 synthesis stage. Counters start with the active engine and are not proof of packet delivery, local DNSSEC validation or NAT64 reachability.

## Remaining F10 candidates (not implemented here)

Active multi-resolver benchmark, equivalent same-query A/AAAA/RCODE tests, on-demand NAT64 path probe with separate router/client evidence, remaining hardware IPv6 Gate coverage, temporary rules, missing allow/deny semantics, native list-source sharing, broader ECS/PTR settings, full overlap/shadow analysis, additional incident/notification integration for list/fallback events, resource budget on real ARM/MIPS/MIPSel. Existing Policy Objects, Recovery Center, F14 TLS and event mechanisms remain intact; no second scheduler, database or daemon. Local DNSSEC validation remains subject to resource/architecture assessment under §30.

## Safety

No changes to saved configuration schema, Keenetic DNS, ndnproxy/stubby, DHCP, firewall, NAT64, Gate activation, routing, auto-start, telemetry, Core, protection modules, RFS or Portal. No automatic apply. UI audit does not issue DNS requests. No source URL or raw fetch error in new refresh evidence. Existing private trace access is reused only in the authenticated DNS Router interface. Existing list and trace caps retained. Dev packaging/acceptance follows the repository CI; no Beta/Stable/main promotion.

## Acceptance

Targeted Go F10/E09 tests, DNS Manager frontend tests/build, DNS Router frontend build and existing native JSDOM suite with added audit assertions. The Windows runner verifies exact pinned blobs, manifest, scope and local test outcomes before any explicitly selected Dev publication. Actual Linux/ARM/MIPS results, physical router behavior, RSS/CPU budgets and F10 completion are not asserted by this source document.
