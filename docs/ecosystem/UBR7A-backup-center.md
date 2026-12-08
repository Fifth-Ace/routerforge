# UBR-7A — Backup Center 2.0 / first integrated UX candidate

BASE `660236e9c86d36488a2ea12ff98869446b0eb17d`, RouterForge dev. Approved direction: the user should be able to back up and restore through the router UI, with a computer only storing the backup. No second USB, Linux host or manual package reinstall required in the target full disaster recovery scenario. This changes the roadmap, not current product capabilities.

## Candidate scope

- One Backup Center: Overview / Backups / Automation / Settings. The legacy RecoveryCenter is reachable from Settings, and contextual service recovery still opens it directly. The old operation tab is replaced by a status strip and operation details. Current background jobs remain in the existing Admin backend, without a new worker or scheduler.
- Creation is one source choice followed by a single form for apps, files/folders, or router settings. Existing presets, path picker, saved sets, package list, native config, import, inspection, restore planning, apply, rollback and old snapshots remain available. Full-router mode is explicitly disabled until UBR-7B–D; `/opt` capture is not labelled full disaster recovery. Existing archive limits and omissions are still enforced. No claim of complete app discovery.
- Encrypted archives use the existing random recovery key. Download the key only on explicit click, save it separately and securely; the browser is not a permanent key store. No password/KDF migration in this candidate. Archive verification is existing backend behavior; download completion on PC is not tracked or asserted.
- USB/SMB mount listing adds `same_filesystem` advisory metadata. Same filesystem is shown under the main drive, not as independent storage. `false` means a different filesystem, not proof of a separate physical device. Unknown stays unknown. Same filesystem export is disabled in this UI, backend's authoritative st_dev check remains unchanged. Import from a same-volume source is not newly prohibited.
- Schedule creation can explicitly opt into `enable_now` in a single existing locked mutation. Existing callers omitting this field continue to create a disabled rule. No immediate run, no extra request, no hidden activation. The existing rotation/retention/failure behavior is unchanged.
- Local backup source scope, safety checks, authentication, package worker, Core, firmware, Entware, existing archive formats and third-party modules are not changed. No auto-deletion of retained UBR-6 evidence.

## Acceptance and evidence

Targeted tests: exact source blobs, Svelte standalone production build, existing backup-catalog tests, mocked Chromium UI (RU/EN, navigation, same-volume, create, verification with omissions, download key, restore staging and schedule opt-in), Linux cross-compile of control tests, CI actual Go test and rolling Dev publication if explicitly activated by the operator. Hardware acceptance on DSTest is separate. A fixture result is not proof of real backup/restore. No unsupported full-backup UI control may start a mutation. All secret data in fixtures is synthetic.

## Remaining work

UBR-7B: streaming full Entware capture, metadata, consistency and resource budgets. UBR-7C: large archive transfer, password/KDF versioning, storage and compatibility. UBR-7D: independent recovery bootstrap from fresh Core, safe activation, durable recovery and rollback after reboot. UBR-7E: automation/notification UX and cross-view progress, durable history. UBR-7F: replace USB on DSTest and restore via web UI, actual storage/ABI/health verification. W4.9 implementation deferred; architecture contract retained. UBR-6 retained-tree PASS is not a full disaster-recovery result.
