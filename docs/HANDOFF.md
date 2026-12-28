# RouterForge DEV handoff

## Checkpoint

- Branch: `dev`
- Commit: `19f8f7023b36294a6f1e108be0eafaf6fb151ce8`
- DEV version: `1~dev.r1755.19f8f7023b36`
- CI: `52202148493` PASS
- Network Tools CI: `52202148394` PASS
- DEV channel: `routerforge-dev`, remote digest verification PASS

## Current implementation

Network Manager uses the existing credential vault, native Keenetic RCI for standalone routers, and Native Gateway for RouterForge Core routers. Remote HTTP failures and RCI application failures are rejected. VPN endpoints use HTTPS through the existing OS route. Native Gateway Mesh control requires explicit grants and supported firmware operations.

Network Doctor remains on the existing Network Tools/Server Manager transport: local and SSH observers, bounded history, DNS/TCP/TLS/HTTP/HTTPS/ICMP probes, latency and HTTP/DNS evidence.

## Validation notes

Targeted Network Manager tests, Linux Core cross-compile, Server Manager Linux cross-compile and Network Tools Linux cross-compile pass locally. Windows runs of Linux-only ownership/RCI tests are not authoritative; GitHub Linux CI is authoritative.

## Next safe action

Use [RELEASE_ACCEPTANCE_CHECKLIST.md](RELEASE_ACCEPTANCE_CHECKLIST.md) for hardware acceptance before any promotion. Do not modify MAIN/BETA/STABLE or production as part of this handoff.
