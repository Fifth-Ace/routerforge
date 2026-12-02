# W4.5B — Server Module SSH host-key trust

This stage adds explicit host-key trust, not SSH login, remote commands, terminal sessions, SFTP or SSH monitoring. The isolated Server Manager Go module pins Go 1.26.11 and `golang.org/x/crypto` v0.59.0 for the SSH handshake. The root module and DNS Lite dependency baselines remain unchanged. A new SSH connection is a catalogue `ssh` / `ssh-linux` / `terminal` profile with one `ssh` endpoint and no automatic check policy. The future `sftp` / `files` binding can use the same backend callback; no SFTP operations are enabled in this stage.

## Use

In Server Manager, open a server, Connections, Add connection, SSH. Set the actual hostname/IP and TCP port (default 22). Save the catalogue using its existing preview/confirmation flow. Open SSH host trust. Browser trust actions require the existing authenticated root session and same-origin HTTPS. Plain HTTP deliberately cannot establish or modify trust through the browser.

On the router's existing root shell, the equivalent commands are (replace `CONNECTION-ID` and fingerprint with the values for your own server):

```sh
/opt/bin/routerforge-server-manager --ssh-host-trust CONNECTION-ID --ssh-host-action probe
/opt/bin/routerforge-server-manager --ssh-host-trust CONNECTION-ID --ssh-host-action status
/opt/bin/routerforge-server-manager --ssh-host-trust CONNECTION-ID --ssh-host-action trust --ssh-host-fingerprint 'SHA256:...'
/opt/bin/routerforge-server-manager --ssh-host-trust CONNECTION-ID --ssh-host-action forget --ssh-host-fingerprint 'SHA256:...'
```

Before trusting a key, obtain the host-key fingerprint through an independent already trusted administrative channel, for example the VPS provider console using `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub -E sha256` for an Ed25519 host key. Check the algorithm as well as the entire fingerprint. If the key changes, do not accept it merely because the same network endpoint presents it. Investigate the change, explicitly forget the old exact fingerprint, then independently verify and trust the new fingerprint. A status of `trusted` means a record exists, not that a fresh handshake has succeeded. `match` means the current explicit probe matched the stored key. `binding-changed` or `changed` never implicitly replace trust.

## Contract and security

The sole new Core proxy route is `POST /api/modules/server-manager/ssh-host-trust` (local Unix route `/v1/ssh-host-trust`), without a query, with a 4096-byte body and the existing module authorization header injected by Core. Allowed actions: `status`, `probe`, `trust`, `forget`. Each requires exact connection ID, catalogue ETag and confirmation ID; trust and forget additionally require an exact SHA256 fingerprint. The request cannot carry a network target or SSH credentials. Status and forget perform no network access; probe/trust require an enabled device and connection. The existing SSRF-aware resolver pins one eligible address; no redirect, proxy, fallback endpoint, shell, password or private key is used. Network work is serialized and bounded at five seconds. The handshake returns an error from the host-key callback deliberately, before user authentication, and closes the socket. Only raw Ed25519 host keys are supported in this stage. No RSA, DSA, ECDSA, host certificates or `InsecureIgnoreHostKey`. The network handshake runs in a short-lived isolated process with an outer five-second deadline, so parsing or cryptographic stalls do not hold the daemon indefinitely. The isolated module has a dedicated Linux test, race, vet and architecture-specific govulncheck gate. This narrow probe is not a general-purpose hardened SSH client. Authentication and additional algorithms require separate authorization and security review. The package includes the upstream x/crypto and x/sys licenses.

Trust stores exact key bytes and connection/device/endpoint/host/port binding in `/opt/etc/routerforge-server-manager-ssh-trust`, mode 0700, records mode 0600, owner equal to daemon user. This is separate from RFS credential vault and portable catalogue. The existing no-follow owner-only file helpers enforce regular single-link files and atomic replacement. Missing keys mean untrusted, invalid storage fails closed, and a changed binding cannot reuse a stored key. Explicit removal requires the saved fingerprint; local root CLI can revoke a record after its catalogue connection is deleted. This does not claim resistance to a compromised router root account. Host key changes do not affect RFS tokens or monitoring.

Future session clients must use the provided `trustedHostKeyCallback` with the current authorized binding and pinned address, and must enforce independent session authorization/lifetime and logout policy. No actual terminal or SFTP session can be created by this release.

## Acceptance

Go tests exercise a real isolated SSH handshake that aborts before user authentication, trust and revoke transitions, substitution between probe and confirmation, exact binding, persistence, invalid permissions and symlinks, request authorization and catalogue revisions. The Core proxy guard covers the new exact path without enabling other Server Manager mutations. The compiled browser fixture exercises creation of a terminal profile, lack of automatic polling, and HTTP CLI fallback in RU/EN. A live hardware check still must confirm authenticated HTTPS trust management or local CLI use on a user-controlled server and verify RFS metrics remain functional. The deferred DNS startup/Gate/storage telemetry is checked at the next Dev update without concurrent AWG Manager updates; DNS code is unchanged in this stage.
