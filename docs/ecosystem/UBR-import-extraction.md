# UBR-3F.1 — verified import and isolated extraction

Base: `85db899e6c025b6d9a4ce56abe0f9416cd7b0e2c` (r1583).

## Scope

- Import RouterForge-format RFUB or TAR.GZ archives from a regular file on the same `/opt` mount outside the backup store. For a PC source, first upload over the existing SFTP workflow. A direct browser upload is not implemented. Ordinary arbitrary tarballs without the RouterForge manifest are rejected.
- Import encrypted RFUB exports by exact filename from `routerforge-universal-backup` on an already mounted USB/SMB volume. Source mount identity and file size/mtime are checked; the isolated child streams ciphertext, never receives the key, and must exit successfully before publication. No credentials, new mounts, source deletion, or source writes.
- Verify archive framing, entry hashes, metadata, terminal manifest and, for RFUB, authenticated frames. Import is a private temporary file, followed by verification and publication under a new random name. No overwrite. A failure at publication is reported as uncertain, not retried blindly.
- Inspect the archive with an authenticated, POST-body key. A single last inspection retains bounded entry metadata in memory, served in pages of 100 via the existing root-authorized files namespace. No key in URL, worker argv, persistent record or job response.
- Extract the entire archive or up to 64 explicitly selected files/subtrees (subject to the existing 8 KiB request limit). The job is bound to the exact inspected archive, job ID and SHA256. The full archive is revalidated to EOF before the new private directory is published. Traversal, links, nonregular objects, duplicate entries and file/parent collisions are rejected. The input archive is never overwritten.
- Extracted data is plaintext: directory permissions 0700, files 0600, original metadata retained in `RECOVERY-MANIFEST.json`. No extracted file is made executable or activated. The destination is a random `recovery-*` directory in `/opt/var/lib/routerforge/universal-backup`, excluded from capture. The existing limit of 16 archives, 8192 objects and 2 GiB source data is retained. Up to four extraction trees (including interrupted `.restore-*` trees) can exist; inspect and remove old trees manually. A 32 MiB reserve is checked throughout writes, not a guarantee against concurrent external storage use. No whole-file or whole-archive RAM staging.

## Not yet implemented

Direct browser upload, external TAR.GZ import, live conflict planning, pre-change safety snapshots, transactional replacement/rollback of installed files, native KeeneticOS full backup, scheduling and persistent job history. Isolated extraction is not live restoration; never mark it as full recovery or use it to automatically overwrite `/opt`. Existing archives can contain omissions and do not establish completeness of applications. A crash or I/O failure can leave private partial trees/files requiring operator review. Only UBR-3F.1 is included in this candidate; full hardware testing remains scheduled for UBR-6.

## Checks

Go tests cover encrypted/plain import and selective/full isolated extraction, wrong keys, digest mismatch, malformed/truncated streams, path traversal, parent collisions, symlink source rejection, cancellation, unchanged live files, authorization and stale preview IDs, and external read fixture mount checks. Real USB/SMB, browser, device update and recovery acceptance remain pending. Core, package worker, DNS, Config Vault format, mount options and router/Entware settings are not changed.
