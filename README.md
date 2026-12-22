![LinkBond, multi-WAN for GL.iNet and Linux](docs/assets/linkbond.svg)

# LinkBond: DIY internet bonding for GL.iNet and Linux

LinkBond combines two or more internet connections through a Linux server you control. It’s a self-hosted alternative to Speedify and OpenMPTCProuter. Pair a GL.iNet Slate 7 or a Linux computer with your server using one code. The Slate 7 keeps its stock firmware.

For example, use hotel Wi-Fi and a phone’s cellular connection together. A single download can use both links. If the Wi-Fi drops, the download can continue over cellular with the same public IPv4 address.

[Download LinkBond](https://github.com/yannelli/linkbond/releases/latest) · [Guided setup](#how-do-i-set-it-up) · [Speed test](#how-do-i-compare-uplink-speeds) · [Compare alternatives](docs/speedify-openmptcprouter-alternatives.md) · [Modes](#which-mode-should-i-use) · [Link priorities](#how-do-i-set-link-priorities) · [Auto SOCKS](#can-a-tethered-link-use-auto-socks) · [Router VPNs](#can-i-run-a-router-vpn-over-linkbond) · [Troubleshooting](#troubleshooting) · [Changelog](CHANGELOG.md)

<p align="center"><img src="docs/assets/dashboard.png" width="960" alt="LinkBond dashboard with a day of delay and uptime history for two online connections"></p>

## What do I need?

- **One server.** Use a dedicated Linux VPS with a reachable IPv4 address or a Linux machine at home. A VPS is a computer you rent from a hosting provider. Pick one near you. The server provides the internet connection websites see.
- **One client.** Choose the router to cover every device on its main network or the devices, addresses and networks you select. Choose Linux to cover just that computer. A server pairs with one client. A router can save several servers and use one at a time.
- **A second connection** to combine links. You can set up and test with one.

| Device | Requirements |
| --- | --- |
| GL.iNet Slate 7 (GL-BE3600) | Router mode, GL.iNet 4.10.3, Multi-WAN, `opkg` and `fw4`. The package targets `aarch64_cortex-a53_neon-vfpv4`. |
| Linux server | Debian 12+ or Ubuntu 24.04+ with systemd, TUN, one IPv4 default route, `iproute2` and `nftables`. Allow incoming **TCP 65461**, and UDP 65461 for the faster [UDP data path](docs/operations.md#udp-data-path). |
| Linux client | The same Linux platforms with systemd, TUN and `iproute2`. Each connection needs a distinct IPv4 address and a default route. |
| Linux processors | x86-64 (Intel/AMD), ARM64 and ARMv7. The installer picks the binary automatically. |

See the [lab tests](PERFORMANCE.md#transport-and-failover-in-116) for speed, delay during a transfer and link failures on 150/50 Mbps links. Link speed, delay, packet loss and the server all affect the result. Choose **Hour**, **Day** or **7 days** above the traffic chart to see each link’s uptime, dropouts, delay and traffic, recorded by the router even while the page is closed. The dashboard previews use example data.

## How do I set it up?

On a Mac or Linux computer, [download `linkbond-1.16.0.tar.gz`](https://github.com/yannelli/linkbond/releases/download/v1.16.0/linkbond-1.16.0.tar.gz) and extract it. Open a terminal in the extracted folder and run:

```sh
sh setup.sh
```

1. Allow incoming TCP and UDP port **65461** on your server. Choose **4** to install on a remote server, or **1** if you’re on the server. Keep the window open when the code appears.
2. In a second terminal, run `sh setup.sh` again. Choose **3** to install on your Slate 7, or **2** if you’re on the Linux client.
3. Paste the code into **Applications → LinkBond** on the router or into the Linux client prompt. Start with **Balanced**.

The commands below open the same options directly. If you used the menu, skip to [Check the connection](#3-check-the-connection).

### 1. Prepare the server

In your hosting provider’s firewall, allow TCP and UDP port **65461**. At home, forward both to the server’s LAN address instead. Without UDP, LinkBond works over TCP alone but is much slower on links that lose packets. A home connection behind carrier NAT may need a VPS. Keep the router and server on different machines.

From a Mac or Linux computer, run:

```sh
sh setup.sh remote
```

Enter your server login, for example `alex@myserver.net`. SSH handles the password or key. If you already extracted the download on the server, run `sudo sh setup.sh server` there instead.

Check the suggested IPv4 address and confirm the install. If you use a home server, enter the address the router can reach from every connection. The wizard checks the machine, offers to install missing networking tools with apt and shows a **one-time code**. Keep that window open. The code expires in ten minutes.

### 2. Connect your router or Linux computer

**GL.iNet router:** Connect your computer to the router’s main Wi-Fi or LAN and open a second terminal in the extracted folder. Run:

```sh
sh setup.sh router
```

Enter the router address or press Enter for `192.168.8.1`. Use the router’s admin password when SSH asks. Reload the [admin panel](http://192.168.8.1/#/linkbond) and open **Applications → LinkBond**. Paste the code, choose **Pair server**, leave **Balanced (Auto)** selected and choose **Turn on LinkBond**. The default covers all devices on the main network. To cover only some, choose **Selected devices and networks** and tick them in the list.

<p align="center"><img src="docs/assets/setup.png" width="30%" alt="Step 1: paste the server pairing code"> <img src="docs/assets/devices.png" width="30%" alt="Step 2: choose Balanced and select devices"> <img src="docs/assets/test.png" width="30%" alt="Step 3: check the connection"></p>

**Linux computer:** Extract the same download on that computer. In its terminal, run:

```sh
sudo sh setup.sh client
```

Choose a mode, confirm the settings and paste the code. Use the arrow keys and Enter, or type the option number. On narrow terminals, enter the number at the prompt. The wizard tests internet access before enabling automatic startup.

### 3. Check the connection

On a router, choose **Test connection**. On Linux, run `sudo linkbond status`. Open [the IPv4 check](https://ip.openmptcprouter.com) on a connected device to check its actual exit. With a public VPS, the result should be the VPS address. A device with Ethernet and Wi-Fi may prefer another network.

LinkBond routes public IPv4 traffic. By default, local networks, IPv6 and guest Wi-Fi keep their usual routes. The Linux client also leaves SSH on port 22 and existing routes to specific networks alone. If all paths fail, LAN devices and the Linux client return to normal routing.

## How do I compare uplink speeds?

On a connected Slate 7, open **Applications → LinkBond → Speed test**. Leave **Each active link** selected, or choose one uplink to compare with LinkBond. Select **Start test**. The router opens four parallel HTTPS connections to Cloudflare to measure download and upload speeds. It tests each selected uplink on its own, including any required proxy, then the live tunnel. **Stop** finishes the current measurement and skips the rest.

<p align="center"><img src="docs/assets/speed-test.png" width="860" alt="Example download and upload results for Ethernet, tethering and the combined LinkBond tunnel"></p>

Compare the **LinkBond** row with your fastest individual link. Your current mode, priorities, server and other traffic affect the result. The test adapts to the connection speed, with enough data for about three seconds at 2.5 Gbps per direction. One uplink and the tunnel can use up to **4 GB** of test data. Two uplinks and the tunnel can use up to **6 GB**. Allow for overhead and extra copies. [How the test measures speed](docs/operations.md#speed-test)

## Which mode should I use?

| Mode | When to use it |
| --- | --- |
| **Balanced (Auto)** | Start here. It shares traffic for speed and sends extra copies when all paths stay poor. |
| **Bonded (Max Speed)** | Downloads and uploads. A slow second connection may contribute little or even reduce speed. |
| **Redundant** | Calls or remote sessions when reliability matters more than data usage. It tries to send every packet on each active link. A busy link can skip copies so the faster one can keep sending. |

On the router, open **Connection settings → General**, choose a mode and click **Apply**. **Apply** saves changes across all tabs and **Cancel** discards them.

To add another server, turn off LinkBond, choose **Add server** and use the new server’s code. To rename a paired server or update its IPv4 address, turn off LinkBond, select the server and choose **Edit server → Save server**. This saves that profile immediately and keeps its certificate. Click **Apply** to switch to the selected server. Switching servers reconnects the tunnel.

### Which transport should I choose?

In **General**, choose a bonding mode, then set its **Transport**. You can set all three modes before clicking **Apply**. The client controls both downloads and uploads. On Linux, run `sudo linkbond setup` and choose **Set transport by mode**.

- **Auto** uses UDP when available and adjusts the queue to the active mode. Start here.
- **TCP only** keeps traffic on TCP. Try it for Redundant if mobile downloads slow down over UDP.
- **UDP for speed** allows longer queues even when sending redundant copies. Bonded already uses this queue with Auto.
- **UDP for low latency** limits the queue during busy transfers. This can reduce download speed.

Changing the active transport reconnects the links. **Technical details** shows the policy each server accepted and the transport each link is using. Auto SOCKS links use TCP. [Compatibility and fallback](docs/operations.md#transport-by-mode)

## How do I set link priorities?

Keep both links on **Primary** for maximum speed. To save mobile data, set your broadband connection to **Primary** and your phone to **Secondary** for extra speed when needed, or **Backup** for outages only.

- **Slate 7:** Open **Applications → LinkBond → Connection settings → Link priorities**. Choose a priority for each link and click **Apply**.
- **Linux client:** Run `sudo linkbond setup`, choose **Set link priorities**, then select a link and its priority.

<p align="center"><img src="docs/assets/priorities.png" width="960" alt="Slate 7 settings with WAN on Primary, Second WAN on Secondary and Tethering on Backup"></p>

| Priority | When LinkBond uses the link |
| --- | --- |
| **Primary** (default) | Whenever available. Multiple primary links work together. |
| **Automatic** | Uses Secondary for recognized modem and tethering interfaces, Primary for others. For a phone hotspot over Wi-Fi, choose its priority yourself. |
| **Secondary** | Helps when the primary links are busy, slow or unavailable. |
| **Backup** | Takes over when no primary or secondary link works. |
| **Never** | Excludes the link from LinkBond, including health checks. |

**Standby** means a link is connected and ready. It still uses a small amount of data for health checks. Priorities apply to uploads, downloads and redundant copies. If the tunnel goes down, the device’s normal routing can use any link, including one set to Never.

[Upgrade the server first](docs/operations.md#upgrade-or-remove-linkbond). Secondary and Backup require 1.5 or later on both ends. [How priorities work](docs/operations.md#link-priorities)

## Can a tethered link use Auto SOCKS?

Yes. On the Slate 7, LinkBond 1.11 follows the WAN selected by [Auto SOCKS](https://github.com/yannelli/gl-inet-socks5) when that app is on. To require a proxy on a particular link, even when another WAN is the default:

1. Start the SOCKS5 proxy on the phone. In **VPN → Auto SOCKS**, save its port. Leave the address blank to use the phone’s gateway address, or enter its IPv4 address.
2. In **Applications → LinkBond → Connection settings → Link priorities**, check **Require Auto SOCKS** under **Tethering** and select **Apply**. You can leave the Auto SOCKS switch off when only LinkBond needs the proxy.
3. Look for **Auto SOCKS · TCP** under **Technical details**. If the proxy fails, LinkBond retries it on that link. Other working links can still carry traffic.

Each proxied link carries the encrypted tunnel over TCP through SOCKS5. Other links can use MPTCP. If every link fails, normal router fallback still applies. [Proxy selection, VPNs and troubleshooting](docs/operations.md#auto-socks)

## Can I run a router VPN over LinkBond?

Yes. In LinkBond 1.6 or later, open **Applications → LinkBond → Connection settings → Router VPN clients** on the Slate 7. Turn on **Tailscale**, **GL.iNet WireGuard clients** or both, then click **Apply**. Both switches start off. Configure the VPN and choose which devices use it in the router’s VPN settings.

LinkBond carries the selected router clients’ public IPv4 connections, regardless of the **Devices** setting. The VPN still chooses the exit node or peer. Local and private connections keep their usual routes.

- **Use normal WAN** (default): If the bond goes down, the VPN can reconnect over any WAN. IPv6 uses normal routing.
- **Block selected VPNs**: While LinkBond is enabled, block those clients’ public IPv4 connections during outages and their public IPv6 connections at all times. Turning off LinkBond removes the block.

An active GL.iNet WireGuard client pauses LinkBond unless you select WireGuard. An active OpenVPN client also pauses LinkBond. [How LinkBond detects VPN traffic and handles outages](docs/operations.md#router-vpn-clients)

## Common questions about internet bonding

### Can I combine home broadband and 5G for one download?

Yes. Connect both services as active internet connections on the router or Linux computer. In Bonded mode, LinkBond can split packets from one download across both. The slower link’s delay and the server’s bandwidth affect the result. [See tests with equal and mismatched links](PERFORMANCE.md#unequal-links-in-111).

### Which ISP is each connection using?

Starting in 1.8, **Internet connections** on the Slate 7 and `sudo linkbond status` on Linux show the network operator beside each online link’s priority when available. [How LinkBond looks up ISP names](docs/operations.md#isp-names)

### How much CPU does LinkBond use?

CPU use depends on packet size, speed and mode. Redundant mode sends copies over multiple links. Starting in 1.7, LinkBond reuses packet buffers, skips path comparisons with one WAN and checks router policy after network changes. [Compare idle CPU and CPU seconds per GB with and without VPNs](PERFORMANCE.md#cpu-use-in-17).

### Will my call stay connected if one internet connection drops?

If another link to the same server stays online, LinkBond keeps the same public IPv4 address. A call can continue, though you may hear a brief gap. With both links set to Primary, Redundant mode sends copies on both to reduce interruptions. If all links fail or you switch servers, you may need to reconnect.

### Do I need a subscription or a VPS?

LinkBond has no subscription fee. You need a reachable Linux server. You can use a machine at home or rent a VPS. Your hosting and data charges still apply, including cellular data used for extra copies.

### How is this different from multi-WAN load balancing?

Typical load balancing can send a video call over Wi-Fi and a file download over cellular. Bonding can use both links for that one download. [Compare LinkBond, Speedify, OpenMPTCProuter, Linux MPTCP and the Slate 7’s built-in options](docs/speedify-openmptcprouter-alternatives.md).

## Troubleshooting

**No code yet?** The server must run setup first. Check that it has a single IPv4 default route, can use `/dev/net/tun` and can receive TCP 65461. If the terminal closed before pairing, run `sudo linkbond setup` on the server again.

**Code expired or setup was interrupted?** Run server setup again. If the server already saved the client, choose **Retry an interrupted pairing with the same device**. Paste the new code on the original client. The private keys stay on their devices.

**Only one connection is online?** Open **Internet** on the router and confirm both connections work independently. On Linux check `ip -4 route show default`. A single connection still works. LinkBond retries missing paths.

**The tunnel connects but the internet test fails?** Check outbound access on the server and its firewall’s forwarding rules. The Linux wizard stops a failed first connection and keeps the pairing. After correcting the server, run `sudo linkbond setup` on the client and choose **Start now and at boot**.

**Upgrading an existing installation?** See [upgrades, backup and removal](docs/operations.md#upgrade-or-remove-linkbond). If you installed LinkBond manually on an OpenMPTCProuter server, use the manual upgrade steps.

[Build and test](CONTRIBUTING.md) · [Security](SECURITY.md) · [MIT license](LICENSE)

Independent project by Ryan Yannelli.
