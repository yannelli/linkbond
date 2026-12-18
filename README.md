![LinkBond, multi-WAN for GL.iNet and Linux](docs/assets/linkbond.svg)

# LinkBond

LinkBond lets a GL.iNet travel router or a Linux computer use several internet connections through one Linux server. For example, connect a router to hotel Wi-Fi and a phone hotspot. If the Wi-Fi drops, the hotspot can keep the same public IPv4 address through the server.

[Download LinkBond](https://github.com/yannelli/linkbond/releases/latest) · [Setup](#how-do-i-set-it-up) · [Modes](#which-mode-should-i-use) · [Troubleshooting](#troubleshooting) · [Changelog](CHANGELOG.md)

<p align="center"><img src="docs/assets/dashboard.png" width="960" alt="LinkBond dashboard showing live traffic, two online connections and Balanced mode with example data"></p>

## What do I need?

- **One server.** Use a dedicated Linux VPS with a reachable IPv4 address or a Linux machine at home. A VPS is a computer you rent from a hosting provider. Pick one near you. The server provides the internet connection websites see.
- **One client.** Choose the router to cover devices on its main network, or choose Linux to cover just that computer. A server pairs with one client. A router can save several servers and use one at a time.
- **A second connection** to combine links. You can set up and test with one.

| Device | Requirements |
| --- | --- |
| GL.iNet Slate 7 (GL-BE3600) | Router mode, GL.iNet 4.10.3, Multi-WAN, `opkg` and `fw4`. The package targets `aarch64_cortex-a53_neon-vfpv4`. |
| Linux server | Debian 12+ or Ubuntu 24.04+ with systemd, TUN, one IPv4 default route, `iproute2` and `nftables`. Allow incoming **TCP 65461**. |
| Linux client | The same Linux platforms with systemd, TUN and `iproute2`. Each connection needs a distinct IPv4 address and a default route. |
| Linux processors | x86-64 (Intel/AMD), ARM64 and ARMv7. The installer picks the binary automatically. |

We tested guided setup on Debian 13 ARM64 and ran the Linux tests on x86-64 and ARMv7 under emulation. The 1.4 router package still needs a physical Slate 7 test. The dashboard previews use example data. [Test coverage and hardware checks](CONTRIBUTING.md) · [Earlier transport benchmarks](PERFORMANCE.md)

## How do I set it up?

Download **`linkbond-1.4.0.tar.gz`** from [Releases](https://github.com/yannelli/linkbond/releases/latest). Extract it and open a terminal in the extracted folder. The file `START-HERE.txt` walks you through the menu. All the packages are inside. No compiler or GitHub sign-in on the server is needed.

### 1. Prepare the server

In your hosting provider’s firewall, allow TCP port **65461**. At home, forward that port to the server’s LAN address instead. A home connection behind carrier NAT may need a VPS. Keep the router and server on different machines.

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

Enter the router address or press Enter for `192.168.8.1`. Use the router’s admin password when SSH asks. Reload the [admin panel](http://192.168.8.1/#/linkbond) and open **Applications → LinkBond**. Paste the code, choose **Pair server**, leave **Balanced (Auto)** selected and choose **Turn on LinkBond**. The default covers all devices on the main network. To try one device first, select it from the list.

<p align="center"><img src="docs/assets/setup.png" width="30%" alt="Step 1: paste the server pairing code"> <img src="docs/assets/devices.png" width="30%" alt="Step 2: choose Balanced and select a laptop"> <img src="docs/assets/test.png" width="30%" alt="Step 3: check the connection"></p>

**Linux computer:** Extract the same download on that computer. In its terminal, run:

```sh
sudo sh setup.sh client
```

Choose a mode, confirm the settings and paste the code. Use the arrow keys and Enter, or type the option number. On narrow terminals, enter the number at the prompt. The wizard tests internet access before enabling automatic startup.

### 3. Check the connection

On a router, choose **Test connection**. On Linux, run `sudo linkbond status`. Open [the IPv4 check](https://ip.openmptcprouter.com) on a connected device to check its actual exit. With a public VPS, the result should be the VPS address. A device with Ethernet and Wi-Fi may prefer another network.

LinkBond routes public IPv4 traffic. Local networks, IPv6 and guest Wi-Fi keep their usual routes. The Linux client also leaves SSH on port 22 and existing routes to specific networks alone. LinkBond uses normal routing when no tunnel path works. It has no kill switch.

## Which mode should I use?

| Mode | When to use it |
| --- | --- |
| **Balanced (Auto)** | Start here. It shares traffic for speed and sends extra copies when all paths stay poor. |
| **Bonded (Max Speed)** | Downloads and uploads. A slow second connection may contribute little or even reduce speed. |
| **Redundant** | Calls or remote sessions when reliability matters more than data usage. It tries to send each packet on each connection. |

On the router, choose a mode and click **Apply**. To add another server, turn off LinkBond, choose **Add server** and use the new server’s code. Select the server and click **Apply** to switch. A server change reconnects the tunnel. A mode change keeps the current session.

On Linux, run `sudo linkbond setup` again to see status, switch modes or disconnect. [How routing, quality scores and fallback work](docs/operations.md)

## Troubleshooting

**No code yet?** The server must run setup first. Check that it has a single IPv4 default route, can use `/dev/net/tun` and can receive TCP 65461. If the terminal closed before pairing, run `sudo linkbond setup` on the server again.

**Code expired or setup was interrupted?** Run server setup again. If the server already saved the client, choose **Retry an interrupted pairing with the same device**. Paste the new code on the original client. The private keys stay on their devices.

**Only one connection is online?** Open **Internet** on the router and confirm both connections work independently. On Linux check `ip -4 route show default`. A single connection still works. LinkBond retries missing paths.

**The tunnel connects but the internet test fails?** Check outbound access on the server and its firewall’s forwarding rules. The Linux wizard stops a failed first connection and keeps the pairing. After correcting the server, run `sudo linkbond setup` on the client and choose **Start now and at boot**.

**Upgrading an existing installation?** See [upgrades, backup and removal](docs/operations.md#upgrade-or-remove-linkbond). If you installed LinkBond manually on an OpenMPTCProuter server, use the manual upgrade steps.

[Build and test](CONTRIBUTING.md) · [Security](SECURITY.md) · [MIT license](LICENSE)

Independent project by Ryan Yannelli.
