# App Center — channel transitions

Keep independent package versions and the existing rolling Dev train. A later
Dev build can have a lower OPKG version than Beta or Stable. Selecting a channel
and confirming the update explicitly chooses that channel's official assets.

The packaged Dev/Beta worker can use a supported Dev/Beta release index for its
own architecture. Dev remains ARM64; Beta remains ARM64, MIPS and MIPSEL. The
server's capability determines whether the frontend uses the worker. Stable
keeps the existing legacy official-package execution path. A new numerical
downgrade is allowed only across known release version families, never an
ordinary same-family downgrade. A worker plan freezes the exact installed
version for every forced downgrade and uses the single `--force-downgrade`
option only where required. No forced dependency handling, reinstall, removal,
or automatic rollback. Normal version and staged SHA256 verification and Core
last ordering remain unchanged. Packages absent from the destination catalogue
are not silently removed. Older versions can lack newer features and config
compatibility is not guaranteed by the version decision alone.

The progress panel displays only the newly requested transaction, while
previous records remain in operation history. A rejected launch cannot show
old green completion rows. The worker's Beta and Dev profiling intent capture
uses the same admitted version decision. Upgrading Profiling is not removal.

Existing published Beta 1 and Stable 1.0.0 packages cannot receive fixes by
editing their release assets. Their old Core must receive a supported update
containing the fix before the new behaviour is available. Release version
matrices and publication approval remain independent of this Dev change.

For the installed Beta 1 UI mismatch, use the one-time Core upgrade described
in [Installation](INSTALLATION.md#переход-с-beta-1-на-beta-2--beta-3).
The remote official integration `routerforge-beta-update-repair` exposes a
user-confirmed recovery action to the installed Beta 1 interface. It runs the
SHA-pinned `routerforge-beta-upgrade.sh` script through the existing official
script lifecycle, selecting the current rolling Beta bootstrap and upgrading
only Core in place. The script redirects bootstrap output to a persistent log
so a Core restart does not interrupt the installer output. Later Core builds
hide the temporary catalogue entry. SSH remains a fallback: explicit arguments
2 or 3 select the corresponding immutable bootstrap. This is
an explicit recovery exception to Core-last ordering: the fixed Core and its
worker must be present before the remaining installed modules can be updated
through App Center. Normal worker transactions retain Core-last ordering.
Beta 2 and later already support the capability-driven update route.
