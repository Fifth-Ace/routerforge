# RouterForge Master Plan v11.0 — project checkpoint

This file records the repository state; it is not a release promise.

## Completed in DEV

- MP11.1–MP11.2: RFS menu/API, port/firewall controls and atomic lifecycle.
- MP11.3: Server Manager delivery checkpoint and correctly attributed history.
- MP11.4–MP11.5: Server Manager/Reverse Proxy and Native Gateway contracts.
- MP11.6–MP11.8: Network Manager registry, native RCI Mesh transport, remote RCI/Core transport and Network Manager UI.
- MP11.9: Global Network Doctor using existing Network Tools and Server Manager observers.
- MP11.10: audit cleanup, documentation and release-process checkpoint.

Current accepted DEV checkpoint: `1~dev.r1755.19f8f7023b36` (`19f8f7023b36294a6f1e108be0eafaf6fb151ce8`), CI `52202148493` PASS.

## Scope boundaries

Client and Portal remain out of scope. Backup/Migration hardware acceptance remains HOLD. MAIN, BETA, STABLE and production devices are not changed by DEV work.

## Known acceptance boundary

Mesh control is limited to commands exposed by the target firmware and Native Gateway grants (`mesh.read`, `mesh.control`). Unsupported firmware operations are reported as unsupported; no fixture or registry mutation is presented as hardware success.

The next plan change requires a new owner-approved Master Plan revision rather than silently extending this checkpoint.
