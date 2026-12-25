# Server Manager

Server Manager is an optional RouterForge module for managing configured Linux servers. [RouterForge Server](https://github.com/Fifth-Ace/routerforge-server) (RFS) is a separate Linux application; it is not installed on the router by this module. Available actions depend on installed component versions and advertised server capabilities.

## Monitoring

1. On a server you administer, use `rfs monitor enable` and `rfs monitor status`. The RFS API listens on loopback `127.0.0.1:18765`; health is local and protected status/capability requests require a bearer token.
2. Use a trusted HTTPS reverse proxy for remote access. Do not expose the internal HTTP API directly.
3. Add a server and RFS API connection in the RouterForge server workspace. Enter its HTTPS address and port and bind its token using the supported interface or indicated CLI. Keep tokens out of URLs and logs.
4. Explicitly enable monitoring and choose the check interval. CPU, memory, swap, storage and network metrics are shown when provided by the server. Missing values are not zero; network counters are cumulative. History is bounded and may reset after a restart.

## SSH and files

Configure a trusted SSH connection and verify the server's host key independently. The terminal and SFTP tools use the saved credential profile and the pinned host key. Open them explicitly. A trust or credential change can revoke an existing session. File management provides supported browse, transfer, edit, rename, copy, delete and permission operations. Transfers are bounded and use temporary files; a disconnected operation may have an uncertain outcome. Refresh the directory before retrying. Do not assume a remote edit or transfer is an atomic transaction.

## Software and reverse proxy

The software workspace displays detected applications, services and containers. Available management operations depend on RFS capabilities and permissions. Review plans before applying changes. A disconnected operation is not automatically repeated. Managed reverse-proxy profiles use the existing trusted SSH connection to RFS. They do not automatically adopt unrelated listeners, change DNS/firewall rules or provision certificates. Keep a working server-side backup before changing a public service.

## Security and portability

External management uses authenticated HTTPS; direct private-address access follows the Core access policy. Do not expose a raw LAN port through a proxy that rewrites the original public Host and client identity. Verify SSH fingerprints and use least-privilege credentials. Exported catalogue metadata may contain private addresses and names; credentials and trust material are not included. Imported connections must be reviewed before activation.

See [architecture](ARCHITECTURE.md), [chart contract](CHARTS.md) and [security policy](../SECURITY.md).

### W4.9C — Backup Center (DEV)

The Backups tool uses the established root-authorized SSH catalogue connection, host-key trust and credential vault. The module advertises `backup_engine`; the server advertises `backup rpc` schema 1 and `configuration: 1` for the extended management API. The separate backup workspace uses a bounded fixed SSH exec request, not the terminal or a new VPS port. Repository password and S3 credentials are entered through the HTTPS-origin-only credentials endpoint, never returned or stored on the router. SFTP requires an already configured SSH alias, key and verified host key on the server. Local/NAS directories must already exist and NAS must be mounted. Restic is installed explicitly by the administrator.

Tasks, storage registration, scheduler controls, retention preview, exact snapshot selection, isolated restore, and server-side background run monitoring are available in the workspace. Closing the workspace does not cancel a running operation. After an ambiguous transport failure, refresh before retrying. Retention deletion remains an explicit RFS CLI operation; no automatic deletion is performed. A system snapshot is a live file-level copy, not an atomic disk image; restore extracts into a private directory. Full system recovery is not available yet.
## Dashboard

The main Dashboard can show independent Server, CPU, RAM, Swap and Server Disks
widgets for configured servers. Each instance has its own source, title and
size. Customize opens the widget catalogue and per-widget settings. Drag the
handle to move a widget, or use its arrow keys. The settings menu can duplicate
the instance or restore a standard workspace template.

All server widgets on the Dashboard read the same Server Manager catalogue and
cached monitoring history. Metrics and disk choices reflect the capabilities
of each connection. Current RFS monitoring exposes the root filesystem. A
stopped connection or missing disk remains selected and is shown as unavailable.
The layout stores catalogue IDs and disk identifiers. Existing monitoring
credentials stay in Server Manager. Router settings are saved in
`/opt/etc/routerforge/dashboard.json` and included in the RouterForge backup
preset. Existing browser layouts are imported when no router layout exists.

## Карточки серверов

На главной странице через «Настроить» можно добавить отдельные карточки CPU,
RAM, SWAP, дисков или обзор сервера. У каждой карточки свой источник, название,
размер и положение. Все карточки используют общий снимок мониторинга Server
Manager. При недоступности сервера или накопителя выбор сохраняется.
Конфигурация входит в резервное копирование настроек RouterForge.
