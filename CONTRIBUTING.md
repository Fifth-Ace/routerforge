# Contributing to RouterForge

Contributions, bug reports and improvement ideas are welcome through [GitHub Issues](https://github.com/Fifth-Ace/routerforge/issues) and pull requests.

## Branches

- `main` — Stable source.
- `dev` — active development.
- Changes ordinarily target `dev`.

Releases are built from verified commits; Stable must use an already validated exact commit. Do not publish a release as part of an unrelated code or documentation change.

## Build and test

```sh
gofmt -w .
go test ./...
go vet ./...
sh scripts/build-frontend.sh
sh scripts/build-dns-frontend.sh
sh scripts/build-admin-frontend.sh
sh scripts/build-monitoring-frontend.sh
python3 scripts/verify-docs-current.py
python3 scripts/verify-public-tree.py
```

Backend build and security checks: Go 1.27.5. Frontend build: the Node.js version pinned by CI.

## Layout

- `components/` — Core and shared product components.
- `modules/` — optional modules.
- `internal/` — shared internal packages.
- `marketplace/` — application registry, schemas and metadata.
- `release/` — channel manifests.
- `scripts/` — build and release tools.
- `docs/` — public documentation.

## Safety and documentation

Preserve explicit authorization and confirmation for sensitive operations. Avoid automatic changes to system firewall, unbounded shell execution, blind LAN scanning and high-frequency writes on router storage.

Document user-visible changes in public documentation. Update release notes only for the corresponding release. Retain all required license and attribution notices.

Frontend contributions involving time series follow the [shared chart standard](docs/CHARTS.md). Preserve source timestamps and missing observations; cover pure geometry and browser rendering in RU/EN. CI validates the source and build contracts; physical-device compatibility requires device testing.

Keep public documentation focused on shipped behavior, supported interfaces and reproducible build/test instructions. Keep private planning, personal environments and execution records outside the repository.

## Backup integration tests

The browser acceptance test uses local API fixtures and the real Svelte frontend. With Admin frontend dependencies, Python Playwright and Chromium installed, run `python3 tests/backup_center_browser_acceptance.py --repo . --evidence /path/outside/repository`.

The native SMB acceptance script requires a disposable Linux environment, Samba (`smbd`, `smbpasswd`), a local test account named `nobody`, and permissions to create its isolated Samba configuration and share. Build the Admin test binary with `go test -c -o /tmp/routerforge-admin.test ./components/control`; run `python3 tests/backup_native_samba_acceptance.py /tmp/routerforge-admin.test SMB2_02` or `SMB3_11 --require-encryption`. The fixture uses loopback ports and temporary storage. Do not run these fixtures on a router or against a production NAS.
