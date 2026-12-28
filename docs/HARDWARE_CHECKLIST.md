# RouterForge / RFS hardware acceptance checklist

Run only on an isolated test device/server with a rollback path. Record model, firmware, architecture, RouterForge/RFS versions, SHA and timestamp for each result.

## RouterForge / Keenetic

- [ ] Confirm backup of RouterForge settings and Keenetic configuration; verify rollback access.
- [ ] Start Core and required modules; confirm port `2233`, authentication and clean service logs.
- [ ] Check LAN/WAN interfaces, IPv4 and IPv6 addresses, default route and DNS resolution.
- [ ] Run Network Doctor for DNS, TCP, TLS and HTTPS targets over the normal WAN path.
- [ ] Repeat the same targets over each VPN route; confirm the observed egress interface and no route leak.
- [ ] Discover local devices and Keenetic/Netcraze Mesh; compare topology and AP state with the native UI/RCI.
- [ ] For an independent remote router, probe native RCI; for a Core router, verify Native Gateway grants and actual command result.
- [ ] Verify unsupported Mesh operations remain explicitly unsupported and do not alter the local registry.
- [ ] Check DNS Router enabled/disabled states, UDP/TCP, upstream/fallback, cache and domain policy behavior.
- [ ] Rebuild or update firewall externally and restart DNS services; confirm only RouterForge-owned objects recover.
- [ ] Reboot and repeat the minimum smoke checks; inspect RAM, descriptors, listener ports and logs.
- [ ] Restore an RFF containing BusyBox absolute `/opt/...` links onto a different Entware version; verify `/opt/bin/sh`, `opkg`, applets, hardlinks and executable modes before starting applications.
- [ ] Confirm an optional third-party service failure is reported explicitly without rolling back an otherwise working Entware/Core restore; a missing shell or base runtime remains a blocking failure.

## RouterForge Server

- [ ] Confirm HTTPS endpoint and reverse proxy on a clean Ubuntu test host; preserve existing listeners on ports 80/443.
- [ ] Verify RFS authentication, Vault credential binding and least-privilege permissions.
- [ ] Check monitoring metrics, SSH host-key trust, terminal/SFTP and Network Doctor observer connectivity.
- [ ] Run a bounded backup creation and restore test, including NAS access where available.
- [ ] Run migration inventory, dependency simulation, interruption/reconnect and resume checks without duplicate operations.
- [ ] Verify atomic update, rollback on failure and removal while preserving user data.
- [ ] Capture full error/warning text and final task state after an RPC interruption.

## Release gate

- [ ] All targeted checks PASS on the recorded hardware.
- [ ] No user firewall, VPN, DNS, route or credential settings were overwritten.
- [ ] CI for the exact DEV SHA is PASS and the published feed/tag digest matches it.
- [ ] Manual acceptance evidence is stored outside the repository before promotion.
