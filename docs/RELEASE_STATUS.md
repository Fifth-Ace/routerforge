# RouterForge DEV project status

This document records the current development checkpoint and scope boundaries.

## Accepted DEV checkpoint

- Branch: `dev`
- Commit: `9e98da78e3c2ad74f098e367c79c2c3d18aa8f36`
- DEV version: `1~dev.r1757.9e98da78e3c2`
- CI: `52250812807` PASS
- Network Tools CI: `52202148394` PASS
- DEV channel: `routerforge-dev`, remote digest verification PASS

## MP11.0 state

- MP11.1–MP11.2: RFS menu/API, port/firewall controls and atomic lifecycle.
- MP11.3: Server Manager delivery checkpoint and correctly attributed history.
- MP11.4–MP11.5: Server Manager/Reverse Proxy and Native Gateway contracts.
- MP11.6–MP11.8: Network Manager registry, native RCI Mesh transport, remote RCI/Core transport and UI.
- MP11.9: Global Network Doctor using existing Network Tools and Server Manager observers.
- MP11.10: audit cleanup, documentation and release-process checkpoint (r1757).

## Current implementation

Network Manager uses the existing credential vault, native Keenetic RCI for standalone routers, and Native Gateway for RouterForge Core routers. Remote HTTP failures and RCI application failures are rejected. VPN endpoints use HTTPS through the existing OS route. Native Gateway Mesh control requires explicit grants and supported firmware operations.

Network Doctor remains on the existing Network Tools/Server Manager transport: local and SSH observers, bounded history, DNS/TCP/TLS/HTTP/HTTPS/ICMP probes, latency and HTTP/DNS evidence.

## Scope and acceptance boundary

Client and Portal remain out of scope. Backup/Migration hardware acceptance remains HOLD. Mesh control is limited to commands exposed by the target firmware and Native Gateway grants (`mesh.read`, `mesh.control`). Unsupported operations are reported as unsupported and never presented as hardware success.

Targeted Network Manager tests and Linux cross-compiles for Core, Server Manager and Network Tools pass locally. Windows runs of Linux-only ownership/RCI tests are not authoritative; GitHub Linux CI is authoritative.

Use [HARDWARE_CHECKLIST.md](HARDWARE_CHECKLIST.md) for isolated hardware acceptance before promotion. Do not modify MAIN/BETA/STABLE or production as part of DEV work.
