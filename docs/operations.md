# Running LinkBond

[Guided setup](../README.md#how-do-i-set-it-up) · [Performance](../PERFORMANCE.md) · [Build from source](../CONTRIBUTING.md)

## Routing scope

A server accepts one client identity. A router shares that identity across its selected main LAN devices. A Linux client covers the computer where it runs. The two clients need separate servers if both must connect independently.

The client opens a TLS 1.3 connection per usable uplink except those set to Never. Direct connections request MPTCP and can fall back to ordinary TCP. [Auto SOCKS](#auto-socks) connections use TCP. Both ends use `tunbond` at MTU 1380. LinkBond reserves `172.31.254.249` for the server and `172.31.254.250` for the client. Choose a server without a route covering those addresses. For instance, a cloud subnet covering `172.31.0.0/16` conflicts with the tunnel.

Client IPv4 rules use protocol 231. On direct paths, priority 32079 (120 with router VPN routing enabled) selects a source-to-server table (33000 plus the interface index). Table 32080 carries public IPv4 traffic after a path answers its heartbeat. Earlier policy rules such as those from Tailscale take precedence over table 32080. When no path responds, the client removes the route through the tunnel and continues trying each allowed connection. A change of public address can interrupt open sessions.

**GL.iNet.** Priority 32080 selects traffic from `br-lan` and explicit local probes bound to `tunbond`. Under **Devices**, choose all main LAN devices or up to 64 entries. Each entry is an IPv4 address or network inside the main LAN subnet, for example `192.168.8.20` or `192.168.8.64/26`. Each entry gets its own rule at priority 32080 and its own `linkbond-lan4` rule in `inet fw4 forward_lan`. All devices use one firewall rule and two policy rules, `from 0.0.0.0/1` and `from 128.0.0.0/1`. When the kernel adds or deletes a rule without a source, it matches a rule with any source at the same priority and interface, so LinkBond avoids `from all`. The router also manages nftables table `ip linkbond`. IPv6, guest networks, private destinations and upstream DNS requests from the router keep their normal routes. Active `ovpnclient*` interfaces pause LinkBond. An active `wgclient*` also pauses LinkBond unless you select WireGuard. Reserve each selected device’s IPv4 address in LAN settings. A rule follows the address even if DHCP assigns it to a different device.

The router stores the entries as `list clients` in `linkbond.main` and repeats them, separated by spaces, in `option client`. With all devices selected, both options are absent. Version 1.12 and earlier read only `client`. They keep working with a single address and reject several entries or a network. Turn off LinkBond before a downgrade so it removes its rules. Older versions stop with **Unexpected LAN source.** if network or split rules remain. After a downgrade with several entries or a network saved, the status shows **Invalid client address.** and no LAN traffic uses LinkBond until you choose one device or all devices. If `client` no longer matches the list, for example after an older dashboard changed it, the router uses `client`. When you edit `/etc/config/linkbond` by hand, change both options. A scope change adds the firewall and policy rules for new entries before it removes the rules for old ones, so entries that stay selected keep their route. `scope` in `/var/run/linkbond.json` lists the active entries, or `all`.

Starting with 1.7, the router checks for kernel notifications about links, addresses, routes, rules and nftables every two seconds. It also checks UCI files, GL.iNet WAN names and tunnel health. It runs the full routing checks after changes and at least once every 30 seconds. If a notification socket is unavailable, it runs them every two seconds.

**Linux.** The client discovers active IPv4 default routes in the main table. Priorities 32080 and 32081 preserve more specific routes, port 22 SSH, the server address, private and reserved destinations, and applications bound to a native address. Only locally originated traffic uses the client. It does not forward a LAN. Interface indexes must be below 1000. To inspect a decision, use `ip -4 route get 1.1.1.1` and `ip -4 rule show`.

**Guided server.** The systemd unit runs a network helper before starting the server and after stopping it. The helper requires a dedicated machine, a single main IPv4 default route, `iproute2`, `nftables`, `flock` and TUN. When forwarding was off, the helper blocks unrelated IPv4 forwarding before turning it on and restores the old setting on stop. The `inet linkbond_server` table blocks tunnel access to local services and LANs and masquerades the tunnel client through the default interface. Existing firewall policies still apply. Allow TCP 65461 and forwarding for the tunnel in those policies. Stop LinkBond before reloading a firewall that flushes the ruleset. Restart after changing the server’s default interface or LAN subnets.

## Auto SOCKS

On the Slate 7, [set up the proxy](../README.md#can-a-tethered-link-use-auto-socks) in Auto SOCKS. LinkBond reads `autosocks.main.enabled`, `mode`, `host` and `port`. Auto SOCKS 0.3 selects one WAN using the IPv4 route to `1.1.1.1`, with mark `0x80000` in Tailscale and combined modes. With the app enabled, LinkBond follows that selection even when the proxy is unavailable.

**Require Auto SOCKS** saves additional WAN names in `linkbond.main.socks_links`, for example `tethering wwan`. Checked links always require the proxy, even with the app switched off. Each uses its own gateway unless you entered a fixed IPv4 address, which applies to every selected link. **Never** excludes a link entirely. Unchecking a link returns it to the app’s automatic selection.

LinkBond binds the proxy connection to the physical device and source IPv4 address. The proxy must support SOCKS5 `CONNECT` without authentication and allow the paired server’s TCP port 65461. The router and server still authenticate each other over TLS. The proxy also handles the link’s ISP lookup and individual speed test, including hostname resolution. A failed connection never retries directly on a required link. Check the phone’s proxy listener, address and port if **Technical details** shows **Auto SOCKS · Offline**. This setting covers LinkBond connections only. When all paths fail, native LAN fallback can still use any WAN.

In **TCP outside VPN** mode, the `linkbond_prefer` chain at priority -102 keeps new LAN TCP flows routed to `tunbond` ahead of the app’s redirect at -101. Port 53 and devices outside the chosen scope retain the app’s normal behavior. Choose Tailscale in only one app: if LinkBond routes Tailscale, its marked lookup would point back into the tunnel. To carry a VPN over a proxied bond, turn off the Auto SOCKS switch, require the proxy under **Link priorities** and select the VPN in LinkBond.

## Router VPN clients

[Choose the VPNs and fallback](../README.md#can-i-run-a-router-vpn-over-linkbond) on the router running 1.6 or later. A paired 1.5 server can carry this traffic. The switches apply to the router’s own VPN connections, including traffic for any devices those VPNs serve. They do not select VPNs running on a laptop or phone.

The router reads `linkbond.main.tailscale` and `linkbond.main.wireguard` (`0` or `1`, default `0`) and `linkbond.main.vpn_fallback` (`wan` or `block`, default `wan`). Every two seconds it checks for changed settings, WireGuard ports and marks. A newly started or reconfigured client can use its usual route until that check. The dashboard shows the saved choices. **Test connection** checks LinkBond’s server path. To verify a VPN, send traffic to a peer and check its remote endpoint.

Priority 110, protocol 231, selects only locally generated traffic for table 32082. Tailscale uses the bypass mark `0x80000/0xff0000` on its transport sockets, including direct UDP and relay connections. For GL.iNet `wgclient*` interfaces, LinkBond matches the UDP listen port and, when set, the exact `wg` firewall mark. Other router services share GL.iNet’s usual mark `0x8000`. LinkBond keeps its own server connections on the WANs ahead of VPN default routes. It leaves the VPN interfaces, keys, peers and exit node settings alone.

When Tailscale is selected and connected through the bond, the `linkbond_ts` input chain in `ip linkbond` drops public IPv4 UDP packets for Tailscale sockets arriving outside `tunbond`. This makes a peer stop sending replies to a previously used WAN address. The filter uses the Slate 7’s built-in `kmod-nft-socket`. Local peers can still connect directly. After a full outage or a settings change, Tailscale can use a relay while a peer finds the new direct endpoint. That switch can take tens of seconds and interrupt traffic.

Table 32082 skips private and reserved IPv4 destinations, including `100.64.0.0/10`. A working bond supplies the default route through `tunbond`. **Use normal WAN** removes the VPN policy when the bond is unavailable. **Block selected VPNs** keeps an unreachable backup route during outages and pauses, and rejects the selected clients’ public IPv6 routes because LinkBond carries only IPv4. Turning off LinkBond or stopping the service removes the policy. This setting does not block direct traffic from LAN devices.

Tailscale’s usual 1280-byte MTU fits inside `tunbond`. If large WireGuard transfers stall, try a WireGuard MTU of 1312 bytes on both peers. This leaves room for IPv4, UDP, WireGuard headers and padding within 1380 bytes.

## Pairing and status

Run `sudo linkbond setup` again to manage a guided Linux installation. The wizard uses the same port as the tunnel. While pairing, a code carries the IPv4 address, a 128-bit SHA-256 certificate fingerprint prefix and a random 128-bit secret. The client verifies the server certificate before sending the secret. TLS verifies possession of each side’s private key. The server accepts one client, closes the pairing listener and starts the mutually authenticated tunnel. Retrying an interrupted pairing requires the original client certificate.

`/etc/linkbond` contains each machine’s `key.pem` and `local.pem`, plus the other machine’s `peer.pem`. The client stores the first server address in `server`, its name in `label` and additional router profiles in `servers.json` with public certificates under `peers/`. The first profile ID remains `vps` for older installations. The server address is a fixed IPv4 address. If it changes, stop LinkBond, update `server` or the corresponding `address` in `servers.json` and restart the client service.

On Linux, check `sudo linkbond status`, `systemctl status linkbond` and `journalctl -u linkbond`. The guided client stores its choice in `/etc/linkbond/mode` and writes `/run/linkbond/status.json`. On a router, use `uci show linkbond`, `head /var/run/linkbond.json` and `logread -e linkbond`. The router stores settings in `/etc/config/linkbond`. On the server, `ss -nMi 'sport = :65461'` shows established MPTCP connections. Use `ss -nt` for TCP fallback.

The wizard suggests a server IPv4 address using `https://ip.openmptcprouter.com`. The Linux connection check and the router’s **Test connection** use the same site through the tunnel. For a private server address, the public exit can differ. The router test covers the router’s path. Check a selected LAN device separately.

### ISP names

Starting in 1.8, the client looks up each online uplink’s network operator with an HTTPS request to `https://ipinfo.io/org`. The request uses that interface and its IPv4 source address. IPinfo sees the individual WAN’s public address or the proxy exit. The name can differ from the retail ISP, especially for resellers and roaming connections.

The client keeps the name in memory for an hour per path. A change of interface, source address or gateway starts a new lookup when the path comes online. A failed request leaves the name blank for 15 minutes. The lookup runs separately from tunnel traffic and stops waiting after five seconds. The dashboard and `linkbond status` read `paths[].isp` from the local status file. Offline and excluded links omit the field.

## Link priorities

[Choose a priority](../README.md#how-do-i-set-link-priorities) for each router WAN or Linux interface. Priorities follow the link name across reboots, address changes and server switches. A new name defaults to Primary. For Automatic, names starting with `modem` or `tethering`, and Linux cellular names such as `wwan0`, use Secondary. The GL.iNet `wwan` Wi-Fi repeater uses Primary. LinkBond cannot tell whether a Wi-Fi network is a metered hotspot.

The router stores overrides in the UCI option `linkbond.main.priorities`, for example `secondwan:backup tethering:secondary`. Linux stores a JSON object in `/etc/linkbond/priorities.json`, for example `{"wwan0":"backup"}`. The client checks settings every two seconds. It sends the selected priority to the server on each link’s next heartbeat. No service restart or new pairing is needed.

Each end schedules its own outgoing traffic. A growing queue, excess unacknowledged data, rising delay or more than one retransmission in fifty segments on all working primary links lets Secondary help. A [stalled](#how-to-read-the-dashboard) Primary link brings in the next priority at once. Backup stays on standby until the higher priorities disconnect, stop responding or stop delivering data. Healthy higher priorities take over again automatically. A standby link exchanges heartbeats and stays online. Never closes that link’s tunnel connection and removes its server route. These rules affect only LinkBond. Native routing, including fallback when all links are excluded, can use any interface.

## How to read the dashboard

On the Slate 7, **Internet connections** shows each link’s state, priority, provider when available, download and upload rates, round-trip delay and estimated voice quality. Open **Technical details** for jitter, transport and reconnect counts. Choose **Minute**, **Hour**, **Day** or **7 days** above the traffic chart to see [connection history](#connection-history). Point at the chart, tap it or use the arrow keys to inspect a sample or period.

In **Connection settings**, use **General** for the server, mode and devices. **Link priorities** and **Router VPN clients** have their own tabs. **Apply** saves edits across all three tabs. **Cancel** discards them.

- **Balanced (Auto)** starts in Bonded. With at least two active paths, it switches to Redundant after every active path scores below 3.6 for six seconds. It returns to Bonded when one path holds 4.0 or higher for 20 seconds. A late heartbeat interrupts the recovery timer. With one connection, traffic uses that link alone.
- **Estimated MOS** approximates conversational quality to the server on a scale of 1 to 4.5. A simplified G.107 model uses heartbeat delay, jitter, a 10 ms packet interval and a 20 ms base buffer. Each reply over 400 ms among the last 20 adds five percentage points to the late estimate. TCP retransmissions can hide actual loss. A dash means no recent measurement.
- **Bonded** estimates arrival times from each connection’s RTT, delivery rate and unconfirmed bytes. Tunnel connections use CUBIC, or Reno without it, whatever the host’s default congestion control is, because [BBR and the scheduler hold each other back](../PERFORMANCE.md#bbr-servers-in-1121). Each sender [limits the backlog](../PERFORMANCE.md#unequal-links-in-111) on slower links. A flow under about 256 kbit/s, such as a call, DNS or a remote session, goes out on two links when priorities allow two. Each sender keeps up to 8,192 unconfirmed packets per path and resends them on another connection when the path stalls.
- **Ordering.** The receiver puts each TCP connection in order on its own. It then hands consecutive segments of a connection that one path delivered together to the kernel as one packet, if the kernel accepts that, and the kernel splits them again where an interface needs it. A packet waits only while an earlier packet of the same connection can still arrive, for 150 to 350 ms depending on the delay of the slower path. Acknowledgments, new connections, ICMP and flows of other protocols under about 256 kbit/s pass at once. The receiver can hold 16,384 packets.
- **Queueing.** Packets wait inside LinkBond until a path can take them, in a queue per flow with CoDel ([RFC 8290](https://www.rfc-editor.org/rfc/rfc8290)). A new or low-rate flow goes ahead of a backlog. When a flow’s packets wait longer than 10 ms for a full interval, LinkBond marks one packet that supports ECN or drops one that does not, so the sender slows down before the delay grows. The interval is 100 ms or twice the slower path’s delay.
- **Link health.** While a connection has unacknowledged data, each end reads the kernel’s TCP state for it every 20 ms. No new acknowledgment for two round trips plus 20 ms, and at least 60 ms, marks the link stalled. Traffic moves to the other links and returns after 0.25 to 2 seconds, longer each time the link stalls again. Probes run once a second, and a new connection sends its first one with its hello. A connection that stays silent is replaced as soon as a new one to the same server succeeds, and a failed connection retries after 0.25 to 2 seconds. A SOCKS5 proxy hides the WAN from the kernel check, so those links rely on probes and receipts.
- **Redundant** attempts to send copies on all links that their priorities allow. If all eligible queues are full, LinkBond waits up to 250 ms for the first copy. Once a queue accepts the packet, other full queues share a 4 ms wait. A link that filled its queue gets new copies whenever there’s room, but LinkBond skips the wait on that link until the queue drains to half capacity. A copy that waited more than 15 ms behind a slow link for 100 ms is skipped. During a large transfer the slower link may carry only a fraction of the copies. When only one link carries the copies because the others are Secondary or Backup, a stall on it brings in the next priority and resends the last second of copies there.
- **Traffic** counts unique inner IPv4 bytes. Individual connection totals include copies and retries. The **Minute** chart covers up to a minute while the page is open. A skipped copy is a queue rejection or a copy that waited too long. LinkBond reads the tunnel device without waiting, so `ip -s link show tunbond` should show few transmit drops at either end.

### Speed test

The Slate 7 runs the [speed comparison](../README.md#how-do-i-compare-uplink-speeds) on demand. It opens four parallel HTTPS connections from the router for each measurement. Wi-Fi between your browser and the router is outside the measurement. The authenticated `speed` call accepts an active device or `tunbond` and one direction. Individual tests skip offline, standby and Never links and honor each link’s proxy setting. The tunnel test uses the current mode and priorities. A Secondary link can help under load and return to standby without canceling the comparison. LinkBond leaves the routing tables, server selection and other devices’ connections in place.

Each connection transfers 32 KB to warm up. The first connection to finish starts the shared clock. The others join as soon as they are ready. Each stream then requests or sends files sized for about one second at its most recent rate, up to 50 MB per request. Faster streams start another transfer as soon as they finish. After three seconds the router allows one more second for requests in progress. It counts only completed transfers and divides their total payload by the time from the common start to the last completion. This includes HTTP round trips and excludes the warmup. A late request can miss the cutoff without discarding earlier results. At least two streams must deliver measured data. The test requires three seconds of samples unless all contributing streams reach their byte limit sooner. A failed request or the seven-second overall deadline stops the measurement.

The router downloads from `https://speed.cloudflare.com/__down` and sends generated zero bytes to `https://speed.cloudflare.com/__up`. Cloudflare sees the uplink, proxy or server exit address and may choose different locations for each. The test streams data through memory without saving files.

Each stream stops at 250 MB including warmup. That allows 1 GB per direction, about 3.2 seconds at 2.5 Gbps. The maximum test payload for one uplink and the tunnel is 4 GB. Each additional uplink adds up to 2 GB. Slower connections usually use less. Account for tunnel headers, retries and redundant copies separately. Throughput depends on the router, server, paths and current traffic. If the connection changes, start a new comparison.

## Connection history

The router records connection history while the LinkBond service runs, with or without the dashboard open. **Minute** shows the live traffic chart. The other ranges show the selected measurement, events and a lane for each link:

| Range | Period | Periods |
| --- | --- | --- |
| Hour | 30 seconds | 120 |
| Day | 10 minutes | 144 |
| 7 days | 1 hour | 168 |

The service adds each two-second status sample to all three ranges. For each link, a period keeps the time online, degraded and offline, the number of dropouts, the minimum, average and maximum RTT, the average and maximum jitter, the average and lowest estimated MOS, the share of late heartbeats and the bytes received and sent. For the tunnel, it keeps the time with one link, in Bonded, in Redundant, waiting for a WAN and off or paused, plus total and peak throughput. Averages come from sums and counts, not from averages of shorter periods. A link is degraded while its last heartbeat reply is older than 2.5 seconds, a reply takes longer than 400 ms or its score is below 3.6.

Each lane shows online time along the bottom, degraded time above it and offline time from the top. A mark grows with its share of the period and stays visible for a two-second dropout in the 7-day view. An empty lane means no data: the router was off, the service was stopped, LinkBond was off or paused, or the link was set to Never. A link that disappears from the router’s WAN list counts as offline while LinkBond runs, until it returns, the service restarts or a week passes. History follows the link name on the dashboard, keeps up to eight links and drops a link not seen for a week. Delay peaks above the chart run off the top. The readout gives the exact values for a period.

Event marks show links going up, down or reconnecting, service starts, mode changes and server changes. The 7-day range marks only service starts, mode and server changes, since its lanes show each link’s changes. The service keeps 512 events, dropping the oldest link event first, and each range lists its latest 200.

The Slate 7 has no battery-backed clock. After a reboot, OpenWrt sets the clock to the newest file time under `/etc`, which is close to the last history write. When NTP corrects the clock by five seconds or more, LinkBond moves the records from the current run to the corrected time. Records saved before the restart keep their times.

The service keeps the records in memory, about 0.4 MB, and writes `/etc/linkbond/history.bin` every 15 minutes and when it stops. A power cut loses up to 15 minutes. The file is a versioned binary with a fixed 197 KB layout, compressed with gzip. It is written to a temporary file, synced and renamed. With two links it compresses to about 37 KB, about 3.5 MB of flash writes a day. With eight busy links the file reaches about 100 KB, about 10 MB a day. The file survives reboots and package upgrades because the package does not own it. A firmware upgrade does not keep it, like the rest of `/etc/linkbond`. If the file is damaged or from a newer version, the service logs one line and starts a new history.

The dashboard requests one range at a time with the authenticated `history` call. It reads `/var/run/linkbond-history-hour.json`, `-day.json` or `-week.json` from RAM, up to 512 KB. The service updates the hour every 10 seconds and the others every minute. The dashboard refreshes the selected range every 30 seconds. The Linux client keeps the same records in memory and writes them to `/run/linkbond/history-*.json` without a saved file.

To clear the history on the router, run `/etc/init.d/linkbond stop`, then `rm /etc/linkbond/history.bin` and `/etc/init.d/linkbond start`.

## Upgrade or remove LinkBond

Upgrade the server first. Version 1.5 negotiates `linkbond/4` for priorities and still accepts `linkbond/3` from earlier versions. A 1.5 client can use Primary and Never with an older server. It leaves Secondary and Backup links disconnected and displays an upgrade message because the older server cannot enforce those priorities on downloads.

Save `/etc/linkbond` separately on each device. Keep a copy of the previous binary on each server and the previous router package and `/etc/config/linkbond` on the router. Keep backups private.

- **Guided Linux installation:** Run `sh setup.sh server` or `sh setup.sh client` from the new download. Choose **Update from this copy and restart**. The installer preserves the keys. Use a saved release the same way to roll back. To stop automatic startup, choose **Disconnect and turn off automatic startup**.
- **Router:** Turn off LinkBond and wait for **Disconnected** to finish route cleanup. Run `sh setup.sh router` again. Reload the admin page. Check the server, devices and mode before switching it on. To install a saved older package over SSH, use `opkg install --force-downgrade /tmp/linkbond-previous.ipk`. To remove the app after disconnecting, run `opkg remove gl-sdk4-ui-linkbond`.
- **Manual Linux server (including 1.3):** Keep the existing unit, networking and credentials. From a verified download run `sudo install -m 755 linkbond-linux-amd64 /usr/local/bin/linkbond.next`, `sudo mv /usr/local/bin/linkbond.next /usr/local/bin/linkbond`, then `sudo systemctl restart linkbond`. Substitute `arm64` or `armv7` as needed. Restore the old executable the same way to roll back.
- **Remove a guided Linux installation:** Run `sudo systemctl disable --now linkbond`. Verify that `tunbond` is gone. Remove `/etc/systemd/system/linkbond.service`, `/usr/local/bin/linkbond` and, on a guided server, `/usr/local/libexec/linkbond-server-network`. Run `sudo systemctl daemon-reload`. Remove the port forward if retiring the server. Keep the pairing directory for a reinstall or remove it separately when retiring the identity.

## Manual pairing for managed networks

On a dedicated Linux server where you already manage forwarding, filtering and NAT, install the correct Linux binary as `/usr/local/bin/linkbond` (0755) and `linkbond.service` as `/etc/systemd/system/linkbond.service` (0644). The standalone unit leaves networking to you. The guided installer adds the network helper automatically. For a separate unprivileged container, pass through `/dev/net/tun`, enable IPv4 forwarding and provide NAT for `172.31.254.250` on the egress interface. `container.nft` is an example only for a dedicated `eth0` container managed from its host. Its default input policy blocks SSH.

For a new manual pairing only, run `linkbond keygen` as root on each device and exchange only `local.pem` over authenticated SSH. Save the other device’s certificate as `/etc/linkbond/peer.pem`. On the router put the server IPv4 address on one line in `/etc/linkbond/server`. On the server run `sudo systemctl daemon-reload` and `sudo systemctl enable --now linkbond`. Restart `/etc/init.d/linkbond` on the router with the app switched off.

To add an extra manual router profile, save that server’s public certificate as `/etc/linkbond/peers/home.pem`, give the server the same router certificate and add a matching entry to `/etc/linkbond/servers.json`. Keep existing entries. Profile IDs start with a lowercase letter and contain up to 32 lowercase letters, digits, underscores or hyphens. `vps` is reserved.

```json
{
  "home": {"label": "Home", "address": "203.0.113.22"}
}
```

Replace the example address, restart `/etc/init.d/linkbond` with the app off and choose the new server. For a server behind a gateway, verify the external port forward and the gateway’s NAT loopback if a client also connects from inside that network.
