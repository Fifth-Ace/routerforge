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
