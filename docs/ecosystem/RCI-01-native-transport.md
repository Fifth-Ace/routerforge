# RCI-01 — Keenetic Native Transport / Native Gateway extension

P0, dev baseline r1626 (`98c2dd274a0588ad47a230f9924e77e8b64583e7`).

## Current delivery: RCI-01B

- One internal Go transport for RouterForge DNS and NFQWS RCI clients, with legacy behavior when no credential is configured.
- Native requests are limited to the exact local RCI origin for automatic credential injection. No HTTP proxy, redirects, authorization fallback, or application-level mutation retries.
- Settings: manual token, explicit native automatic provisioning, check and local forget. Automatic provisioning is not run at boot. It uses `authentication token generate RouterForge` and `system configuration save`; the latter saves current KeeneticOS configuration, not just the token. Native token revocation is separate and remains in KeeneticOS. No changes to other applications' credentials.
- Private credential file under `/opt/var/lib/routerforge/keenetic-auth`. New selective backups omit this directory (including encrypted selective backups). Full unencrypted RFF omits it; encrypted full RFF may retain it. Other applications' token handling is out of this scope. The token can be invalid after restoring to another device or rolling back native configuration.
- A successful RCI `show/version` response cannot establish token validity on firmware permitting anonymous local requests. No invalid-token enforcement claim on that firmware. Hardware provisioning, mutation acceptance and reboot verification are still pending.
- CLI contract reference: https://forum.keenetic.ru/topic/31748-521-cli-пропала-возможность-читать-startup-config-файл-в-текстовом-виде/?comment=261236&do=findComment ; persistence discussion: https://forum.keenetic.ru/topic/29593-52-a2-токен-удаляется-после-перезагрузки/?comment=260949&do=findComment

## Proposed next extension: RCI-01D — Native Gateway / Integration SDK

The owner requested an extensible mechanism for third-party integrations, without hard-coding every application's name in RouterForge. Design direction, **not an implemented external endpoint**:

- Versioned documented capability API hosted by existing Core; optional SDK/CLI wrappers for Go, Python and shell. No new daemon or intercepted port. No dependency on an undocumented upstream SCGI socket.
- Declarative integration registration (unique application ID, API version, requested capabilities, metadata), building on existing integration catalogue/manifest mechanisms where compatible. A manifest is a request for permissions, never a grant. Explicit local administrator approval, individual client credentials, independent revocation and expiry.
- Semantic operations with narrowly scoped arguments, e.g. `interfaces.read`, `policies.read`, `dns.resolvers.read`; separately approved, validated mutations only when necessary. No arbitrary HTTP/RCI passthrough, arbitrary NDMC command, or access to the shared KeeneticOS admin token. Unknown capabilities fail closed. Keep configuration and credentials separate.
- Local-only transport for service clients, independent of any LAN browser trust. Evaluate Unix sockets vs existing authenticated Core transport (Entware curl on DSTest lacks UnixSockets; provide a small compatible client if needed). Never expose a raw admin RCI proxy on the network.
- Preserve independent operation of third-party tools: opt-in client integration, no rewriting their configs, no impersonation, no transparent interception. Applications not adopting the documented API keep their own transport. If RF is unavailable, clients receive a clear error; they may retain their own separately authorized native fallback, not an anonymous bypass.
- Deliver the transport first, then agree on the external API, credential lifecycle and capability registry before enabling third-party access. Acceptance: two independent test clients registered without hard-coded names, grant/revoke isolation, denied unauthorized scopes, old/new firmware test, no shared token disclosure, no unintended mutation retry. Public versioned contract and RU/EN examples.
