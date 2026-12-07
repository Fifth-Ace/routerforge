# P0 regression acceptance: control publication 3

Accepted source: `9a7ed0056766a453edf7e7afb1e6ed9b3d8fbd6c` (r1579), CI run `47720733409`.

## Recorded DSTEST evidence, 2026-12-07

- r1578 to r1579: all 12 packages installed and verified in one App Center transaction; worker reported completed at 00:30:31 UTC. No manual recovery was reported for this transaction.
- Final OPKG matrix: 12/12 at r1579, zero pending; Server Manager alive.
- DNS startup READY, interception ACTIVE, zero recovery attempts, unchanged applied/desired revision `sha256:aa58864e08c6ab9c1c29a4ade80fe928f3d2d52ed36d9707665cdbfe7d8c1b50` in all three observations at 00:32:36, 00:33:11 and 00:33:46 UTC. Lease renewed between observations. Hardware E2E remains pending.
- Sum of reported INSTALL_DONE intervals: 221.411 seconds, excluding download, verification outside these intervals and other transaction overhead. DNS Router 108.322 s (63 s startup wait), Core 48.498 s, NFQWS 27.401 s, CrowdSec 13.511 s, Server Manager 3.003 s. Download and check stages still exhibit correlated multi-second delays.

## Second DSTEST acceptance, 2026-12-07

Accepted source: `8500b2044b16948e0ecda9534f2e1f6d09eedb43` (r1580), CI run `47767584062`.

- r1579 to r1580: all 12 packages installed and verified in a single App Center transaction; worker reported completed at 07:09:40 UTC. No manual recovery was reported. All 48 OPKG stage metrics reported ok=true; the installed r1579 Server Manager prerm reported STOPPED / helper_exit=0.
- Final matrix: 12/12 r1580, zero pending; Server Manager alive. DNS startup READY, interception and Gate ACTIVE, recovery attempts zero in three samples at 07:18:04, 07:18:39 and 07:19:14 UTC. Reported lease deadlines advanced from 07:19:01.211266875Z to 07:19:37.213161678Z to 07:20:09.201495088Z. Independent hardware client-path acceptance remains pending.
- Sum of INSTALL_DONE intervals: 224.454 s. OPKG command 222.268 s, staged rehash 1.693 s, status 0.194 s, lease audit 0.262 s; rounding/unattributed interval 0.037 s. DNS Router 68.474 s (35 s startup wait), NFQWS 58.728 s, DNS 41.228 s, Core 30.401 s, CrowdSec 7.150 s, Server Manager 2.908 s. This localizes installation latency to the OPKG command interval, not its internal cause. Download check for Profiling took 30.957 s while Core HTTP took 31.357 s; correlated stalls remain unexplained. No speed acceptance is claimed.

## Control release

Only this evidence document is changed. Runtime, packaging, Worker, DNS Gate, release workflows and tests remain identical to r1580. Normal DEV CI builds a new rolling package revision. This is intentionally a test(updates) commit, not a docs: commit that skips publication.

Two consecutive forward bulk updates have passed the package and sampled Gate checks. The third forward bulk update is a control with no runtime changes. Capture RF_APP_OPKG_STAGE and RF_SERVER_PRERM lines, all package verification and DNS Gate lease samples. Collect read-only CPU, disk, memory and blocked-task observations during the transaction independently of the active transaction directory. Count the third success only after actual hardware evidence. Three consecutive successful bulk updates and independent DNS client-path acceptance are still required; performance remains open. Do not retry failed mutation blindly. No changes to Entware, router configuration, Beta, Stable, Main, RFS, Portal or UBR are authorized by this publication.
