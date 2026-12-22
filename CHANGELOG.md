# Changelog

## 1.16.0

- Choose **Auto**, **TCP only**, **UDP for speed** or **UDP for low latency** separately for Balanced, Bonded and Redundant. Use **Connection settings → General** on the router or **Set transport by mode** on Linux. The client controls both directions. [Compatibility and fallback](docs/operations.md#transport-by-mode)
- Edit a paired server’s name or IPv4 address on the disconnected router without pairing again. **Technical details** shows the negotiated transport policy and the active transport.
- Detect a busy UDP path that stops responding sooner. Send retries in smaller batches and let low-rate packets through during recovery. [Measurements](PERFORMANCE.md#transport-and-failover-in-116)
- Fix intermittent speed-test failures from rejected download sizes. Stop on a Cloudflare rate limit and keep completed measurements.
- Upgrade the server first, then the client. Existing settings default to Auto. Reload the router dashboard after upgrading.

## 1.15.0

- Carry data over UDP between 1.15 peers. Each direct link keeps its TLS connection for setup and heartbeats and sends traffic in encrypted datagrams. A lost packet is resent on the link that delivers first, so random loss no longer stalls a link and cuts its speed. See the [UDP data path](docs/operations.md#udp-data-path) and the [measurements](PERFORMANCE.md#udp-data-path-in-115).
- Each link's UDP flow follows the speed and jitter it measures. It slows down for a queue that lasts, not for packets lost at random or the uneven delay of a mobile network.
- Lower the tunnel MTU from 1380 to 1340 bytes so that a full packet fits mobile networks, which often carry less than 1,500 bytes. If you set a WireGuard MTU for use inside the tunnel, change 1312 to 1280.
- A link whose UDP traffic is blocked, or that drops full-size datagrams, keeps working over TCP. LinkBond tries UDP again after 1 to 32 seconds. Older peers and Auto SOCKS links always use TCP.
- **Technical details** shows UDP as a link's transport while its data travels over UDP.
- Allow incoming UDP 65461 on the server next to TCP 65461, and forward both at home. Without UDP the tunnel keeps working over TCP. Set `LINKBOND_UDP=0` on either end to keep data on TCP.
- Redundant downloads over a mobile link can be slower than over TCP, about a fifth on our T-Mobile test, in exchange for lower delay. Bonded mode adds up to about 35 ms of delay under load on clean links. Under load in Bonded mode, the pause after a cut link grew from about 0.2 to 0.35 seconds in the lab. `LINKBOND_UDP=0` keeps data on TCP.
- Upgrade both ends.

## 1.14.0

- Write consecutive packets of one TCP connection to the tunnel device together when the kernel supports it. In the lab, downloads at 150 Mbps and faster used about a tenth less CPU per GB. See the [measurements](PERFORMANCE.md#cpu-and-random-loss-in-114).
- A reconnecting link sends its first heartbeat with its hello and carries traffic one round trip sooner.
- Document how random loss limits the tunnel today, with [measurements](PERFORMANCE.md#random-loss).
- Upgrade both ends. Each end combines the writes for the traffic it receives. Older peers keep working.

## 1.13.0

- Keep other traffic fast during a transfer. Packets now wait in LinkBond in a fair queue with CoDel, and the receiver puts each connection in order on its own. A download or one late packet no longer delays calls, browsing and other connections. See the [measurements](PERFORMANCE.md#queues-ordering-and-failover-in-113).
- Notice a stalled link from the kernel’s TCP acknowledgments in about two round trips, in every mode. Redundant with a Secondary or Backup link moves to it in a fraction of a second and resends what only the stalled link carried.
- When a link stalls, resend all of its unconfirmed packets on another link, up to 8,192, and wait for them on long paths before giving up on a gap.
- In Bonded mode, send low-rate flows such as calls, DNS and remote sessions on two links.
- Replace a silent connection as soon as its link answers again. Retry a failed connection after 0.25 to 2 seconds.
- Keep the tunnel through a short routing or settings error on the router, and react to a link change without waiting for the next two-second check.
- Add [connection history](docs/operations.md#connection-history). The router records each link’s online, degraded and offline time, dropouts, delay, jitter, estimated voice quality and traffic, even with the dashboard closed. Choose **Hour**, **Day** or **7 days** above the traffic chart.
- Route [several devices, addresses and networks](docs/operations.md#routing-scope) through LinkBond. Under **Devices**, choose **Selected devices and networks** and pick up to 64 on the main LAN. Turn LinkBond off before a downgrade.
- Upgrade both ends. Each end applies the new queueing, link checks and resends to the traffic it sends and the new ordering to the traffic it receives. Older peers keep working.

## 1.12.1

- Use CUBIC, or Reno where the kernel lacks CUBIC, on every tunnel connection. On a server whose system default is BBR, downloads through the tunnel could fall to a fraction of the link speed. See the [comparison](PERFORMANCE.md#bbr-servers-in-1121).
- Upgrade the server for downloads and the router or Linux client for uploads. A server alone fixes downloads for existing clients.

## 1.12.0

- Start sharing large transfers sooner when the faster link has room for more data in flight. See the [150/50 Mbps tests](PERFORMANCE.md#uneven-links-in-112).
- In Redundant mode, stop waiting repeatedly for a slower link after another link accepts the packet. A busy link may skip more copies. Balanced uses these changes when it switches between modes.
- Upgrade the server for downloads and the router or Linux client for uploads.

## 1.11.0

- Limit the backlog on slow uplinks so they hold up fewer packets from a faster link. Upgrade the server for downloads and the client for uploads. See the [performance comparison](PERFORMANCE.md#unequal-links-in-111).
- Follow [Auto SOCKS](docs/operations.md#auto-socks) on its selected Slate 7 uplink or require it per link under **Link priorities**. The tunnel, ISP lookup and individual speed test use that proxy. LinkBond retries a failed proxy without connecting directly on that WAN.

## 1.10.0

- Run four simultaneous HTTPS transfers for each [speed measurement](docs/operations.md#speed-test). Increase file sizes up to 50 MB per request and allow up to 1 GB per direction for connections up to 2.5 Gbps.
- Show gigabit rates in Gbps and the maximum data use for the selected comparison before it starts.

## 1.9.0

- Compare direct download and upload speeds on one or each active uplink with the live LinkBond tunnel from the [Slate 7 dashboard](README.md#how-do-i-compare-uplink-speeds). The test uses Cloudflare and keeps the current mode and priorities.

## 1.8.0

- Compare download, upload, delay and estimated voice quality on the Slate 7 dashboard. Inspect the traffic chart by touch, mouse or keyboard.
- Organize connection settings into General, Link priorities and Router VPN clients. Switch tabs with the arrow keys and apply or cancel all edits together.
- Show the network operator beside each online uplink’s priority on the Slate 7 and in `linkbond status`. [ISP lookups](docs/operations.md#isp-names) run in the background and use the individual WAN.

## 1.7.0

- Reduce idle router CPU use by checking routes and firewall rules after network changes, with a periodic check for missed events.
- Reuse packet buffers and reorder timers, skip path comparisons on a single WAN and send due receipts with queued data. Stop checking for receipts and retries at idle. Existing servers use the same frames.
- Build with a Go CPU profile from a two-WAN Linux lab. [Performance checks](PERFORMANCE.md)

## 1.6.0

- Route Tailscale and GL.iNet WireGuard clients on the Slate 7 over LinkBond. Select either client or both. Both options start off.
- Choose normal WAN fallback or block the selected VPNs’ public connections during a bond outage. [Router VPN settings](docs/operations.md#router-vpn-clients)

## 1.5.0

- Set each link to Primary, Automatic, Secondary, Backup or Never from the Slate 7 dashboard or Linux client menu. Primary preserves the existing default.
- See which links are on standby. Both ends apply priorities to traffic, copies and retries. Upgrade the server before using Secondary or Backup.

## 1.4.0

- Pair a Linux server and one device with a ten-minute code. Install locally or over SSH from an extracted download.
- Use a Linux computer as the client. Choose a mode, check internet access and manage startup from a terminal.
- Use the router’s guided setup, pick a device by name and see live rates and connection health together. Technical counters are available on demand.
- Build Linux binaries for x86-64, ARM64 and ARMv7 and a Slate 7 package. Fresh router installs start disconnected with Balanced selected.

## 1.3.0

Per-connection scheduling, batched TLS writes and bounded retries for delayed packets in Bonded mode. [Benchmarks](PERFORMANCE.md)

## 1.2.0

Server profiles, estimated voice quality and automatic mode selection.

## 1.1.0

Bonded mode and live mode switching.

## 1.0.0

Redundant IPv4 tunnel with a GL.iNet dashboard.
