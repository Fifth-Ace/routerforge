# W4.7SU — Recoverable RFS source updates

RouterForge is the UI; RFS remains the execution authority. No new HTTP listener,
credentials, arbitrary shell endpoint, permanent daemon, or third-party installer.

## Supported scope

This first self-update adapter supports the `dev` channel only. It accepts a forward
revision of Fifth-Ace/routerforge-server with one exact successful push CI workflow
(426009990), and only changes to `software_inventory.py`, `proxy_rpc.py`, docs,
tests and README/changelog. Docs-only revisions are permitted. All installed source
files are checked against the exact base Git blob hashes. Changes to the install
manifest, runtime monitor, service units, other source files, or new runtime files
require a manual update. No service is restarted. Source authenticity relies on
HTTPS to the pinned official repository and the CI gate; no signature scheme is
introduced here. The first activation of this engine itself is manual.

## RPC contract

The existing trusted SSH `rfs proxy rpc` path exposes:

- `{"op":"software-update-plan"}`: read-only plan, fixed upstream, exact installed
  revision, forward head, successful CI, compatible changed files, expiry and token.
- `{"op":"software-update-start","token":"<64 lower-case hex>","confirm":true}`:
  recomputes plan, requires exact token, queues a single root-private job, starts
  a fixed transient systemd unit via systemd-run. No browser fields become commands.
- `{"op":"software-update-status"}`: bounded phase/status snapshot (or null).

Plans expire at the next 600-second boundary. A launch with ambiguous outcome is
not retried; same last plan token is rejected. Inventory additionally exposes
`updateEngineVersion=1`, `updateAvailable` (systemd available and state readable),
`rfsUpdate` (last job or null). Existing inventory remains read-only. The UI polls
only an active job and resumes status from inventory on reconnect.

## Transaction

Root-owned state is `/var/lib/routerforge-server/software-update` (0700). Each
`job-<id>` contains the pinned plan, preserved worker, candidate files and backup.
A single update lock serializes jobs. The worker shares the existing bootstrap
and managed reverse-proxy locks; pending proxy recovery or uncertain service
operations deny activation. It rechecks exact forward head and CI, downloads
pinned files, verifies Git blob hashes and Python syntax, saves the old sources
and revision, then atomically replaces each changed file. This is not a single
filesystem-wide atomic swap; a concurrent read-only RPC may need refreshing.
It verifies all installed blob hashes, revision, fresh software inventory,
reverse-proxy list and update-status RPC. Normal verification failures restore
old source files and revision, verify them, and mark `rolled_back`; interruption
or unconfirmed rollback remains blocked. Worker runtime is bounded to 420s.
No automatic reattempt, service restart, package install, firewall or DNS change.

State phases: queued, download, backup, activating, verify, applied, failed,
rolled_back, recovery_required. Job data/backup is retained (limit 16, no automatic
deletion). The durable state is not a general audit log or raw journal stream.

## Recovery

If `recovery_required`, inspect exact job and unit state from the server console.
Do not rerun start or delete state. For the specific ID printed by status, use
`python3 -B /var/lib/routerforge-server/software-update/job-<ID>/worker.py --rfs-update-recover <ID>`
only after checking the failed/inactive unit. The preserved worker requires the
same current job, inactive/failed unit (or confirmed not-found), locks, and exact
old/new hashes for all affected files. It restores only the known backup and
verifies the old RPC. External drift or failed verification stops recovery.

## Acceptance

Portable tests cover layout, plan and request guard. Linux-root fixtures exercise
actual temporary-file activation, backup, rollback and external-drift refusal.
The real systemd detached launch and future compatible DEV update require an
isolated server acceptance; no live production update was performed here.
APT remains simulation-only and no third-party install/update is enabled.
