# Changelog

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
