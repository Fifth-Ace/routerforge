# RouterForge — Центр приложений

Центр приложений объединяет RouterForge, Integrations, Entware, Installed и Updates.

Имена `marketplace/` и `/api/catalog*` сохраняются как compatibility surface.

## Sources of truth
Installed state → local `opkg`.
Available RouterForge state → target-specific channel release-index с exact version/asset/URL/SHA256/min-core/dependencies/conflicts.

## Lifecycle
Non-Core actions: preflight, global package-manager lock, bounded output, timeout/cancel, SSE, post-refresh, post-verify, bounded history. Core self-update restart-aware и идёт последним в batch.


## Registry / Manifest Platform
Bundled manifests are the integration source of truth. Local/private sources use namespaced
identity, read-only preview and an explicit add step bound to the exact preview SHA-256.
Detection remains passive; trust does not silently grant arbitrary lifecycle authority.

## Jobs + History
App Center keeps bounded backend history with persisted details/technical logs. Active
conflicts can be adopted by the UI instead of starting duplicate package-manager work.
## Registry trust
`OFFICIAL`, `VERIFIED`, `UNVERIFIED`, `CHANGED`, `BLOCKED`, `DEPRECATED`.
Manifest не является arbitrary shell script.

## Generic Runtime Web UI Discovery
Pipeline: `LISTEN → PID/process → package → bounded local HTTP/HTTPS probe`.

Нет blind LAN scan. Platform/infrastructure servers фильтруются; known integrations дедуплицируются; redirect/XFO/CSP/SSRF checks fail closed.

## Refresh
`GET /api/catalog` — cached read.
`POST /api/catalog/refresh` — same-origin, singleflight, rate-limited force refresh.

## Channels
Stable Registry → `main`, release → `routerforge-stable`.
Beta Registry → `dev`, release → `routerforge-beta`.

Dev Registry → `dev`, release → `routerforge-dev` (ARM64). GitHub — основной источник; Forgejo используется как резервный источник при недоступности основного.

## Dev: пакетная доставка

- `routerforge-dev-index.json` — совместимый индекс 11 пакетов; `routerforge-dev-full-index.json` — полный индекс 12 пакетов для актуального Core.
- `rf-app-worker` скачивает выбранные IPK (до трёх параллельно), проверяет SHA256 и последовательно вызывает OPKG. Core — последний.
- Факт установки подтверждается версией и состоянием `installed`, а не только наличием процесса. r1510 добавляет нативную проверку DNS API без внешнего curl.
- При ошибке показывается проблемный пакет и сохраняется журнал. Новый подтверждённый запуск архивирует предыдущую транзакцию; уже установленные версии не требуют повторной установки. Состояние `unpacked` требует диагностики: автоматическое восстановление пока не реализовано.

См. [диагностику](TROUBLESHOOTING.md) и [установку](INSTALLATION.md).
