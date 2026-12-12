# Backup Center — offline recovery

## Choose a workflow

- **Recover files.** Open a saved selective backup or upload an archive. Verification checks the archive before preview. The existing selective-file transaction checks conflicts and creates a safety copy before a separately confirmed application. Its journal supports inspecting or rolling back bounded changes.
- **Recover Entware.** Upload and verify an archive on separate upload storage, choose a prepared independent ext4 volume and stage the verified data there. Publish the recovered directory for inspection, resume a journalled operation, or reverse its publication.
- **Migrate a readable drive offline.** The separate [RFOM procedure](ENTWARE_MIGRATION.md) remains available from independent Linux.

## Recover Entware from Backup Center

The Admin process needs an operator-provided absolute directory in ROUTERFORGE_RFF_SPOOL. It must already exist, be owned by root with mode 0700, and be on an identifiable physical device independent of active Entware. It must also be on a different physical device from the chosen recovery target. No default spool is created. The regular Backup Center import and its local storage are separate. Browser uploads are limited to 2 GiB + 64 MiB. Keep archived inputs independently and manage the dedicated upload storage manually.

1. Open **Recover Entware**, choose the RFF file and upload it. Enter its recovery key to verify an encrypted file. For an open file, save a separate random 64-hexadecimal-character transaction key for later staging and journal operations.
2. Select an available, prepared ext4 drive and check it. The preflight requires an empty target with its native lost+found. Inspect the preview and exclusions before confirming preparation.
3. Wait for staging verification. Choose **Finish preparation** to publish an inspection directory named rff-restored-ID on the target. An explicit confirmation is required for every write transition. The published files remain offline.
4. Save the recovery reference shown in Technical details. After reloading, open a previous recovery by this reference, verify the archive again and choose the same target. Use **Check recovery status**, then **Resume** after interruption, or **Roll back recovery** to return a published tree to private staging. Keys are not kept by the browser or written to journals.

The Browser API accepts recovery references and mount identities issued by the server. It validates the physical devices and the mount ID again when opening the target and checks the pinned target through writes and journal transitions. The standalone worker below performs the same staging, read-back, publication and reversal.

## Restore the existing Entware volume

Current-volume restore verifies the archive as it extracts into a private
directory on the active volume. It checks free space as it writes and reads
the staged data back before allowing activation. A failed extraction cannot
be activated. Keep the existing installation running until preparation is
complete and the recovery worker takes over.

Successful data restoration is not rolled back because a service fails to
start or its health probe fails. The result is restored_unverified, with the
startup cause retained in the transaction. Attempt all services even when one
fails. Optional scripts that cannot be safely executed by the restore worker
are retained as files and reported as warnings, not as a failed restoration;
their normal native startup behavior is not rewritten. A stop script error
does not prevent switching if the process check confirms the target is no
longer in use. A process using the volume still blocks switching. Interrupted
startup resumes the already verified installed tree, while an interrupted
rollback continues the recorded rollback. Keep the transaction when
investigating a failed or degraded attempt.

Completed private file-recovery stages have no fixed count limit. Create
another stage as long as space is available. The operation never deletes
other completed stages to make space.

A blank drive still needs a native Keenetic facility to prepare and mount the
target, launch recovery without Entware, and receive the input from PC or NAS.
The existing package bootstrap needs OPKG; the independent RFF utility
requires a mounted target. These entry points do not yet provide the complete
in-router blank-drive workflow.

## Detached RFF worker

Use a trusted Linux system and a RouterForge Admin binary built with the RFF worker. Run as root. The target must already be mounted as an independent writable ext4 filesystem with only its empty native lost+found. Keep the input archive, executable, root system and active Entware on physically separate storage from the target. Disk and partition identities must be resolvable through sysfs. This version refuses virtual or stacked devices that it cannot safely identify. Keep the original Entware drive disconnected or read-only and exclude other writers for the duration.

Choose a unique transaction ID made up of 32 lowercase hexadecimal characters. Verify the archive and independently record its SHA-256. Every operation requires the same archive, digest, target, ID, and explicit offline confirmation. Use the existing recovery key for encrypted RFF. For unencrypted RFF use a separate random 32-byte hexadecimal transaction key to authenticate the journal. Keep the key separately and provide it on stdin.

```sh
routerforge-admin --rff-recovery stage --archive /secure/backup.rff --volume /mnt/new-entware --transaction ID --sha256 VERIFIED_SHA --confirm-offline < /secure/recovery-key
routerforge-admin --rff-recovery promote --archive /secure/backup.rff --volume /mnt/new-entware --transaction ID --sha256 VERIFIED_SHA --confirm-offline < /secure/recovery-key
```

Stage authenticates the archive through EOF and checks its SHA-256 before creating the private tree. It preserves regular files, directories, permitted symbolic links, hardlinks, FIFOs, numeric ownership, supported permissions and mtime, and user.* xattrs. It checks read-back before sealing READY. Explicit archive exclusions are counted. The worker refuses other omissions, unsupported xattr namespaces, unsafe links, setuid/setgid and unsupported metadata. A native configuration record in an older archive is kept in the archive and is not restored to the Entware tree.

Promotion records its intent and atomically renames the entire staged directory to rff-restored-ID on the target volume. This is a recovered directory tree for inspection. It does not populate the filesystem root with its contents, switch Entware, or start services. It never replaces an existing directory. Check the returned destination before any separate manual workflow.

Use the same arguments with **resume** to finish the recorded promotion or rollback after interruption. Use **rollback** to move an intact published tree back to its private staging directory. A modified tree, wrong archive, changed device identity, collision, unexpected target object, or modified journal blocks the transition. A canceled or failed initial stage lacks READY and stays private. Start a fresh transaction on a clean target after preserving and removing the incomplete wrapper manually. Archive and key remain independent. Publication and reversal use a durable journal and a single no-overwrite rename each.

## Limits of recovery

Full RFF recovery prepares a verified directory on a detached volume. It does not replace active `/opt`, populate the filesystem root, format a drive, change KeeneticOS or start Entware services. Do not boot or activate a partially restored tree. Hardware compatibility and power-loss durability must be checked on the actual device. Native router configuration must be saved and restored separately using vendor-supported procedures.

See [Backup Center](BACKUP_CENTER_EN.md) for ordinary backup, import and scheduling.

## Prepare a replacement drive with one router USB port

Use only an archive from a trusted installation; a restored operating environment contains executable programs and privileged metadata. Mount the prepared ext4 target with `nosuid,nodev,noexec` on the independent host. These are temporary mount flags and the utility requires them throughout preparation.

The standalone `routerforge-recovery` utility prepares the filesystem root of a replacement drive from RFF on an independent Linux host. It does not need the original Entware drive or a running RouterForge service. This is a PC-assisted workflow, not an in-router bootstrap. Keep the replacement drive disconnected from the router until the utility has completed and the drive is safely unmounted. Do not boot a partly installed tree. The existing detached inspection-directory workflow remains available.

Build the independent utility from the matching source with the supported Go SDK:

```sh
CGO_ENABLED=0 go build -mod=readonly -trimpath -o routerforge-recovery ./components/recovery
```

Download the RFF from NAS or use a saved PC copy, keep its recovery key separate. No manually recorded SHA-256 is required. For an encrypted RFF use the original key; for an unencrypted RFF use a new random 64-character hexadecimal transaction key during preparation and resume. The archive inspection accepts an empty key for an unencrypted RFF. Supply keys through stdin, not command-line arguments. Inspection checks the supported recovery metadata and reports whether startup and package database entries are present; it does not prove that the router can boot them.

```sh
./routerforge-recovery inspect --archive /secure/backup.rff < /secure/recovery-key
sudo ./routerforge-recovery prepare --archive /secure/backup.rff --volume /mnt/new-entware --transaction ID --confirm-prepared-volume < /secure/recovery-key
```

Use the same physical independence rules as the detached worker. The target must be an already mounted ext4 volume with only its native empty lost+found. It must not be a mounted active Entware volume or share the physical drive holding the archive, executable or host root. If the device identities cannot be established, the operation refuses to proceed. Virtual or stacked storage may not qualify. There is no automatic formatting or mount operation.

The utility computes SHA-256 automatically; `--sha256` is optional if an independently recorded digest exists. An automatically computed digest establishes local identity, not provenance of a plaintext archive. Inspection checks the complete archive and reports up to 64 incompatible entries without extracting files. Replacement preserves regular-file SUID/SGID and directory SGID bits from trusted archives; the detached inspection-directory mode still rejects them. A structurally validated socket omission under `/opt/var/run/` or `/opt/run/` is counted separately and not recreated as a file: the corresponding service creates its socket on startup. Ordinary files, including names ending in `.sock`, are restored and verified normally. Other non-explicit omissions still block replacement. The detached inspection-directory policy is unchanged.

Preparation stages and verifies the entire RFF, authenticates the recovery journal, then transfers verified top-level entries into the target filesystem root without overwriting existing entries. If interrupted after READY, use `resume` with exactly the same arguments and key; it verifies the staged and installed entries before continuing. An interrupted initial stage without READY is not automatically discarded: preserve evidence and restart on a clean prepared drive. An unrecognised or damaged journal blocks the operation. Native lost+found is preserved; an explicitly excluded volatile `/opt/tmp` is recreated empty with mode 1777. The completed operation verifies installed data and removes its authenticated staging journal before reporting `replacement_prepared`. The original archive is retained. The utility does not start applications or switch `/opt`.

The `replacement_prepared` result means the supported archive contents are present at the target filesystem root. The router must still be powered off, the old drive removed, the replacement inserted and boot compatibility verified. Native KeeneticOS settings, excluded backup data and storage credentials are not recovered by this workflow. Router-side bootstrapping and automatic activation are not supported by this utility.
