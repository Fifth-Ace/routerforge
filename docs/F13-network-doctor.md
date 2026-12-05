# F13 — Distributed Network Doctor

Network Tools links to the existing Server Manager page's distributed diagnostics view. The local router and up to three explicitly selected, trusted Linux SSH connections act as observers. RFS servers can participate using their existing SSH connection; no new RFS listener, public relay, packages, ports or RFS release are required. Python 3 is required on a remote Linux observer. Additional RouterForge routers without that Python/SSH capability are not supported by this transport.

## Usage

Open Network Tools → Distributed diagnostics, or Server Manager → Network Doctor. Save a catalogue of up to 16 checks, one per line, optionally `Group | URI`:

```
Web | https://example.org/health
DNS | dns://example.org
TCP | tcp://example.org:443
TLS | tls://example.org:443
ICMP | icmp://example.org
```

Only own or explicitly authorized targets. DNS checks require hostnames; other protocols also support IP addresses. HTTP(S) uses HEAD, includes the selected path, verifies TLS and does not follow redirects or send credentials. No query or fragment. TCP requires a port. A DNS answer is not proof of TCP/TLS/HTTP reachability. Addresses excluded by the existing Server Manager resolver remain excluded for connection probes. A failed observer (SSH, host trust, missing Python or credential) is not a failed target. DNS differences are informational, not evidence of blocking.

Select locations from the existing trusted SSH catalogue, name them, and press Run. Optional automatic checks use the existing Server Manager monitoring tick (300–86400 seconds, default 3600 after explicit activation); the main polling switch pauses automatic scheduling. One round at a time, no new scheduler. A round does not overlap its next scheduled run. The matrix shows actual probe duration, timestamps, HTTP status, and bounded DNS answers. The UI highlights differences in the same round and distinguishes stale observations. No push notifications are sent; integration with the event/notification centre belongs with F14. History is an in-memory ring of 20 observations per target/observer; it is not long-term persistent history. Target configuration is persisted; history is invalidated on target/observer changes and remote catalogue binding changes.

## Implementation

`POST /api/modules/server-manager/network-doctor` uses the existing protected Server Manager access boundary. JSON actions: `view`, `save` (current revision + configuration), `run`, `stop`. Only saved targets are executed. `view` returns config, normalized targets, round/progress, bounded cells/history and the existing polling state. Result fields include observerId, locationLabel, targetId, protocol, roundId, startedAt, finishedAt, latencyMs (absent on observer failure), status, errorCode, optional HTTP status and DNS answers. Local DNS/TCP/TLS use the shared platform probe functions; HTTP and ICMP reuse Server Manager's existing probe transport. Remote probes use one short-lived isolated SSH worker per observer per round, the existing credential vault and exact pinned host key, a fixed embedded Python program, and normalized JSON on stdin. No arbitrary user-supplied shell command. No telemetry changes beyond the already accepted Analytics view replacement included in this development commit.
