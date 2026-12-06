# F11/F12 Monitoring and Network Intelligence — r1570 candidate

Base: 196c6f2248f9cd7e15f9d547dc6b98bca29652e2. Dev ARM64 only.

## F11
- Extend existing Storage Doctor: capacity continuity for continuously observed unique hardware identities across Linux path renames, provided mount path, partition suffix and capacity still match. No cross-rename counter delta, no joining after disappearance, duplicate or weak IDs.
- 24-hour RAM I/O history, up to 288 interval observations per disk; up to 8 disks. Existing capacity forecast and temperature history reused. UI period selector and compact graphs.
- Record up to 32 actual manual SMART samples for up to 8 unique hardware IDs in the existing bounded history document, hashed key; no automatic SMART, no write test. Existing SMART counters and events reused.
- SMB evidence: TCP 445 listener from local proc tables, mounted CIFS/SMB client mountpoints and recognized existing kernel-log failures. Not a protocol authentication, share or remote reachability test. No network scans.

## F12
- Passive network collector tick (15 seconds, uses existing collector and mutex); no new daemon or active probe scheduler. Up to 32 interfaces, 288 five-minute RAM buckets per interface (24h), error/drop deltas and time-weighted observed byte rates. Reset on counter rollback/changed identity; no interpolation across >60s gaps.
- Conntrack count/max from kernel with unknown distinct from zero. Main IPv4 default-route changes up to 64 per day, observed only; kernel link state is not Internet health or PBR proof. Confirmed sysfs interface kind, existing Keenetic metadata. Interface history fetched on user action.
- Flow Explorer: distinguish global conntrack count from bounded sample (256), grouped observed source/destination/route/process/mark, missing volume evidence marked; observed logical source→destination links and manual Doctor target prefill. Up to 64 aggregate unfiltered samples in RAM (1h), no packet payload, no persisted address list, no scheduler. No new per-flow capture.
- Active Probes: reuse existing 64 result ring; selectable periods and per-target/type/port summaries, success fraction, measured Ping RTT/loss and separate durations. No fabricated zero, no background tests.

## Boundaries / remaining scope
- No automatic SMB credential/share checks or write test, no guaranteed capacity forecast, no persistent I/O/connection history. Existing path-based temperature history remains. Capacity rename continuity is not proof of filesystem UUID continuity.
- No complete physical topology, device-to-Policy-Object identity resolution, WAN/VPN bound probe scheduling, new incident/event correlation, module CPU/RAM attribution or full historical resource thresholds. Existing event producers and F13/F14 preserved, no new event producer or cross-service bindings. The logical links describe sampled traffic only. These remain open in the master plan; do not mark whole F11/F12 complete.
- Browser/CI and hardware acceptance required. No router config, firewall, Gate, Entware, VPN, DNS, Server, Portal, Client, stable/beta/main changes.
