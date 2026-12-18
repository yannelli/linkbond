# Contributing to LinkBond

Run `sh check.sh` on Linux or macOS with Go 1.24 or newer, Python 3.10+, Node.js 20+ and Lua 5.1+ with `luac`. Use a host supported by the Go race detector. Go uses the standard library. The GL.iNet admin panel provides Vue 2, UCI and the authenticated RPC environment.

The script checks formatting, vets the host and Linux builds, runs race tests, runs shell, JavaScript and Lua fixtures and builds the download. The Linux-only tests run on Linux. To run them from a Mac, cross-compile with `GOOS=linux GOARCH=arm64 go test -c -o /tmp/linkbond.test .`, transfer that binary to a disposable ARM64 Linux VM and run it there with `-test.timeout 45s`. The routing tests use mocks. Use `python3 build.py` for a build alone. Verify only the current output directory with `(cd dist/linkbond-1.5.0 && shasum -a 256 -c SHA256SUMS)`.

## Source layout

| Files | Purpose |
| --- | --- |
| `setup.sh`, `setup_linux.go`, `menu_linux.go` | Archive entry point, Linux setup, terminal and management menu |
| `pair.go`, `enroll.go`, `identity.go`, `servers.go` | Invitation, TLS identity and profiles |
| `view.js`, `rpc.lua`, `router_pair_linux.go` | Router dashboard and authenticated setup |
| `main_linux.go`, `router_linux.go`, `priorities_linux.go`, `tun_linux.go` | Service lifecycle, shared client loop, priority settings and TUN |
| `host_linux.go`, `pins_linux.go`, `routes.sh`, `server-network.sh` | Linux client policy, WAN pins, router policy and Linux server networking |
| `bond.go`, `scheduler.go`, `repair.go`, `reorder.go`, `quality.go` | Transport, recovery and automatic mode decisions |
| `build.py`, `linkbond*.service`, `linkbond.init`, `linkbond.config` | Linux artifacts, router package, services and defaults |

## Release checks

1. Start with two disposable Linux machines. Pair from the archive. Check that the peer files match the other machine’s public certificates. Reject wrong codes, an unknown recovery identity and accidental role changes. Repeat setup and verify keys stay the same.
2. Check public HTTPS through `tunbond`, private routes and direct SSH. Exercise two uplinks, a link outage and recovery. Block forwarding in a test namespace and verify failed setup restores the previous routes. Stop both services and check the original policy, firewall tables and forwarding state.
3. On a test Slate 7, install through SSH with a separate management connection. Check the wizard, DHCP device list, manual address, mode change, second server and connection test. Compare configuration and pairing files before and after an upgrade. Inspect the responsive dashboard and keyboard controls.
4. On two virtual links, check Primary and Backup in both directions. Disconnect the primary link during a download, verify the checksum and restore the link. Check Secondary under load and confirm Never removes the link’s tunnel and routing rule. Test a 1.4 peer in both roles.
5. Publish only the artifacts named in the release checksum file, plus `SHA256SUMS`. Never include private configuration, real network screenshots, keys or live codes.

## Link priority checks for 1.5

A Debian 13 ARM64 VM ran the Linux client and server in separate network namespaces with two 18 Mbps virtual links. Both negotiated MPTCP. A Backup link carried no user data during a 12 MiB download on Primary. We then dropped traffic in both directions on Primary during a second download. The same TCP connection finished on Backup, the SHA-256 digest matched and Backup returned to standby after recovery. With Secondary selected, both links carried the next download. We also checked Redundant mode, Never, route cleanup and compatibility with a 1.4.0 client and server separately.

The dashboard tests used Vue 2.7.16 and simulated router services at 390, 820 and 1366 px.

### Slate 7 upgrade to 1.5.0

We upgraded an x86-64 Linux VPS first and verified that the Slate 7 (GL-BE3600, firmware 4.10.3) still reached the internet through it on LinkBond 1.4.0. We then upgraded the router to 1.5.0. The running binaries matched the release checksums. Both server profiles, pairing files, Balanced mode and main LAN settings matched their backups.

We checked all five priority options on the live dashboard at 390, 820 and 1366 px. **Test connection** passed. Only the second WAN had a physical link. The router and Wi-Fi client both used the VPS exit. The client downloaded the [Python 3.12.0 source archive](https://www.python.org/ftp/python/3.12.0/Python-3.12.0.tar.xz) over the MPTCP tunnel. The VPS tunnel interface counted two transmit drops. The session stayed connected and all 20,575,020 bytes matched the direct Ethernet copy.

## Verification scope for 1.4

Debian 13 ARM64 VMs exercised the server and Linux client, systemd startup, the SSH installer, the terminal menu, internet access, upgrades, cleanup and interrupted pairing. The Linux Go tests also passed under QEMU 10.0.13 for x86-64 and ARMv7. Both release binaries reported the expected version under emulation.

A Linux network namespace with two virtual links exercised both MPTCP connections, a verified download, link removal and recovery. With simulated `opkg`, UCI and init commands, the router installer and packaged binary rejected an unsupported architecture, refused an upgrade while enabled and paired a second server without replacing the original profile.

Browser checks used Vue 2.7.16, simulated dashboard components and sample RPC data at 320, 390, 820 and 1366 px. The Lua tests use mock services. Fresh pairing on physical Slate 7 hardware, the native x86-64 Linux client and native ARMv7 remain untested.

### Slate 7 upgrade and Wi-Fi test

On December 18, 2026, we upgraded an x86-64 Linux VPS and a GL.iNet Slate 7 (GL-BE3600, firmware 4.10.3) from LinkBond 1.3 to 1.4.0. The running executables matched the published checksums. The router reconnected over MPTCP in Balanced mode. Both saved server profiles, pairing files, LAN scope and native router configuration matched their backups.

We inspected the live dashboard at 390, 820 and 1366 px. We checked the saved server list, device options, traffic graph and connection details. **Test connection** passed. The router and a Wi-Fi client both reported the VPS exit address.

The client downloaded the [Python 3.12.0 source archive](https://www.python.org/ftp/python/3.12.0/Python-3.12.0.tar.xz) twice through LinkBond. The VPS tunnel interface counted 17 transmit drops after the first download and 100 after the second. The tunnel stayed connected, and both 20,575,020-byte files matched the direct Ethernet copy.

Only the second WAN had a physical link. This test verifies the upgrade and traffic through the VPS. The [two-link outage measurements](PERFORMANCE.md#outage-and-recovery) used simulated WANs and LinkBond 1.3.
