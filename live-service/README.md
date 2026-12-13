# RouterForge Live Service

The Core checks a signed public feed at startup, every five minutes in the background and at most every 30 seconds when the web console is open. No device ID or telemetry is transmitted. The request uses HTTPS and conditional ETags. The header bell displays matching notices and hotfixes, with manual installation by default. Local settings, the last verified feed, applied fixes and history are persisted under `/opt/etc/routerforge/live-service.json`.

## Publishing

Use Go's standalone publisher from the repository root. The private key must be outside the repository; keep a secure backup. Never commit or distribute it. The public verification key is embedded in Core. Initial provisioning:

```sh
go run scripts/live-service-publisher.go init -key /path/outside/repo/live-service.ed25519
```

Edit `live-service/source.json` and publish a new signed feed:

```sh
go run scripts/live-service-publisher.go publish -key /path/outside/repo/live-service.ed25519
go test ./internal/liveservice -run TestPublishedFeed
```

Commit the source and feed to `dev` using the existing CI-only delivery policy. Core reads the same feed for all release channels, filtering locally by installed channel, architecture and exact module version. Keep entries that remain active; removing an entry is a signed withdrawal. A changed hotfix uses a new ID. The publisher increments the revision and sets a 90-day validity interval. Renew before expiration if needed. A stale or unreachable feed cannot introduce new fixes; already applied fixes continue to work offline. To revoke a fix, publish a feed without its entry. Never rewrite a signed revision.

Notice example (source file contains an `entries` array):

```json
{
  "id": "RF-INC-001",
  "type": "WARNING",
  "title": {"ru":"Известная проблема", "en":"Known issue"},
  "message": {"ru":"Описание и решение.", "en":"Description and resolution."},
  "target": {"channels":["beta"],"architectures":["mipsel-3.4"],"module":"core","versions":["1.1.0~beta.3"]}
}
```

Types: INFO, NOTICE, WARNING, CRITICAL, HOTFIX, RESOLVED. Missing notice filters mean all compatible devices; exact versions are required for fixes. Use plain text in RU/EN, not remote HTML.

HOTFIX entries additionally include `assets`, each with `path`, `original_sha256` (lowercase hexadecimal of the exact unmodified resource) and `content` (base64 of the complete replacement JS/CSS file). Core paths start with `_app/immutable/`; module paths start with `/v1/ui/assets/`. A hotfix must specify module, installed versions, channels and architectures. The replacement must preserve its import/dependency paths and must be built and tested against the exact release assets. Limits: 256 KiB per replacement, eight assets per fix, 1 MiB for the complete signed feed. Larger changes use a normal release.

Only existing JS/CSS assets are patched when served, without modifying installed IPKs, executable files, configuration, or OPKG. A fix is applied only after the base assets match their hashes, and the same check is repeated against original response bytes before serving a replacement. No arbitrary commands, shell, native binaries or HTML injection. The frontend displays installed hotfix IDs and history separately from package versions. The user must reload the console after apply or rollback; on the first update from a pre-Live-Service build, use a hard reload to clear older immutable browser assets. UI edits already open in a browser are not silently discarded. After a module version changes, incompatible fixes cease to be served. Automatic mode is opt-in; explicit rollback suppresses automatic reapplication of that fix.

Keep the original asset files or exact build artifacts used to prepare a hotfix. Releasing a fixed module remains the way to integrate the correction permanently. A new Core is required for devices that predate Live Service; the Beta 1 App Center repair remains the migration mechanism.

On Windows the delivery runner provisions the key in the current user's local application data directory (`RouterForge/Signing/live-service.ed25519`). After editing the source, run `powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/Publish-LiveService.ps1` from the dev checkout. It signs and validates the feed, commits only the two feed files, pushes dev and watches its CI. No package rebuild is requested. Keep a backup of the private key in a secure location. The public GitHub raw cache may delay propagation beyond the polling interval.

History distinguishes `applied`, `rolled_back`, `integrated`, `withdrawn`, `superseded`, and `incompatible`. A version mismatch alone does not prove that a fix was incorporated. For Core fixes incorporated into the native build, record the exact original signed `Entry.Identity()` in `internal/liveservice/service.go` (`NativeCoreFixes`) alongside the native implementation. The current Core exposes that list as `integrated_core_fixes`; this is not a statement about optional module binaries. Existing `retired` history is preserved without guessing its original cause; known integrations are shown separately as current-build information. No signed feed schema or signing key changes are needed.
