# Backup Center recovery boundaries

## Choose a workflow

- **Recover files.** Open a saved selective backup or upload an archive. Verification checks the archive before preview. The existing selective-file transaction checks conflicts and creates a safety copy before a separately confirmed application. Its journal supports inspecting or rolling back bounded changes.
- **Recover Entware.** Upload and verify an archive on separate upload storage, choose a prepared independent ext4 volume and stage the verified data there. Publish the recovered directory for inspection, resume a journalled operation, or reverse its publication.
- **Replace the drive.** For a readable source drive, use [offline RFOM migration](UBR-offline-migration.md) from a trusted independent Linux installation. Preserve the old drive, the RFOM and its key for rollback. The procedure requires manual activation.

## Recover Entware from Backup Center

The Admin process needs an operator-provided absolute directory in ROUTERFORGE_RFF_SPOOL. It must already exist, be owned by root with mode 0700, and be on an identifiable physical device independent of active Entware. It must also be on a different physical device from the chosen recovery target. No default spool is created. The regular Backup Center import and its local storage are separate. Browser uploads are limited to 2 GiB + 64 MiB. Keep archived inputs independently and manage the dedicated upload storage manually.

1. Open **Recover Entware**, choose the RFF file and upload it. Enter its recovery key to verify an encrypted file. For an open file, save a separate random 64-hexadecimal-character transaction key for later staging and journal operations.
2. Select an available, prepared ext4 drive and check it. The preflight requires an empty target with its native lost+found. Inspect the preview and exclusions before confirming preparation.
3. Wait for staging verification. Choose **Finish preparation** to publish an inspection directory named rff-restored-ID on the target. An explicit confirmation is required for every write transition. The published files remain offline.
4. Save the recovery reference shown in Technical details. After reloading, open a previous recovery by this reference, verify the archive again and choose the same target. Use **Check recovery status**, then **Resume** after interruption, or **Roll back recovery** to return a published tree to private staging. Keys are not kept by the browser or written to journals.

The Browser API accepts recovery references and mount identities issued by the server. It validates the physical devices and the mount ID again when opening the target and checks the pinned target through writes and journal transitions. The standalone worker below performs the same staging, read-back, publication and reversal.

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

## Platform and hardware gates

The archive-transfer worker and RFOM remain separate. New-drive formatting, vendor bootstrap, filesystem-root installation and activation need a reviewed device-pinned workflow. They are outside this CLI. Local tests use disposable files and cover stage, metadata, journal, promotion, restart and reverse transitions. Physical USB identity, real power-loss durability and activation remain hardware acceptance work.
