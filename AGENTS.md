# LinkBond

Run `sh check.sh` before sharing a release. See [CONTRIBUTING.md](CONTRIBUTING.md) for platform tests and [docs/operations.md](docs/operations.md) for pairing, policy ownership and manual upgrades.

- Keep Go dependencies in the standard library. The router loads `view.js` directly in the GL.iNet Vue 2 runtime.
- For dashboard changes, check the [settings tabs and chart](docs/operations.md#how-to-read-the-dashboard) with touch and keyboard. Verify that edits survive polling and tab changes.
- Preserve existing `linkbond/3` peers, UCI settings and private identities on upgrades. Keep private keys and live addresses out of examples and artifacts.
- `linkbond/4` carries link priorities in client probes. Check both traffic directions, including redundant copies and repairs. Use [link priorities](docs/operations.md#link-priorities) for storage and fallback behavior.
- Check [speed measurements](docs/operations.md#speed-test) with a local HTTPS responder and two isolated WANs. Verify four simultaneous TCP connections per direction, source addresses, aggregate throughput at 2.5 Gbps, time and payload limits, and unchanged routing. Keep unit tests offline.
- For [Auto SOCKS](docs/operations.md#auto-socks), verify automatic and required WAN selection. Check the tunnel, ISP lookup and speed test through a SOCKS5 proxy. Confirm no direct retries after refusal and preserve the plugin’s LAN and DNS scope.
- Keep [ISP lookups](docs/operations.md#isp-names) off the packet path. Verify two different WANs, a failed lookup and a replaced uplink without contacting public services in unit tests.
- For transport changes, compare CPU seconds per delivered GB, throughput, loaded latency and recovery against the previous build. See [the build profile](CONTRIBUTING.md#go-build-profile). Check shared frame lifetimes with the race detector. Repeat the [150/50 Mbps checks](PERFORMANCE.md#uneven-links-in-112) at both delay settings and verify a busy copy queue still accepts the only remaining copy.
- For [router VPN routing](docs/operations.md#router-vpn-clients), check each client separately and together, both outage settings, private destinations, WAN pins and recovery. Preserve native VPN settings and rules.
- Test network changes in disposable Linux environments. Verify cleanup of owned rules, routes and nftables state. Get approval before deploying on a live router or server.
- Use `type(scope): subject` for commits. Keep builds and checks local. Do not add GitHub Actions workflows or change repository visibility without a request.
