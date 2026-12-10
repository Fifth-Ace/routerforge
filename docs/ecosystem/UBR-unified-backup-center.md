# UBR-3A-E: unified backup workspace and generic application discovery

Base: `4e1132453983acb7730a2dd5131e96226c419e3a` (r1582).

## User workflow

The existing Admin Recovery tab now opens Backup Center, with separate backup and native recovery workspaces. The default backup view shows archive count/size, profiles, detected integrations, and explicit creation. A four-step wizard selects sources, explains the current local-first storage contract, configures protection, and reviews the actual source paths before capture. Archives retain verify, download, external copy, and delete. Keys are not persisted; the UI clears them after starting operations or leaving their context. The operation view shows the last in-process job, not an invented persistent history. Native Config Vault/DNS/NFQWS operations are kept in the system recovery workspace.

## Shared discovery

The Admin wizard reads the same cached `/api/catalog` GET as the Home page and reuses `railInstalledIntegrations` for application identity/deduplication. No additional HTTP probing, process scanning, catalog refresh mutation, or Core code changes. Installed package membership is cross-checked against the existing UBR opkg inventory. Any installed package can be selected, not just a predefined application. No hardcoded NFQWS/AWG presets remain in the generic UBR chooser; previously saved profiles remain usable. Manual installs without a package owner can be selected via explicit paths or the existing read-only file listing API restricted in the chooser to `/opt`. Existing server-side capture validation remains authoritative.

Package-owned regular files are proposed using the existing bounded package plan. Exact-name paths under etc, var/lib and share are separate suggestions and require explicit selection; catalogue detection paths are also untrusted hints, never automatic sources. Do not infer dependencies, user data or ownership by loose name prefix. The user can add/remove paths or browse directories. The 64 source path, 8192 object and 2 GiB limits remain. A large package may be incomplete: omissions and unknown owner are explicit, not marked as a full application backup.

## Config Vault limit

When the current managed file inventory fails (including >128 files), the overview returns existing snapshots and state, an explicit inventory error and `capture_available:false`. New capture still uses the original fail-closed inventory check and original 128 file/byte limits. No partial Config Vault snapshots, retention changes, widening of restore privileges, or new live writes. Existing snapshot inspection remains accessible; operations requiring a fresh complete safety snapshot can still fail closed.

## Acceptance and boundaries

Verify the same installed extension identities on Home and Backup Center; select an arbitrary package, an unpackaged app, and two applications; inspect candidate paths and omissions. Browse /opt without selecting symlinks; save a profile; create a small encrypted archive, verify correct/incorrect key, download, and test copy to a separate supported mounted volume if available. Confirm that existing Config Vault snapshots remain visible with a 129-file inventory and capture is disabled. Browser and actual hardware acceptance are required; r1582 UI screenshots are not proof of working backup or restore. Universal RFUB import, restore preview, live restore, full KeeneticOS backup, schedules, persistent job history, and Home-card shortcut are not included. They are later steps. No new RAM staging, package worker, Core, router settings, firmware or Entware changes. Release dev only.

## Physical Entware drive replacement

The RFF import and private extraction workflow operates on the current Entware installation. For a detached ext4 volume and a replacement drive, use [RFOM offline migration](UBR-offline-migration.md). Its operator CLI runs metadata preflight, capture, verification, private restore and separately confirmed journalled promotion. Physical activation and rollback remain manual.
