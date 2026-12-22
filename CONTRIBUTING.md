# Contributing to LinkBond

Run `sh check.sh` on Linux or macOS with Go 1.24 or newer, Python 3.10+, Node.js 20+ and Lua 5.1+ with `luac`. Use a host supported by the Go race detector. Go uses the standard library. The GL.iNet admin panel provides Vue 2, UCI and the authenticated RPC environment.

The script checks formatting, vets the host and Linux builds, runs race tests, runs shell, JavaScript and Lua fixtures and builds the download. The Linux-only tests run on Linux. To run them from a Mac, cross-compile with `GOOS=linux GOARCH=arm64 go test -c -o /tmp/linkbond.test .`, transfer that binary to a disposable ARM64 Linux VM and run it there with `-test.timeout 45s`. The routing tests use mocks. Use `python3 build.py` for a build alone. Verify only the current output directory with `(cd dist/linkbond-1.16.0 && shasum -a 256 -c SHA256SUMS)`.

## Source layout

| Files | Purpose |
| --- | --- |
| `setup.sh`, `setup_linux.go`, `menu_linux.go` | Archive entry point, Linux setup, terminal and management menu |
| `pair.go`, `enroll.go`, `identity.go`, `servers.go` | Invitation, TLS identity and profiles |
| `view.js`, `rpc.lua`, `router_pair_linux.go`, `router_profile_linux.go`, `speed_linux.go` | Router dashboard, authenticated setup and per-interface speed tests |
| `main_linux.go`, `router_linux.go`, `router_watch_linux.go`, `isp_linux.go`, `priorities_linux.go`, `transport_linux.go`, `tun_linux.go` | Service lifecycle, shared client loop, router notifications, ISP names, priority settings and TUN |
| `autosocks_linux.go`, `socks_linux.go` | Router proxy selection and SOCKS5 connections |
| `host_linux.go`, `pins_linux.go`, `vpn_linux.go`, `routes.sh`, `server-network.sh` | Linux client policy, WAN pins, router VPN and LAN routing, Linux server networking |
| `bond.go`, `frame.go`, `scheduler.go`, `repair.go`, `reorder.go`, `quality.go` | Transport, packet buffers, recovery and automatic mode decisions |
| `udp.go`, `udp_linux*.go`, `udp_other.go`, `cc.go` | UDP data path of linkbond/5, its sockets and congestion control |
| `build.py`, `linkbond*.service`, `linkbond.init`, `linkbond.config` | Linux artifacts, router package, services and defaults |

## Go build profile

Go automatically uses `default.pgo` for profile-guided optimization. Check the `-pgo` entry in `go version -m dist/linkbond-1.16.0/linkbond-linux-arm64`. To build a comparison binary, pass `-pgo=off` to `go build` with the same architecture and build flags.

The 1.7 profile combines client and server CPU samples from a Go 1.27.3 build of 1.6 on Debian 13 ARM64. To refresh it, instrument a disposable copy with `runtime/pprof` at startup and stop profiling on clean exit. Build with `-trimpath -pgo=off`. Run both ends with TUN, TLS and MPTCP over two 180 Mbps virtual WANs with 4 ms delay each way. Run two parallel TCP streams for 16 seconds in each direction in Bonded and five seconds each in Redundant. Merge the profiles with `go tool pprof -proto client.pprof server.pprof > default.pgo`. Inspect the profile for private paths and labels before adding it. Compare release binaries without instrumentation using the [performance checks](PERFORMANCE.md).

## Release checks

1. Start with two disposable Linux machines. Pair from the archive. Check that the peer files match the other machine’s public certificates. Reject wrong codes, an unknown recovery identity and accidental role changes. Repeat setup and verify keys stay the same.
2. Check public HTTPS through `tunbond`, private routes and direct SSH. Exercise two uplinks, a link outage and recovery. Block forwarding in a test namespace and verify failed setup restores the previous routes. Stop both services and check the original policy, firewall tables and forwarding state.
3. On a test Slate 7, install through SSH with a separate management connection. Check the wizard, device checklist, manual addresses and networks, history ranges, mode change, second server and connection test. Compare configuration and pairing files before and after an upgrade. Inspect the responsive dashboard and keyboard controls.
4. On two virtual links, check Primary and Backup in both directions. Disconnect the primary link during a download, verify the checksum and restore the link. Check Secondary under load and confirm Never removes the link’s tunnel and routing rule. Test a 1.4 peer in both roles.
5. Check [router VPN clients](docs/operations.md#router-vpn-clients) separately and together. Verify the peer sees the server’s exit, unrelated sockets stay on their normal routes, a lost WAN leaves the VPN online, and both fallback settings work when the server stops. Check native rules and WireGuard settings after disconnecting.
6. Check [Auto SOCKS](docs/operations.md#auto-socks) on two virtual WANs. Verify the tunnel, ISP request and individual speed test reach the proxy. Refuse connections, check for direct packets and restore the proxy. Change gateways and check LAN scope and DNS with the app’s TCP redirect active.
7. Publish only the artifacts named in the release checksum file, plus `SHA256SUMS`. Never include private configuration, real network screenshots, keys or live codes.

## Client controls in 1.16.0

Set a different [transport](docs/operations.md#transport-by-mode) for each mode. Switch the mode while connected and compare the requested policy, `paths[].transportPolicy` and `paths[].udp`. Test both directions with a 1.15 server and client in turn, TCP only, UDP blocked and `LINKBOND_UDP=0`. Compare [loaded failover](PERFORMANCE.md#transport-and-failover-in-116) using 20 ms pings during a 3.5-second cut. Verify a 40 MiB transfer in each direction by SHA-256 through an 8.5-second cut.

On the Slate 7, check **Edit server** while disconnected. Confirm a stale edit fails and a successful change survives a reload without changing the pinned peer, selected server or pending settings. Check touch and keyboard controls at 390, 768 and 1366 px. For speed tests, return HTTP 429 after a successful measurement. The dashboard must stop and retain the completed result. Check four simultaneous HTTPS connections and a 1 GB limit per direction on a 2.5 Gbps virtual WAN.

## Transport checks in 1.15.0

The [UDP measurements](PERFORMANCE.md#udp-data-path-in-115) use the lab from 1.12 with the 1.14.0 and 1.15.0 ARM64 builds in alternating order. The lab adds jitter of 8 and 15 ms on the two links, random loss of 0.2%, 0.5% and 1% on both links in both directions, Gilbert-Elliott loss bursts (`loss gemodel 0.2% 10% 50% 0.02%`), an nftables rule that drops UDP on one WAN from the start or two seconds into a transfer, and a slow 10/5 and 8/4 Mbps pair cut for eight seconds during an upload, longer than the 6-second read deadline. Check that each link reports `"udp": true` in the status file once validated, that a blocked link keeps its session on TCP, and that `LINKBOND_UDP=0` behaves like 1.14.

Check congestion control changes on a real mobile link too. A clean lab hid two faults: datagrams too large for the carrier’s path MTU, which left data on TCP without an error, and normal cellular jitter that counted as a queue. On the router, `ip route get` for the server shows a path MTU the kernel has learned. Measure the link directly before and after each tunnel run, because its speed changes from minute to minute. To keep LAN devices out of the bond, add a network namespace with a veth in `br-lan` and its own LAN address, and select only that address under **Devices**. When replacing a package of the same version, use `opkg install --force-reinstall` and compare the executable’s SHA-256.

## Transport checks in 1.14.0

The [1.14 CPU table](PERFORMANCE.md#combined-writes-to-the-tunnel-device) also records whole-VM CPU, the busy time in `/proc/stat` per GB delivered, because combined writes move segmentation into the kernel. To check combined writes end to end, write them through a real TUN device into a network namespace with TSO and GSO off on the egress veth (`ethtool -K`), receive the TCP stream behind it and compare SHA-256 hashes in both directions. Reads must report `gso_type` 0, since LinkBond enables no TUN offloads. A combined write with `gso_size` 0 must fail with `EINVAL`.

We upgraded the two x86-64 servers from 1.13.0 with the backup, executable, certificate and listener checks from earlier releases. On each host, a second instance of the installed executable showed `vnet_hdr on` for its tunnel device, logged no rejected combined write, and answered echo requests over two TLS connections in both modes. The Slate 7 was offline, so the Linux 5.4 router kernel did not run combined writes.

## Transport checks in 1.13.0

The [1.13 measurements](PERFORMANCE.md#queues-ordering-and-failover-in-113) use the lab from 1.12 with the 1.12.1 and 1.13.0 ARM64 builds in alternating order. For link failures, send tunnel pings every 20 ms and change `netem` on the first WAN two seconds into a nine-second run. Run each event idle and during a four-stream download in Bonded, Balanced and Redundant, and again with the second WAN set to Backup. Record the longest gap between replies, replies over 250 ms and lost pings. Up to two pings sent as a run ends count as lost.

Check both directions with a 1.4 and a 1.12.1 peer in either role, a 60 Mbit/s and a 1 Mbit/s UDP stream, and the 40 MiB transfers through an 8.5-second cut from [1.12.0](#transport-checks-in-1120). `ip -s link show tunbond` should show no new transmit drops after a download. The kernel link check needs Linux: run the cross-compiled test binary in the VM.

We upgraded the two x86-64 servers from 1.12.1 with the same backup, executable, certificate and listener checks as before. A second instance of the installed executable answered echo requests through an isolated TUN interface over two TLS connections in both modes, and each connection used CUBIC. The Slate 7 was offline, so the router package, the history file on flash and the routing scope rules ran only in the checks above and in a namespace with nftables.

## Tunnel congestion control in 1.12.1

To reproduce the [BBR comparison](PERFORMANCE.md#bbr-servers-in-1121), set `net.ipv4.tcp_congestion_control=bbr` in the server namespace for downloads and in the client namespace for uploads. On a running server, `ss -tin 'sport = :65461'` shows the algorithm of each tunnel connection. We upgraded two x86-64 servers, one with BBR and one with CUBIC as its default. On both, a connection to the live listener showed `cubic`, and the checks from [1.12.0](#transport-checks-in-1120) passed again. On the BBR server the kernel loaded `tcp_cubic` on the first connection.

## Transport checks in 1.12.0

For the [150/50 Mbps comparison](PERFORMANCE.md#uneven-links-in-112), reset the TCP destination metrics in both disposable namespaces before each run. Use fresh tunnel sessions for the dashboard and iperf3 tests. Record which WAN carried each direct transfer. For tunnel traffic, check the source at the responder and the counters on both WANs. Measure download and upload separately because each sender chooses its own path.

Both directions passed with a 1.4 or 1.11 peer in either role. With a 1.12 server and the previous 1.11 client on the simulated 150/50 Mbps pair at 40/70 ms, one six-second run delivered 125.46 Mbps down in Bonded and another delivered 128.79 Mbps down in Redundant. The router was offline, so the mixed-version checks used Linux clients.

We backed up and upgraded two x86-64 servers. We checked the running executable against the release, verified the saved certificates and unit files, and checked that each live listener presented the expected TLS 1.3 certificate and rejected an unpaired connection. On each host, a second instance of the installed executable handled ICMP echo requests through an isolated TUN interface over two TLS connections in both modes.

## Auto SOCKS and bonding in 1.11.0

See [the transport measurements](PERFORMANCE.md#unequal-links-in-111) for download, upload, loaded delay and CPU comparisons. We tested the router code in Debian 13 ARM64 network namespaces with simulated UCI and Multi-WAN status, a SOCKS5 server on each gateway and a 1.10.0 peer. We checked the proxy’s requests and source addresses, the WAN interfaces’ packet counters and the tunnel’s return traffic.

One WAN connected directly with MPTCP while the other used SOCKS5. The proxy handled the tunnel, ISP request and four concurrent HTTPS connections for each speed measurement. A refused request left the other link online. The required WAN sent no direct packets to the test destinations during refusal, recovery, a gateway change or a switch to a fixed address. The tunnel also worked with only the proxy path available.

We checked automatic selection with different defaults for marked and unmarked traffic. A simulated Auto SOCKS TCP redirect handled port 53 and a second LAN client outside LinkBond’s scope. The selected client reached the test server through the bond. Both clients used the tunnel after switching to the whole LAN. Shutdown removed LinkBond policy and left the other rules in place.

We upgraded two x86-64 servers and the Slate 7 from 1.10.0. The old router client reconnected to the upgraded server. After the router upgrade we verified the active server’s public exit, the other server’s TLS 1.3 handshake with `linkbond/4`, the saved settings and both pairings. We checked keyboard and touch controls and layouts at 320, 390, 820 and 1366 px.

Only USB tethering was connected for the live tests. Three dashboard runs gave median download/upload speeds of 32.8/19.2 Mbps directly and 25.8/18.3 Mbps through the VPS. LinkBond reported no reconnects or skipped copies. The phone refused its saved proxy port in an isolated check of the installed speed command. The working proxy and two-link comparisons were lab tests.

## Parallel speed tests in 1.10.0

We ran the release ARM64 binary against a local HTTPS server in a Debian 13 VM. The server logged the source address, TCP port, size and timing of each request. All download and upload measurements used four concurrent TCP connections on the requested interface.

With a virtual WAN limited to 2.5 Gbps and 1 ms delay each way, the test measured 2.38 Gbps in both directions. Each direction used 1 GB including warmup, with requests up to 50 MB. This checks the measurement code on a simulated direct link. It does not establish the maximum throughput of the Slate 7 or the tunnel.

With two 25 Mbps WANs and 4 ms delay each way, the direct links measured 23.7 to 23.8 Mbps and used about 11 MB per direction. The tunnel measured 37.5 Mbps down and 44.2 Mbps up. When the server held one request open, the test counted 10 MB of completed transfers and excluded the unfinished 886 KB request. With two warmups stalled, the other two connections measured 23.8 Mbps. We verified the seven-second timeout, concurrent test lock, failed requests, unchanged routes and policy cleanup.

On a Slate 7, we observed four simultaneous HTTPS connections in each direction on Ethernet, USB tethering and the VPS tunnel. The tunnel was slower than the fastest direct link in both directions. Both uplinks carried tunnel traffic, with no reconnects or changes to routes, settings or pairing files. A second comparison with only tethering selected tested tethering and the tunnel. We checked the live dashboard at 320, 390, 820 and 1366 px.

## Speed comparison in 1.9.0

We upgraded a Slate 7 (GL-BE3600, firmware 4.10.3) and two x86-64 servers from 1.8.0. The router kept its VPS profile, Balanced mode, priorities and LAN scope. The other server passed a separate TLS 1.3 check with `linkbond/4`.

The live dashboard tested Ethernet and USB tethering directly, then the VPS tunnel. Both links carried tunnel traffic. A second run with only tethering selected made four measurements: tethering download and upload, then tunnel download and upload. The fastest direct link beat the tunnel for both directions in both runs. Neither link reconnected. Routes, rules, pairing files and saved settings matched the pretest values. We checked the results layout at 320, 390, 820 and 1366 px.

In a Debian 13 ARM64 VM we ran a client and server in separate network namespaces, with two 25 Mbps WANs and 4 ms of delay each way. A local HTTPS responder verified the source of each download and upload. Direct downloads measured 23.8 Mbps on each WAN and the live tunnel measured 33.6 Mbps. Direct uploads measured 23.7 and 23.5 Mbps, compared with 43.6 Mbps through the tunnel. These figures describe one simulated run.

We checked the payload limits, overlapping requests, an unavailable interface, HTTP 429, a stalled response and the seven-second deadline. The client’s routes and rules matched before and after the comparison. Shutdown removed the tunnel and LinkBond policy.

## Slate 7 upgrade to 1.8.0

We upgraded an x86-64 VPS, an x86-64 Linux container and a Slate 7 (GL-BE3600, firmware 4.10.3) from 1.7.0. The router verified the VPS certificate over TLS 1.3 and negotiated `linkbond/4`. The active tunnel used the container. Both profiles, pairing files, LAN scope, priorities and native network and firewall settings matched the backups.

The dashboard showed distinct operators for Ethernet and USB tethering. Both links carried traffic over MPTCP during a Wi-Fi download of the [Python 3.12.0 source archive](https://www.python.org/ftp/python/3.12.0/Python-3.12.0.tar.xz). All 20,575,020 bytes matched the direct Ethernet copy. Neither link reconnected during the transfer. Both tunnel interfaces reported zero transmit drops.

**Test connection** passed. We inspected the live dashboard at 320, 390, 820 and 1366 px, changed priorities and VPN settings across tabs, then canceled and verified the saved values. With example data in the GL.iNet panel, we checked touch and keyboard navigation, device validation, setup, long provider names and offline links. A separate Linux lab used two virtual WANs and a local HTTPS responder to test ISP lookup failures and link replacement.

## Transport and routing checks for 1.7

The [CPU comparison](PERFORMANCE.md#cpu-use-in-17) used the same ARM64 executable as the router package. With two virtual WANs, 1.7 exchanged files in both directions in Bonded and Redundant modes with 1.4 and 1.6 peers, testing each version as both client and server. Every SHA-256 digest matched. An 80 MiB transfer in each direction continued through an 8.5-second outage on one link and used both links again after recovery.

In the router VM, external deletion of the VPN guard route, WAN pin, LAN policy, forwarding rule and nftables table triggered repairs within 2.1 seconds each. We tested atomic settings changes, Auto SOCKS pause and resume, WireGuard port and mark changes, both outage policies and reconnection. The direct Tailscale path took 11.2 seconds to switch back to the server after its route returned. Shutdown removed LinkBond state and preserved unrelated routes, rules and VPN settings. These checks used a simulated router.

### Slate 7 upgrade to 1.7.0

We upgraded an x86-64 VPS from 1.5.0 and an x86-64 Linux container from 1.3.0. The Slate 7 (GL-BE3600, firmware 4.10.3) reconnected to the container on both WANs while still on 1.5.0. A separate TLS 1.3 check from the router verified the VPS certificate and negotiated `linkbond/4`.

After the router upgrade, the running binaries matched the release checksums. Both profiles, pairing files, Balanced mode, main LAN scope and native network and firewall settings matched the backups. Ethernet and USB tethering both carried traffic over MPTCP. A Wi-Fi client downloaded all 20,575,020 bytes of the [Python 3.12.0 source archive](https://www.python.org/ftp/python/3.12.0/Python-3.12.0.tar.xz) through the container. The file matched the direct Ethernet copy byte for byte. The server tunnel recorded 41 transmit drops. Neither link reconnected during the transfer.

**Test connection** passed. We checked the live dashboard at 390, 820 and 1366 px, edited the two VPN switches and fallback policy, then canceled. Both switches returned to Off. The GL.iNet switches dropped the explicit `aria-checked` attribute after cancellation. Chrome 159 still reported both switches as unchecked in its accessibility tree. VPN traffic and outage tests used the lab.

## Router VPN checks for 1.6

A Debian 13 ARM64 VM ran the 1.6 router binary, a 1.5 server and remote VPN peers in separate network namespaces. The router used simulated UCI, Multi-WAN status and an `fw4` chain with two virtual WANs. Two Tailscale 1.92.5 nodes used a private Headscale 0.27.1 server. The WireGuard peers used Linux kernel interfaces.

The remote peers saw the LinkBond server’s address for direct Tailscale UDP and WireGuard traffic. We checked each selection separately, both together, a WireGuard port and mark change, and public IPv6 route blocking. Both VPNs worked with one WAN down. We stopped the server, verified blocking, switched to normal WAN fallback and checked that both VPNs returned to the bond when we restarted the server.

A Tailscale peer could keep sending replies to the previous WAN after a settings change. We verified the fix with the remote peer’s active endpoint, traffic counters and bidirectional pings. In one switch, the data path took 41 seconds to change after a successful discovery ping. Some traffic was lost during the switch. The input filter still accepted private peers and unrelated sockets.

The block survived a forced router daemon exit. Cleanup preserved unrelated rules and routes, including other entries in the same table. Dashboard checks used Vue 2.7.16 and simulated GL.iNet controls at 320, 390, 820 and 1366 px. The Slate 7 accepted the input rule in `nft -c` check mode. The physical router went directly from 1.5.0 to 1.7.0.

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
