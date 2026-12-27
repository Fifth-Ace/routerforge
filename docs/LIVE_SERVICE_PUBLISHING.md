# Live Service DEV publishing

The signing key is kept in GitHub Actions, never in a checkout or on a developer workstation.

Create the repository secret `LIVE_SERVICE_PRIVATE_KEY_B64` from the existing
Ed25519 private-key file with `base64 -w0 live-service.ed25519`. The public key
in `components/core/embedded/live-service-public-key.txt` must match it. Run the
`Publish Live Service feed` workflow on `dev` after the source entry has passed
local validation. The workflow signs `live-service/source.json`, runs the
published-feed test, and pushes only `live-service/feed.json`.

If the private key is lost, do not create a replacement for existing devices.
First ship a normal DEV Core update containing the replacement public key, then
replace the secret and publish a new feed. Devices that still trust the old key
continue to reject the new feed as designed.
