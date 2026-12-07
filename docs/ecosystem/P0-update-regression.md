# P0: package lifecycle and update regression evidence

Base: `54e43a821dbd730fef12c80ac8290110d2c32fa0` (r1578). This is a bounded candidate, not a declaration that the recent performance regression has been identified.

## Observed

- r1551 completed all 12 packages, with some existing slow operations (DNS Router 86.641 s, NFQWS 63.668 s, Core 41.085 s).
- r1577 DNS Router postinst left an unpacked package; r1578 recovered it without changing config or intent. Its later gate state was RECOVERY_REQUIRED after three timeouts, despite the same running process and a successful initial restore.
- r1578 bulk operation: CrowdSec 85.237 s, NFQWS 87.147 s, Server Manager 109.557 s / old prerm failed. An explicit normal service restart and exact package upgrade succeeded. Final installed matrix 12/12, no pending packages. The exact recent regression commit remains unproven.
- The original Server Manager prerm invokes Entware rc.func stop, which reports error when already absent. The old isolated lifecycle fixture treats this as successful, so it misses this failure. The new regression fixture tests absent, late, live, stale socket, and probe failure outcomes without real service or firewall operations.
- DNS Gate currently performs full Ensure every four seconds, including atomic receipt replacement and file/directory sync even when unchanged. The cache suppresses identical writes only after a successful durable write in this process and checks the actual file identity, mode, size, mtime and bytes. A new process or failed write cannot skip persistence. All kernel inspection, conntrack, lease expiry, retry and conflict rules are unchanged.
- OPKG stage metrics now separate status, staged rehash, actual OPKG command and descriptor audit. They do not add retries or alter admission. Gate errors preserve wrapped causes and distinguish topology, listener and kernel/conntrack/receipt stages.

## Regression window and limitations

r1561 channel transition changed package version admission but normal Dev-to-Dev install arguments remain `install <path>`. r1566–r1576 did not modify the OPKG adapter, Server Manager prerm/main, or DNS Gate kernel. F10 DNS runtime, F11/F12 background collection and r1575 UI changed in that window. Timing correlation is not proof of cause. Prior reports lack complete per-update history in the supplied logs. No new timeout, lease extension, firewall rule, forced installation, Entware helper edit, or cleanup is introduced.

## Acceptance

Exact source and CI first; DEV only. Confirm all 12 published packages and inspect the shipped Server Manager prerm. On hardware require three consecutive forward bulk updates with zero manual recovery, record stage timings, and separately require healthy DNS interception after load. The first upgrade still executes the old installed prerm, so a current failure is not proof that the new script is installed. No claim of hardware acceptance until observed.
