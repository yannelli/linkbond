# DIY internet bonding: LinkBond vs. Speedify and OpenMPTCProuter

If you want to combine two internet connections on a **GL.iNet Slate 7** without flashing firmware, use LinkBond with a Linux server you control. For one Linux computer, install the client directly. If you just want backup internet and can tolerate reconnecting, try the router’s built-in failover first. It needs no server.

[Set up LinkBond](../README.md#how-do-i-set-it-up) · [Download the installer](https://github.com/yannelli/linkbond/releases/latest) · [Read the hardware test](../CONTRIBUTING.md#slate-7-upgrade-and-wi-fi-test)

## Which bonding option fits my setup?

| Option | When to choose it | What you set up |
| --- | --- | --- |
| **LinkBond** | You want to keep the Slate 7 admin panel or cover one Linux computer. | Install a Linux server and pair a router or Linux client with a ten-minute code. |
| [Speedify](https://speedify.com/features/channel-bonding/) | You prefer an app with a managed bonding service. | Connect the app to a Speed Server. [Speedify also offers dedicated and self-hosted options](https://speedify.com/). |
| [OpenMPTCProuter (OMR)](https://www.openmptcprouter.com/) | You want an OpenWrt-based router distribution built around Multipath TCP. | Install a supported router image and configure the corresponding server software. |
| [GL.iNet Multi-WAN](https://docs.gl-inet.com/router/en/4/interface_guide/multi-wan/) | You want backup internet or want to spread separate connections across providers. | Choose Failover or Load Balance in the stock admin panel. No remote server required. |
| [Linux Multipath TCP](https://www.mptcp.dev/) | You control both ends of a TCP connection and want to use the kernel’s multipath support directly. | Enable MPTCP at both ends and configure paths for applications that use it. |

## How does a self-hosted Speedify alternative work?

The server gives both links a common exit. For example, a laptop on your travel router’s Wi-Fi can use a wired connection and a tethered phone for the same transfer:

```text
                         ┌─ Ethernet ────┐
Laptop → GL.iNet Slate 7 ┤               ├→ Linux server → Website
                         └─ Phone on 5G ─┘
```

The laptop stays connected to the router. In Bonded mode, LinkBond divides traffic between the paths and puts packets back in order at the other end. In Redundant mode, it tries to send a copy on each active link and discards duplicates. The website sees the server’s public IPv4 address while either path works. The website needs no special software.

A second Wi-Fi connection to the same modem won’t protect you from an outage at that provider. For backup, use independent connections, such as fiber and a cellular plan. Check that your phone is using mobile data rather than the same Wi-Fi network.

## Can I keep cellular data in reserve like in Speedify?

Yes. With LinkBond 1.5, set broadband to **Primary** and cellular to **Backup** for outages, or **Secondary** for extra capacity when broadband is busy. Both settings keep a connection ready with small health checks. Set both links to Primary to use them together. See [LinkBond priorities](../README.md#how-do-i-set-link-priorities) and [Speedify’s connection settings](https://support.speedify.com/article/236-connection-settings).

## Is OpenMPTCProuter the same as MPTCP?

No. **Multipath TCP (MPTCP)** is a protocol that can carry one TCP connection over multiple paths. **OpenMPTCProuter** is a router distribution that uses it. LinkBond runs as an app. It opens an encrypted connection per usable link, requests MPTCP and can fall back to ordinary TCP. LinkBond decides which packets to split, repeat or retry across those connections.

### Can I use my existing OpenMPTCProuter VPS?

You need to install LinkBond on the server, too. Only a LinkBond server can issue the code that pairs your router or Linux computer. Use the guided installer on a dedicated Linux host. If you already manage the VPS routing and firewall rules, see [manual setup](operations.md#manual-pairing-for-managed-networks).

## Will bonding double my internet speed?

There’s no guarantee. In a [controlled LinkBond 1.3 test](../PERFORMANCE.md#two-simulated-wans), one download over two simulated 50 Mbps links reached 87.54 Mbps. Pairing a 100 Mbps link with a 22 Mbps link that had much more delay made little difference: the median was 89.47 Mbps, close to the 88.25 Mbps trial on the faster link alone. These tests did not compare Speedify or OpenMPTCProuter.

For a fair test at home, download the same large file on each link separately, then with both active in **Bonded** mode. Use the same server and compare elapsed time. On the Slate 7, **Internet connections** shows how much each link carries. **Live traffic** shows the combined rate without counting extra copies sent in Redundant mode.

## How can I tell if failover works?

1. On the Slate 7, open **Applications → LinkBond**. Confirm two connections show **Online**. Check the [public IPv4 address](https://ip.openmptcprouter.com) on a device using LinkBond.
2. Start a large test download. Disconnect one internet uplink while keeping the device connected to the router.
3. Check that the file keeps downloading and the public IPv4 address stays the same. Restore the uplink and check that it returns to **Online**.

A brief pause is possible. Losing both paths or changing servers can interrupt a session. LinkBond covers public IPv4 traffic; IPv6 and guest Wi-Fi use their usual routes. See [routing and fallback behavior](operations.md#routing-scope) and [measured outage results](../PERFORMANCE.md#outage-and-recovery).
