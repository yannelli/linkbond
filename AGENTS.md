# LinkBond

Run `sh check.sh` before sharing a release. See [CONTRIBUTING.md](CONTRIBUTING.md) for platform tests and [docs/operations.md](docs/operations.md) for pairing, policy ownership and manual upgrades.

- Keep Go dependencies in the standard library. The router loads `view.js` directly in the GL.iNet Vue 2 runtime.
- Preserve existing `linkbond/3` peers, UCI settings and private identities on upgrades. Keep private keys and live addresses out of examples and artifacts.
- `linkbond/4` carries link priorities in client probes. Check both traffic directions, including redundant copies and repairs. Use [link priorities](docs/operations.md#link-priorities) for storage and fallback behavior.
- For transport changes, compare CPU seconds per delivered GB, throughput, loaded latency and recovery against the previous build. See [the build profile](CONTRIBUTING.md#go-build-profile). Check shared frame lifetimes with the race detector.
- For [router VPN routing](docs/operations.md#router-vpn-clients), check each client separately and together, both outage settings, private destinations, WAN pins and recovery. Preserve native VPN settings and rules.
- Test network changes in disposable Linux environments. Verify cleanup of owned rules, routes and nftables state. Get approval before deploying on a live router or server.
- Use `type(scope): subject` for commits. Keep builds and checks local. Do not add GitHub Actions workflows or change repository visibility without a request.
