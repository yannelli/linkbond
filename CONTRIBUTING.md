# Contributing to LinkBond

Run `sh check.sh` on Linux or macOS with Go 1.24 or newer, Python 3.10+, Node.js 20+ and Lua 5.1+ with `luac`. Use a host supported by the Go race detector. Go uses the standard library. The GL.iNet admin panel provides Vue 2, UCI and the authenticated RPC environment.

The script checks formatting, vets the host and Linux builds, runs race tests, runs shell, JavaScript and Lua fixtures and builds the download. The Linux-only tests run on Linux. To run them from a Mac, cross-compile with `GOOS=linux GOARCH=arm64 go test -c -o /tmp/linkbond.test .`, transfer that binary to a disposable ARM64 Linux VM and run it there with `-test.timeout 45s`. The routing tests use mocks. Use `python3 build.py` for a build alone. Verify only the current output directory with `(cd dist/linkbond-1.4.0 && shasum -a 256 -c SHA256SUMS)`.

## Source layout

| Files | Purpose |
| --- | --- |
| `setup.sh`, `setup_linux.go`, `menu_linux.go` | Archive entry point, Linux setup, terminal and management menu |
| `pair.go`, `enroll.go`, `identity.go`, `servers.go` | Invitation, TLS identity and profiles |
| `view.js`, `rpc.lua`, `router_pair_linux.go` | Router dashboard and authenticated setup |
| `main_linux.go`, `router_linux.go`, `tun_linux.go` | Service lifecycle, shared client loop and TUN |
| `host_linux.go`, `pins_linux.go`, `routes.sh`, `server-network.sh` | Linux client policy, WAN pins, router policy and Linux server networking |
| `bond.go`, `scheduler.go`, `repair.go`, `reorder.go`, `quality.go` | Transport, recovery and automatic mode decisions |
| `build.py`, `linkbond*.service`, `linkbond.init`, `linkbond.config` | Linux artifacts, router package, services and defaults |

## Release checks

1. Start with two disposable Linux machines. Pair from the archive. Check that the peer files match the other machine’s public certificates. Reject wrong codes, an unknown recovery identity and accidental role changes. Repeat setup and verify keys stay the same.
2. Check public HTTPS through `tunbond`, private routes and direct SSH. Exercise two uplinks, a link outage and recovery. Block forwarding in a test namespace and verify failed setup restores the previous routes. Stop both services and check the original policy, firewall tables and forwarding state.
3. On a test Slate 7, install through SSH with a separate management connection. Check the wizard, DHCP device list, manual address, mode change, second server and connection test. Compare configuration and pairing files before and after an upgrade. Inspect the responsive dashboard and keyboard controls.
4. Publish only the artifacts named in the release checksum file, plus `SHA256SUMS`. Never include private configuration, real network screenshots, keys or live codes.

## Verification scope for 1.4

Debian 13 ARM64 VMs exercised the server and Linux client, systemd startup, the SSH installer, the terminal menu, internet access, upgrades, cleanup and interrupted pairing. The Linux Go tests also passed under QEMU 10.0.13 for x86-64 and ARMv7. Both release binaries reported the expected version under emulation.

A Linux network namespace with two virtual links exercised both MPTCP connections, a verified download, link removal and recovery. With simulated `opkg`, UCI and init commands, the router installer and packaged binary rejected an unsupported architecture, refused an upgrade while enabled and paired a second server without replacing the original profile.

Browser checks used Vue 2.7.16, simulated dashboard components and sample RPC data at 320, 390, 820 and 1366 px. The Lua tests use mock services. We still need to test the new package on a physical Slate 7 and the Linux binaries on native x86-64 and ARMv7 hardware. See [the 1.3 report](PERFORMANCE.md) for the earlier Slate 7 tests.
