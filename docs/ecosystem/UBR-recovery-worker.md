# Backup Center recovery boundaries

## Choose a workflow

- **Recover files.** Open a saved selective backup or upload an archive. Verification checks the archive before preview. The existing selective-file transaction checks conflicts and creates a safety copy before a separately confirmed application. Its journal supports inspecting or rolling back bounded changes.
- **Recover Entware.** Upload and verify an archive on separate upload storage, choose a prepared independent ext4 volume and stage the verified data there. Publish the recovered directory for inspection, resume a journalled operation, or reverse its publication.
- **Migrate a readable drive offline.** The separate [RFOM procedure](UBR-offline-migration.md) remains available from independent Linux.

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

### DEFERRED — publication into active Entware

The offline worker prepares a separate inspected tree. Publication into active /opt and automatic activation are deferred. KeeneticOS can fall back to running Entware startup scripts if the configured startup script is absent. No verified gate prevents all Entware services and event handlers from starting during an interrupted publication. Backup, verification, selective restoration and offline extraction are independent of this gate.

Публикация в действующем /opt и автоматическая активация отложены. При отсутствии штатного скрипта запуска KeeneticOS может запустить сценарии Entware напрямую. Для прерванной публикации пока нет проверенной блокировки всех сервисов и обработчиков. Создание и проверка копий, выборочное восстановление и извлечение на отдельный том доступны независимо.
## Краткая инструкция

1. Откройте **Создать копию → Все приложения и данные**. Этот режим читает постоянное дерево Entware, включая файлы программ вне каталога RouterForge. Проверьте перечень пропусков. Файловая копия работающей базы данных может потребовать восстановления средствами самой базы.
2. Выберите шифрование и скачайте готовый архив на компьютер. Храните ключ шифрования отдельно. Архив без шифрования проверяется на целостность.
3. Откройте **Восстановить**. Для отдельных файлов используйте предварительный просмотр и подтверждение выбранных изменений. Для полного дерева выберите подготовку восстановления системы, загрузите RFF, проверьте его и выберите отдельный подготовленный ext4-том. Когда требуется ключ журнала для открытого архива, сохраните его вместе с идентификатором операции.
4. После подготовки проверьте извлечённое дерево в каталоге rff-restored-ID. Операции продолжения и отката относятся к этой подготовке. Сервисы из извлечённого дерева не запускаются.
5. Для автоматизации выберите профиль, расписание и одно из доступных хранилищ. Создание профиля само по себе не включает расписание.
## Reproduce the local browser acceptance

Install the Admin frontend dependencies, then run from the repository root with Node and Python available. Use a fresh evidence directory.

```sh
npm --prefix modules/admin/frontend install --no-package-lock
python -m pip install playwright==1.56.0
python -m playwright install chromium
python tests/backup_center_browser_acceptance.py --evidence /path/to/evidence
```

Pass --chromium with a local Chromium executable to use an existing installation. The runner starts its own loopback Vite server, prepares and removes its own test entry points, and saves PNGs and a JSON report. The API fixture checks the complete schedule-create request and disabled outcome. Chromium sends the RFF body over HTTP with throttling and exercises partial progress, cancellation, retry and completion. The capture fixture checks that the active job yields to the verified result. These checks do not require a router or evidence from an earlier run.

Для локальной браузерной приёмки выполните команды выше из корня репозитория и укажите новый каталог evidence. Отчёт и снимки отражают сценарии с локальной API-фикстурой. Проверка загрузки использует реальную HTTP-передачу в loopback. Проверка на DSTest проводится отдельно.