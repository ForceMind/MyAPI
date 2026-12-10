# Isolated migration rehearsal

Approved scope: build the two already accepted images in Actions, load them on `VM-0-2-opencloudos`, exercise migration with synthetic accounts in a fresh loopback-only stack, and stop only the rehearsal services. Preserve the existing servers, tunnel routes, real channel data, signer keys, and storage.

- MyAPI Full: `de1d7169dd84edb7465c6ef82eb0c985ab81aa27`.
- sub2api upstream: `aa5d53fe81509314f371d53e3b3aa6495ac88b00`.
- Download and import patch: evaluation `375e4dfec5579e2ed8538d8b65cc430a7c3e4a0d`, SHA-256 `a8bb96f5ef1f9e06c265a474119d6ae338507d0c078422d349c98f4efb6248ae`.
- The Actions image bundles contain no runtime configuration or credentials. They retain the image ID, source and patch identity, platform, and archive digest. The build has no registry push.

Progress: the images are being built. Server preflight covers architecture, disk and memory headroom, available loopback ports, and the old stack's health. After matching the server to the artifacts, use a new project, directory, volumes, and internal network. Confirm source export after pause, target takeover and sealing, signed receipt verification restoring only the sealed source channel, and the original services' unchanged health after the rehearsal stops.
