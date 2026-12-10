# UBR-7C — verified live full capture to PC

Base r1598 `be9b70a006ef5cfd52ef958676307d8a65601e04`, CI 48096832687 success. This is the capture/storage part of UBR-7C, not disaster-recovery acceptance.

## User flow
Backups → Create → All apps and files → generate and save recovery key → acknowledge live-copy limits → create → copy/encrypt → verify → Download full copy. The browser uses its native download manager; the server streams a seekable file, with Range support through the existing guarded Admin namespace. The key is a random 256-bit recovery key, not a human password; keep it separately. The PC download is not confirmed or tracked by RouterForge.

## Storage / safety
- `.rff` (`full-<32 hex>.rff`) is distinct from RFUB/TAR.GZ/RFOM; root-owned private `universal-backup/full`, no reuse by legacy import/apply/export/schedules.
- Capture to a private temporary file on the same filesystem as Entware; explicit output-tree and prior UBR archive/recovery exclusions. The volatile `/opt/tmp` scratch directory is explicitly omitted because it can change during a live walk; persistent files retain strict identity and metadata checks. Profiles and schedules are included if present. Nested mounts and sockets are recorded as omissions by the codec. Unknown unsupported objects or detected concurrent changes fail closed. No stop/start/restart, no live apply, no native configuration restore.
- New full captures contain Entware data only. They neither request running-config nor embed a startup-config record. Older archives containing a native configuration record remain readable and verifiable.
- Runtime memory budget: MemAvailable (MemFree only when absent), minimum 32 MiB available, metadata budget one eighth capped at 64 MiB, entries derived from metadata budget; logical bytes up to codec safety ceiling 1 TiB. Free space checked before capture (128 MiB minimum) and during write, preserving 64 MiB reserve plus headroom. Concurrent external writes may still cause ENOSPC. The 256-row full archive listing bound is separate from the legacy 16-file bound. 2h timeout; no arbitrary legacy 2 GiB/8192 limit on this format.
- Full capture and read-back verification compare authenticated footer, metadata and digest before no-overwrite publication; fsync file and directory. Normal failure/cancel removes temporary file. Sudden process/power loss may retain a `.part-*` or uncertain publication; no automatic deletion/activation and no claim of crash-safe recovery. Inspect before retry. No archive or secret in RAM as a complete payload. Root-owned scheduled-key data is encrypted as part of the archive; no key returned in HTTP status or logs.
- `POST full-capture {confirm:CAPTURE_LIVE_ENTWARE,key}`, `POST full-verify {confirm:VERIFY_FULL_BACKUP,name,key}`, `POST full-delete {confirm:DELETE_FULL_BACKUP,name}`; shared job lock/status/cancel, `full_archives` list, `full_storage_error`, distinct `full_verified` state, `phase`, `bytes_per_second`. `GET download?name=<rff>` uses existing file authorization. Verify requires correct key. No new Core proxy exceptions or permissions.
- Failed full jobs retain a bounded `error_detail` with phase, entry/byte counters, operation stage and relative archive path when available. It contains no file contents or recovery key; the stable machine-readable `error` code is unchanged.

## Not done / next
This is live-filewise-not-snapshot; consistency across files, SQLite/WAL, third-party DBs, opkg/firmware identity, global quiescence and hardware acceptance remain open. Local staging requires sufficient space; direct no-local-spool transport, USB/SMB, large browser upload, password KDF and complete interruption recovery are open. Restore into new Entware/Core requires separate UBR-7D contract and actual hardware test. Do not treat archive as bootable, claim complete protection, or discard the old flash drive. The UI explicitly reports limits.

## Acceptance
Local isolated Go fixture uses actual full codec/adapter, exact r1598 AES-GCM code and a subset helper fixture. 4 new storage tests plus 9 codec regressions; full repo Go tests, HTTP Range/auth tests and mocked Chromium RU/EN are required gates on checkout/CI. No hardware capture has run. The same V4 runner uses exact source allowlist and CI watch; direct HTTPS asset download fallback with metadata digests (only on transport failure). No new dependencies.


## RFF V2 — RouterForge Full Backup

RFF is RouterForge's versioned full file-wise backup format. Preview and private extraction work on local copies of RFF. A private extraction is not an Entware installation or a firmware/configuration restore.

### Container

| Field | Representation |
|---|---|
| Signature | ASCII RFRFF followed by LF (six bytes total) |
| Version | One byte, 2 |
| Compression | One byte, 1 for Zstandard |
| Compression preset | One byte, 2 for Fast, 6 for Balanced, 17 for Maximum |
| Protection | One byte, 0 for SHA-256 integrity, 1 for AES-256-GCM |
| Record envelope | RFUB-ENC-1 followed by LF and 32 random salt bytes |
| Payload | Zstd-compressed full-backup TAR records with a format marker, validated metadata, omission records, an optional native configuration record in legacy archives, and a final manifest summary |

The signature field is exactly six bytes including the LF. The four one-byte fields are immediately after the signature. Unknown versions and algorithm values are rejected. The header is readable without a key. The header and record sequence are bound to each protection mode. In encrypted mode the outer header is included in key derivation; in unencrypted mode it is included in each checksum.

An envelope record starts with a big-endian uint32 plaintext length, followed by up to 64 KiB of payload and its protection bytes. The nonce uses the implicit uint64 record index. All records except the last nonempty record must be full size. The empty terminal record is mandatory and must be followed by physical EOF. The AAD contains the envelope header, index and length. AES-GCM records carry a 16-byte tag. Unencrypted records carry SHA-256 over the outer header, record AAD and payload. The archive digest displayed in Admin is SHA-256 over the entire container.

### Compression and key

The pure-Go klauspost/compress encoder maps the numeric presets to SpeedFastest, SpeedBetterCompression and SpeedBestCompression, respectively. They are encoder presets rather than exact reference libzstd tuning. Balanced is the default. One encoder or decoder worker is used and the Zstd window is at most 1 MiB. The encoder can emit raw Zstd blocks for incompressible data instead of expanding those blocks. An archive as a whole can still be larger because of metadata and record overhead.

Maximum requires at least 64 MiB of available memory. Unencrypted full captures omit the schedule store because it can contain existing recovery keys.

Encrypted archives use the existing randomly generated 256-bit recovery key (64 hex characters). HKDF-SHA256 with a fresh 32-byte archive salt derives an AES-256 key, with the V2 header included in the expand input. The first encrypted record is authenticated before Zstd sees the payload. Keep the key separately from the archive. Encryption is enabled by default and can be turned off explicitly.

A checksum detects accidental damage. With no secret, a party that can replace the archive can also recompute its checksums. Authentication uses a secret to establish that records and critical header fields have not been tampered with. Encryption also hides the contents, including configuration data. An unencrypted RFF exposes that data to anyone with the file.

### Import and recovery

Browser upload recognises RFF V2, legacy RFF, RFUB and TAR.GZ by content and is limited to 2 GiB + 64 MiB. Legacy RFF and RFUB share an outer signature and are distinguished by a bounded authenticated probe of the inner payload. A file already on the authorized Entware mount also uses content-based detection and can exceed the browser upload limit within the full-backup budget. The existing external USB/SMB workflow retains its RFUB contract. Independently of the filename, an encrypted upload requires its key. The upload key prefix is kept outside the stored archive. A full upload is verified before it becomes visible in the list. An archive stored as RFF can be exported through the standard full download endpoint.

Preview verifies the entire RFF and shows the first 100 paths, their sizes and whether /opt/tmp has an explicit omission record. Extract to private staging is a separate action bound to the preview's archive digest. It revalidates the archive and extracts only ordinary files and directories under the backup store, using private permissions. Links, special files, native configuration, ownership, saved permissions and xattrs are never applied. There is no live recovery action for an RFF. Staging is limited to four retained directories. Manage those directories separately from the original archives.

Legacy RFF uses the RFUB-ENC-1 envelope with a gzip-compressed full payload. Its header and key contract remain readable. The backend retains archive size, entry and metadata budgets, rejects duplicate or unsafe paths and bounds decoded volume. Cancelled or rejected work does not publish an archive or a staging directory.
