# P0 regression acceptance: control publication 2

Accepted source: `9a7ed0056766a453edf7e7afb1e6ed9b3d8fbd6c` (r1579), CI run `47720733409`.

## Recorded DSTEST evidence, 2026-12-07

- r1578 to r1579: all 12 packages installed and verified in one App Center transaction; worker reported completed at 00:30:31 UTC. No manual recovery was reported for this transaction.
- Final OPKG matrix: 12/12 at r1579, zero pending; Server Manager alive.
- DNS startup READY, interception ACTIVE, zero recovery attempts, unchanged applied/desired revision `sha256:aa58864e08c6ab9c1c29a4ade80fe928f3d2d52ed36d9707665cdbfe7d8c1b50` in all three observations at 00:32:36, 00:33:11 and 00:33:46 UTC. Lease renewed between observations. Hardware E2E remains pending.
- Sum of reported INSTALL_DONE intervals: 221.411 seconds, excluding download, verification outside these intervals and other transaction overhead. DNS Router 108.322 s (63 s startup wait), Core 48.498 s, NFQWS 27.401 s, CrowdSec 13.511 s, Server Manager 3.003 s. Download and check stages still exhibit correlated multi-second delays.

## Control release

Only this evidence document is changed. Runtime, packaging, Worker, DNS Gate, release workflows and tests remain identical to r1579. Normal DEV CI builds a new rolling package revision. This is intentionally a test(updates) commit, not a docs: commit that skips publication.

The next forward bulk update tests the already-installed r1579 Worker and Server Manager prerm for the first time on DSTEST. Capture RF_APP_OPKG_STAGE and RF_SERVER_PRERM lines, all package verification and DNS Gate lease samples. Count one more successful forward update only after the actual hardware evidence. Three consecutive successful bulk updates and independent DNS client-path acceptance are still required; performance remains open. Do not retry failed mutation blindly. No changes to Entware, router configuration, Beta, Stable, Main, RFS, Portal or UBR are authorized by this publication.
