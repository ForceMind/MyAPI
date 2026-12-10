# Isolated migration rehearsal

Approved scope: build the two already accepted images in Actions, load them on `VM-0-2-opencloudos`, exercise migration with synthetic accounts in a fresh loopback-only stack, and stop only the rehearsal services. Preserve the existing servers, tunnel routes, real channel data, signer keys, and storage.

- MyAPI Full: `de1d7169dd84edb7465c6ef82eb0c985ab81aa27`.
- sub2api upstream: `aa5d53fe81509314f371d53e3b3aa6495ac88b00`.
- Download and import patch: evaluation `375e4dfec5579e2ed8538d8b65cc430a7c3e4a0d`, SHA-256 `a8bb96f5ef1f9e06c265a474119d6ae338507d0c078422d349c98f4efb6248ae`.
- The Actions image bundles contain no runtime configuration or credentials. They retain the image ID, source and patch identity, platform, and archive digest. The build has no registry push.

Server preflight covers architecture, disk and memory headroom, available loopback ports, and the old stack's health. After matching the server to the artifacts, use a new project, directory, volumes, and internal network.

## Image artifacts

Both Linux amd64 image builds passed. [Image build](https://github.com/ForceMind/MyAPI/actions/runs/48536865899) · [Fixed version regression](https://github.com/ForceMind/MyAPI/actions/runs/48536865780)

| Application | Artifact ID | Image tag | Image ID | Archive SHA-256 |
| --- | --- | --- | --- | --- |
| MyAPI | 16402135553 | `migration-rehearsal/myapi:de1d7169dd84` | `sha256:f3761a02b846bbdf1d96244689945ffd3e2198fbf0a1c2d9cf6e5b377244c4b5` | `bce24847eba638a41a8528f984dcf12ba68ba1d768738616fd3f75ae1b55222c` |
| sub2api | 16403285157 | `migration-rehearsal/sub2api:375e4dfec557` | `sha256:098e2380afbc025409408a7e47f902257540ee8a12242d873701d6c3cabf3853` | `b761ea391c93e44a734234b7f7909e8f09d474ec9942cc5ebc2c437c324642dd` |

Server preflight confirmed x86_64, Docker Engine 29.3.1 and Compose 2.32.1, available loopback ports 13081/18081, and the existing sub2api health endpoint returning 200. The root filesystem had 2.7 GiB free.

## Live rehearsal checkpoint

The target server verified both image archives, IDs and the amd64 architecture. The new project in `/opt/codex-migration-rehearsal` passed both loopback health checks on 13081 and 18081. Its four containers have no IPv4 default route and IPv6 is disabled on the rehearsal network. Loopback-only local forwarding is used because the internal Docker network did not publish ports on this host. The old MyAPI and sub2api continued returning HTTP 200; the root disk had 2.2 GiB free after startup.

The temporary MyAPI produced a scoped proof through its real TOTP endpoint. The official preview found synthetic channels 1 and 2 eligible with zero migration batches and zero paused channels.

The new sub2api administrator acknowledged the prerequisite compliance notice on the dedicated instance. The supported administrative API confirmed it before any migration write.

## Server acceptance

On December 10, 2026, the first rehearsal stopped before export. Its one-hour synthetic credentials entered MyAPI's startup refresh window, and MyAPI blocked export when the refresh outcomes were unresolved. The runner preserved the failed SQLite database and started the rehearsal source with a fresh SQLite database and 48-hour synthetic credentials. The same fixed images were used.

Successful batch: `7ea0e388-a5d6-4c12-a2ac-93a070c15e91`.

| Check | Observed result |
| --- | --- |
| Export and takeover | MyAPI paused synthetic channels 1 and 2 and exported the encrypted package. Sub2API took over channel 1 as target account 1 and permanently sealed channel 2 against takeover for this package. |
| Signed receipt and recovery | MyAPI verified the original Ed25519 signed receipt and restored only channel 2. Channel 1 stayed paused and unselected channel 3 stayed enabled. |
| Retry | Repeating the same package left one target account with the same ID and returned the same signed receipt bytes. |
| Fake OAuth | A loopback endpoint inside the isolated target received exactly one refresh request. The same target account's stored access token and expiry changed to the synthetic values. |
| Shutdown | All four rehearsal containers and both temporary forwarders stopped. Ports 13081 and 18081 were released. The four existing containers stayed healthy, and both existing application health endpoints returned HTTP 200. |

Server evidence is under `/opt/codex-migration-rehearsal/evidence/`. `accepted.json`, `target-replay.json`, `fake-oauth-refresh.json`, `failed-first-batch.json`, and `shutdown.log` record the corresponding checks. Rehearsal data and evidence remain on the server. No original service, tunnel, real channel, volume, or credential was changed or reused. No real model request was sent. This execution verified the HTTP and service paths; a browser session was outside its scope.
