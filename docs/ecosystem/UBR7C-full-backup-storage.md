# UBR-7C — verified live full capture to PC

Base r1598 `be9b70a006ef5cfd52ef958676307d8a65601e04`, CI 48096832687 success. This is the capture/storage part of UBR-7C, not disaster-recovery acceptance.

## User flow
Backups → Create → Entire router → generate and save recovery key → acknowledge live-copy limits → create → copy/encrypt → verify → Download full copy. The browser uses its native download manager; the server streams a seekable file, with Range support through the existing guarded Admin namespace. The key is a random 256-bit recovery key, not a human password; keep it separately. The PC download is not confirmed or tracked by RouterForge.

## Storage / safety
- `.rff` (`full-<32 hex>.rff`) is distinct from RFUB/TAR.GZ/RFOM; root-owned private `universal-backup/full`, no reuse by legacy import/apply/export/schedules.
- Capture to a private temporary file on the same filesystem as Entware; explicit output-tree and prior UBR archive/recovery exclusions. Profiles and schedules are included if present. Nested mounts and sockets are recorded as omissions by the codec. Unknown unsupported objects or detected concurrent changes fail closed. No stop/start/restart, no live apply, no native configuration restore.
- Current KeeneticOS running-config is required and bounded; not startup-config, firmware or proof of exported secrets. User should separately save native startup-config.
- Runtime memory budget: MemAvailable (MemFree only when absent), minimum 32 MiB available, metadata budget one eighth capped at 64 MiB, entries derived from metadata budget; logical bytes up to codec safety ceiling 1 TiB. Free space checked before capture (128 MiB minimum) and during write, preserving 64 MiB reserve plus headroom. Concurrent external writes may still cause ENOSPC. The 256-row full archive listing bound is separate from the legacy 16-file bound. 2h timeout; no arbitrary legacy 2 GiB/8192 limit on this format.
- Full capture and read-back verification compare authenticated footer, metadata and digest before no-overwrite publication; fsync file and directory. Normal failure/cancel removes temporary file. Sudden process/power loss may retain a `.part-*` or uncertain publication; no automatic deletion/activation and no claim of crash-safe recovery. Inspect before retry. No archive or secret in RAM as a complete payload. Root-owned scheduled-key data is encrypted as part of the archive; no key returned in HTTP status or logs.
- `POST full-capture {confirm:CAPTURE_LIVE_ENTWARE,key}`, `POST full-verify {confirm:VERIFY_FULL_BACKUP,name,key}`, `POST full-delete {confirm:DELETE_FULL_BACKUP,name}`; shared job lock/status/cancel, `full_archives` list, `full_storage_error`, distinct `full_verified` state, `phase`, `bytes_per_second`. `GET download?name=<rff>` uses existing file authorization. Verify requires correct key. No new Core proxy exceptions or permissions.
- Failed full jobs retain a bounded `error_detail` with phase, entry/byte counters, operation stage and relative archive path when available. It contains no file contents or recovery key; the stable machine-readable `error` code is unchanged.

## Not done / next
This is live-filewise-not-snapshot; consistency across files, SQLite/WAL, third-party DBs, opkg/firmware identity, global quiescence and hardware acceptance remain open. Local staging requires sufficient space; direct no-local-spool transport, USB/SMB, large browser upload, password KDF and complete interruption recovery are open. Restore into new Entware/Core requires separate UBR-7D contract and actual hardware test. Do not treat archive as bootable, claim complete protection, or discard the old flash drive. The UI explicitly reports limits.

## Acceptance
Local isolated Go fixture uses actual full codec/adapter, exact r1598 AES-GCM code and a subset helper fixture. 4 new storage tests plus 9 codec regressions; full repo Go tests, HTTP Range/auth tests and mocked Chromium RU/EN are required gates on checkout/CI. No hardware capture has run. The same V4 runner uses exact source allowlist and CI watch; direct HTTPS asset download fallback with metadata digests (only on transport failure). No new dependencies.
