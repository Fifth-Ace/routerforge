# Backup Center

[Русский](BACKUP_CENTER.md)

Open Backup Center in the management module. Availability depends on the installed Admin version.

## Create a backup

1. Select the entire Entware installation, applications, or files and folders. A full backup captures persistent `/opt` files, including third-party software. Review omissions. Temporary data and existing archives are excluded. This is a file-level backup, not a firmware image or a guarantee of application-consistent live database snapshots.
2. For full backups choose Fast, Balanced or Maximum compression and optional encryption. RFF V2 uses Zstandard and optional AES-256-GCM. Keep the 64-character hexadecimal recovery key separately; lost keys cannot be recovered. Plaintext backups may contain sensitive information.
3. Choose local or external storage. Full backup transfers require enough local space to create and verify the archive first. If configured to remove the local full archive, removal occurs only after confirmed external publication. Failure preserves the local copy. Selective capture transfers to the chosen destination within the same job and retains the local copy.
4. Follow the actual job status. Download the verified backup to a computer or confirm its presence on external storage. Backups on the Entware drive alone do not protect against its failure.

## USB and NAS storage

In Settings, name an existing mounted volume or add an SMB 2/3 profile. Enter the server, port (normally 445), share, optional existing subdirectory, user, password and optional domain. Native SMB does not require mounting the share through KeeneticOS. Use a dedicated account limited to the backup directory.

A profile check reports the last successful check, archive count and free space when available. Editing an SMB connection requires the password and revalidates the backup directory. Create a different profile for a different directory. Removing a profile preserves its archives; remove dependent schedules first.

SMB signing is required. For encrypted transport, enforce SMB3 encryption on the NAS: the client API does not independently enforce that policy. Signing is not encryption. NAS credentials are stored locally with AES-GCM; both the credential store and key are excluded from backups. Host root access can read both.

Existing mounted-volume exports use the `routerforge-universal-backup` directory. The volume must support hardlinks and fsync. An alias of the Entware filesystem is not an independent backup destination. Storage marker and identity checks prevent unintended writes after a storage change. Native SMB publication never replaces an existing name. Full read-back and SHA-256 verify transfers.

## Automation

Choose a full Entware backup or a saved selection, elapsed interval or daily/weekly local time and time zone, storage and retention. Full rules support up to 30 backups, compression and optional encryption. A local time skipped by a daylight-saving transition is skipped; a repeated time runs at its first occurrence.

Retention only removes verified archives recorded by the same rule after a successor is confirmed. Manual and unrelated archives remain. A verification failure or interrupted retirement disables the rule. Preserve the archive names and SHA-256 values in Schedule details, verify the newer copy and preserve any remaining `.ubr-retire-*` file. Do not remove unknown files or edit the ledger. After safe reconciliation, delete the interrupted rule and create a new one; existing archives are outside the new rule's automatic retention.

## Recovery

Choose a local, computer or external archive and provide the recovery key when required. Import and verification precede recovery. Selective restoration uses preview, explicit confirmation and available rollback. Full RFF recovery prepares a separate inspected directory; replacing active `/opt` and automatic Entware activation are not supported. Independent devices are required for detached full recovery.

RFF V1/V2, RFUB and supported TAR.GZ archives follow their respective format contracts. RFOM is a separate operator format for migration from a readable source drive.

If some services still need verification after a restore, the overview and operation history show that result. The safety copy remains available in the recovery details until you remove it.

- [Offline RFF recovery](BACKUP_RECOVERY.md)
- [Offline Entware migration](ENTWARE_MIGRATION.md)
