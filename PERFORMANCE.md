# LinkBond performance checks

## Transport and failover in 1.16

### Loaded failover and throughput

We compared the 1.15.0 and 1.16.0 ARM64 builds in the [Linux lab](#test-conditions). Two virtual WANs ran at 150/20 and 50/15 Mbps with round trips of 40 and 70 ms. We used four parallel TCP streams. The table shows medians of three runs per version, 1.15 → 1.16, with Auto transport. CPU is the combined process time on both ends per delivered GB. The jitter test added 8 and 15 ms of variation. Some trials shared a VM with other tests, so small differences can reflect scheduling.

| Scenario | Mbps | CPU s/GB | Loaded p95 ms |
| --- | ---: | ---: | ---: |
| Bonded download | 168.4 → 162.7 | 8.08 → 7.91 | 102 → 102 |
| Bonded upload | 29.9 → 29.9 | 19.26 → 20.02 | 105 → 110 |
| Bonded download with jitter | 155.2 → 148.0 | 7.91 → 7.80 | 117 → 111 |
| Bonded download at 80/110 ms | 153.5 → 150.1 | 7.95 → 7.97 | 143 → 158 |
| Redundant download | 130.3 → 129.9 | 9.56 → 9.25 | 84 → 80 |
| Bonded download with a cut, both Primary | 83.8 → 92.3 | 10.29 → 9.44 | 232 → 138 |
| Bonded download with a cut, second link on Backup | 80.6 → 79.5 | 9.24 → 8.84 | 232 → 196 |

Two seconds into each nine-second cut test, we dropped all traffic on the faster WAN for 3.5 seconds. We sent a ping every 20 ms and measured the longest interval between replies in each run. With two Primary links, the median gap fell from **315 to 72 ms** (1.16 range 68 to 122 ms). With Backup it fell from **435 to 184 ms** (128 to 217 ms). These are gaps in replies during a download. They do not measure how long every application paused.

On clean links, 1.16 traded some download speed for faster recovery. Median server TUN transmit drops went from 37 to 24 at 40/70 ms and from 99 to 1,014 at 80/110 ms. The counts cover a full transfer and include packets that TCP can retransmit.

The increase at 80/110 ms did not repeat in 20 more eight-second downloads. We rotated the order of four settings over five rounds. On Auto, median drops were 458 in 1.15 and 451 in 1.16, with speeds of 145.4 and 149.3 Mbps. On 1.16, UDP for low latency measured 435 drops and 143.7 Mbps. TCP only had the fewest drops (10) and lowest loaded p95 (113 ms versus 159 ms for Auto), at 141.7 Mbps. The range was wide: 1.16 Auto dropped 336 to 1,510 packets per run.

### Recovery and compatibility

All 142 lab cases completed, covering 156 measurements including separate uploads and downloads. Both paths were online at the end of every two-path tunnel test. With UDP blocked on the first WAN, the second kept using UDP. Downloads measured 142.9 Mbps with the block in place at startup and 122.7 Mbps with the block added during the transfer. Mixed 1.4 and 1.14 peers used TCP. A 1.15 peer used Auto for a speed request.

We also sent 40 MiB in each direction with two 1.16 peers and with 1.15 in each role. All six transfers matched their SHA-256 checksums after an 8.5-second outage on one WAN, with both paths back in the original session.

### Choosing a transport

On the 40/70 ms pair, Bonded with low latency measured 166.9 Mbps and 87 ms loaded p95, compared with 167.2 Mbps and 97 ms for speed. On the jittery pair, Redundant with UDP for speed measured 125.4 Mbps and 77 ms, compared with 92.3 Mbps and 222 ms for TCP only and 59.5 Mbps and 95 ms for UDP for low latency. Each result is the median of three downloads. The shorter queue can cost throughput without improving measured delay. [Compare transports on your links](README.md#which-transport-should-i-choose).

### Slate 7 on one mobile WAN

Only the T-Mobile hotspot had a route during this check. We selected an isolated LAN client and verified its public IPv4 exit on both servers. We switched the VPS connection between Bonded with UDP for speed, Redundant with TCP only and Balanced with UDP for low latency. All three kept the same session. Switching to the home server changed the exit. Both servers carried traffic over UDP and TCP.

In one four-stream HTTPS download comparison on the release build, the hotspot delivered 194 Mbps directly, 119 Mbps through the VPS and 147 Mbps through the home server, then 200 Mbps directly. Both tunnels used Bonded with UDP for speed. A separate VPS run measured 130 Mbps. The tunnel still cost speed on a single fast cellular connection. The tests used different exits and could reach different Cloudflare locations. We did not have a second physical WAN to measure aggregation or a live cut.

### Speed test calibration

In an isolated ARM64 Linux VM, the release binary used four concurrent HTTPS connections per direction to a local responder. With 1 ms delay each way, a 2.5 Gbps link measured 2.38 Gbps in each direction and a 25 Mbps link measured 23.6 Mbps down and 23.8 Mbps up. Both used the intended source address. These numbers check the test itself, not tunnel capacity.

## UDP data path in 1.15

Until 1.14 each path carried its data in one TCP connection, which stalls and cuts its rate on every lost packet. Between 1.15 peers the data travels in encrypted UDP datagrams, and LinkBond resends what is lost without cutting its rate for random loss. The [operations guide](docs/operations.md#udp-data-path) describes it.

### Slate 7 on AT&T and T-Mobile

A Slate 7 used AT&T through a phone with Auto SOCKS and T-Mobile through a Wi-Fi hotspot, with the server on a VPS. Only T-Mobile can use UDP here, because Auto SOCKS links stay on TCP. A test client in a network namespace on the router ran four connections for eight seconds. We switched UDP off and on at the server in alternating order, shown as off → on. The download rows are medians of eight runs, the upload rows of four. This was a build from shortly before the release. Later changes adjusted the jitter estimate, the batching of small datagrams and the fallback check.

| Mode | Direction | Mbps | Range, Mbps | Loaded p50 ms | Loaded p95 ms |
| --- | --- | ---: | ---: | ---: | ---: |
| Bonded | Down | 66.0 → 83.0 | 34–85 → 76–100 | 58 → 48 | 96 → 105 |
| Bonded | Up | 47.1 → 42.5 | 42–49 → 40–46 | 68 → 69 | 94 → 97 |
| Redundant | Down | 92.8 → 71.7 | 71–110 → 61–82 | 162 → 110 | 233 → 155 |
| Redundant | Up | 30.4 → 37.5 | 22–39 → 32–38 | 194 → 66 | 387 → 90 |

UDP made Bonded downloads faster and steadier, and kept delay lower in Redundant mode. Redundant downloads were about a fifth slower, because UDP keeps a shorter queue and a cell tower grants less airtime to a short queue. Starting in 1.16, [choose TCP only for Redundant](README.md#which-transport-should-i-choose) to compare speeds without disabling UDP for other modes.

With the release build, three seven-second downloads measured 62 to 95 Mbps in Bonded and 72 to 88 Mbps in Redundant mode, and uploads 33 to 44 and 32 to 34 Mbps. T-Mobile used directly reached about 220 Mbps in the same session, so a single fast mobile link is still much faster without the tunnel. AT&T alone delivered 10 to 25 Mbps. In six runs with T-Mobile cut for about 3.5 seconds and only pings in the tunnel, the longest gap was 53 to 125 ms in five and 637 ms in one. During a download the gap was 468 ms in Bonded and 208 ms in Redundant mode, one run each. Mobile networks change from minute to minute, so expect other numbers.

### Lab conditions

We used the lab from [1.12](#test-conditions) with the 1.14.0 and 1.15.0 ARM64 release builds in alternating order. Every value is the median of three runs with four iperf3 streams, shown as 1.14.0 → 1.15.0. Loaded delays come from tunnel pings during the transfer.

### Jitter and loss

Both links have the stated impairment in both directions. The jitter is 8 ms on the first link and 15 ms on the second. The bursts come from a Gilbert-Elliott model that loses about 1% of packets in clusters.

| 150/50 pair at 40/70 ms unless noted | Direction | Mbps | CPU s/GB | Loaded p50 ms | Loaded p95 ms |
| --- | --- | ---: | ---: | ---: | ---: |
| Jitter, Bonded | Down | 72.3 → 157.0 | 18.4 → 12.7 | 53 → 85 | 62 → 112 |
| Jitter, Bonded | Up | 23.9 → 28.6 | 48.9 → 46.5 | 68 → 90 | 78 → 111 |
| Jitter, Redundant | Down | 107.2 → 126.6 | 17.3 → 16.2 | 147 → 66 | 223 → 86 |
| 0.5% loss, Bonded | Down | 16.2 → 151.9 | 48.0 → 13.1 | 61 → 69 | 206 → 96 |
| 1% loss, Bonded | Down | 5.0 → 139.4 | 107.6 → 13.0 | 171 → 62 | 494 → 90 |
| Loss bursts, about 1%, Bonded | Down | 14.0 → 155.3 | 56.5 → 13.6 | 72 → 67 | 287 → 101 |
| 0.5% loss, Redundant | Down | 13.2 → 70.1 | 48.3 → 24.6 | 347 → 43 | 1234 → 58 |
| 0.5% loss, 100/130 ms, Bonded | Down | 2.3 → 96.6 | 152.6 → 16.1 | 154 → 105 | 787 → 163 |

### Clean links

| Links and mode | Direction | Mbps | CPU s/GB | Loaded p50 ms | Loaded p95 ms |
| --- | --- | ---: | ---: | ---: | ---: |
| 150/50, 40/70 ms, Bonded | Down | 163.7 → 170.4 | 12.3 → 12.9 | 64 → 78 | 67 → 98 |
| 150/50, 40/70 ms, Bonded | Up | 29.6 → 30.2 | 45.6 → 42.7 | 64 → 78 | 76 → 101 |
| 150/50, 40/70 ms, Balanced | Down | 167.2 → 170.6 | 14.0 → 13.7 | 66 → 78 | 67 → 103 |
| 150/50, 40/70 ms, Redundant | Down | 130.0 → 130.3 | 14.9 → 15.8 | 192 → 57 | 225 → 90 |
| 150/50, 40/70 ms, Redundant | Up | 17.4 → 17.4 | 60.3 → 74.0 | 261 → 69 | 507 → 100 |
| 150/50, 100/130 ms, Bonded | Down | 144.1 → 133.4 | 13.8 → 13.2 | 119 → 112 | 153 → 161 |
| 150/50, 100/130 ms, Redundant | Down | 121.0 → 121.5 | 15.4 → 16.2 | 194 → 110 | 226 → 158 |
| 120/120, 8 ms, Bonded | Down | 212.1 → 214.3 | 17.3 → 11.7 | 18 → 30 | 19 → 44 |
| 120/120, 8 ms, Bonded | Up | 212.5 → 213.7 | 15.6 → 12.7 | 18 → 28 | 19 → 44 |
| 22/4, Bonded | Down | 17.6 → 21.7 | 60.6 → 55.9 | 86 → 121 | 135 → 170 |
| 22/4, Bonded | Up | 35.5 → 34.0 | 35.0 → 31.4 | 95 → 105 | 105 → 141 |
| 500/300, 20/40 ms, Bonded | Down | 514.5 → 674.2 | 7.4 → 4.8 | 28 → 36 | 33 → 45 |
| 500/300, 20/40 ms, Bonded | Up | 129.4 → 129.9 | 19.7 → 17.3 | 34 → 48 | 41 → 59 |
| 1000/1000, 4 ms, Bonded | Down | 1766.0 → 1797.1 | 6.7 → 3.0 | 12 → 14 | 12 → 16 |
| 1000/1000, 4 ms, Bonded | Up | 1763.8 → 1793.8 | 6.4 → 3.3 | 12 → 15 | 12 → 18 |

In Bonded mode UDP lets a short queue stand, so on most clean links the median loaded delay is 2 to 14 ms higher and the 95th percentile up to 36 ms higher. On the 22/4 download the median rose by 35 ms. Redundant mode no longer delays other traffic for a large part of a second. The Bonded download at 100/130 ms was 7% slower and the 22/4 upload 4% slower. Redundant uploads used about a quarter more CPU per GB.

### Link failures in 1.15

Each run lasted nine seconds on the 150/50 pair at 40/70 ms, with tunnel pings every 20 ms. A late reply took over 250 ms. Up to two pings sent as a run ends count as lost.

| Event on the faster link, mode | Load | Mbps | Longest gap ms | Late replies | Lost pings |
| --- | --- | ---: | ---: | ---: | ---: |
| Cut for 3.5 s, Bonded | Idle |  | 62 → 36 | 0 → 0 | 2 → 2 |
| Cut for 3.5 s, Bonded | Download | 80.9 → 93.9 | 206 → 352 | 2 → 9 | 2 → 2 |
| Cut for 3.5 s, Redundant | Download | 82.4 → 78.2 | 488 → 204 | 177 → 1 | 10 → 3 |
| Cut for 3.5 s, Redundant, second link Secondary | Download | 82.5 → 77.2 | 265 → 256 | 89 → 12 | 7 → 2 |
| 30% loss and 150 ms more delay for 4 s, Bonded | Download | 66.4 → 69.4 | 214 → 158 | 2 → 0 | 2 → 2 |
| 30% loss and 150 ms more delay for 4 s, Redundant, second link Secondary | Download | 87.6 → 76.8 | 302 → 314 | 145 → 20 | 3 → 2 |
| Three cuts of 1 s, Bonded | Download | 69.8 → 75.3 | 208 → 248 | 3 → 6 | 2 → 2 |

With UDP blocked on the faster link from the start, a download measured 152.4 Mbps, and with UDP blocked two seconds into the transfer 121.8 Mbps. Both kept the session. A 1.14.0 or 1.4.0 peer in either role stayed on TCP. Two 40 MiB transfers completed through an 8.5-second cut with matching SHA-256 hashes between two 1.15.0 peers and with a 1.14.0 peer in either role.

## CPU and random loss in 1.14

### Combined writes to the tunnel device

The receiving end of the tunnel used to write each packet to the tunnel device with its own system call, the largest single cost in the CPU profile. Since 1.14 it opens the device with virtio-net headers and hands consecutive segments of one TCP connection to the kernel as one packet, as a network card's receive offload would. The kernel splits them again only where an interface needs it. Segments of one connection keep their order. A write covers the frames that one path had already received, so nothing waits for later packets. LinkBond checks at startup that the kernel accepts combined writes and otherwise writes each packet on its own.

We used the lab from [1.12](#test-conditions) with the 1.13.0 ARM64 build and a build that adds only the combined writes, in alternating order, three runs of six seconds with four iperf3 streams each. The whole-VM column counts all busy CPU time in the VM, including iperf3, netem and kernel work outside the two LinkBond processes, per GB delivered. Rates are median Mbps, shown as 1.13.0 → 1.14.

| Links and mode | Direction | Mbps | CPU s/GB, LinkBond | CPU s/GB, whole VM |
| --- | --- | ---: | ---: | ---: |
| 150/50, 40/70 ms, Bonded | Down | 159.5 → 161.6 | 11.06 → 9.49 | 23.6 → 20.3 |
|  | Up | 29.4 → 29.4 | 36.80 → 32.96 | 82.2 → 79.9 |
| 150/50, 100/130 ms, Bonded | Down | 124.1 → 136.8 | 12.04 → 11.07 | 25.7 → 22.1 |
| 150/50, 40/70 ms, Redundant | Down | 129.1 → 129.1 | 11.03 → 9.60 | 26.6 → 22.3 |
| 500/300, 20/40 ms, Bonded | Down | 504.9 → 591.6 | 7.84 → 7.42 | 11.9 → 11.2 |
|  | Up | 127.2 → 128.4 | 14.08 → 15.44 | 27.9 → 30.1 |
| 1000/1000, 4 ms, Bonded | Down | 1758.7 → 1758.9 | 7.35 → 6.69 | 9.0 → 7.9 |
|  | Up | 1757.8 → 1754.7 | 7.42 → 6.44 | 9.0 → 7.9 |
| 120/120, 8 ms, Bonded | Down | 211.6 → 211.4 | 10.71 → 11.10 | 17.7 → 18.7 |
|  | Up | 212.0 → 207.1 | 11.46 → 12.77 | 18.9 → 21.0 |
| 22/4, Bonded | Down | 17.6 → 21.3 | 39.42 → 38.46 | 112.5 → 116.9 |
|  | Up | 34.5 → 34.7 | 22.02 → 23.45 | 75.1 → 71.2 |

The same build varied by up to a third between rounds, for example 9.7 to 13.4 s/GB on the 120/120 download, so treat differences under about 10% as noise. Downloads at 150 Mbps and faster, where the receiver writes the most packets, used about a tenth less CPU per GB in both columns. The 22/4 pair showed no saving, and uploads on the 120/120 and 500/300 pairs used up to 11% more, inside the same noise. We did not measure the Slate 7, whose cores make each system call relatively more expensive.

The 1.14.0 release build, three runs against 1.13.0, measured 163.6 Mbps at 9.4 s/GB against 162.5 Mbps at 10.2 s/GB on the 150/50 download, and 129.3 Mbps at 9.3 s/GB against 127.0 Mbps at 10.4 s/GB in Redundant. Through the 4-second brownout, four runs each gave medians of 71.9 and 67.3 Mbps.

### Random loss

TCP treats every lost packet as congestion and cuts its sending rate. Each tunnel path is one TCP connection, so random loss on a WAN limits that path far more than it limits several connections sent directly. With the same random loss in both directions on both links of the 150/50 pair at 40/70 ms, one run each of four iperf3 downloads with 1.14 measured:

| Loss on each link | WAN 1 alone, direct | WAN 2 alone, direct | Bonded | Redundant |
| --- | ---: | ---: | ---: | ---: |
| 0.2% | 43.8 | 43.3 | 94.5 | 23.9 |
| 0.5% | 36.0 | 29.1 | 9.6 | 5.4 |
| 1% | 18.5 | 16.6 | 7.0 | 3.3 |

Above about 0.3% loss the tunnel is slower than one link used directly. Satellite links in motion and cellular links often lose that much. The [UDP data path](#udp-data-path-in-115) in 1.15 removes this limit.

### Measured and not shipped

- Letting a Secondary link carry traffic while a stalled Primary rests. Seven downloads each through a brownout measured 67.7 Mbps with 1.13.0 and 67.2 with the change. It halved late pings during a cut but lost 14% through repeated one-second cuts and put more traffic on the Secondary link.
- Two TCP connections per WAN. A clean download fell from 159 to 134 Mbps with more delay and CPU. With 1% loss it rose from 4.4 to 8.2 Mbps.
- CoDel on each WAN's own queue in Redundant mode, using each connection's rise in round trip time over its recent minimum as the queue delay. On clean links the loaded ping p50 fell from 176 to 55 ms at the same speed, but with 0.05% loss the download fell from 129 to 55 Mbps. A short queue exposes every TCP rate cut.

## Queues, ordering and failover in 1.13

Three things held 1.12 back in the lab. Packets waited in the kernel’s tunnel queue, which drops in bursts and puts a ping behind a download. The receiver kept one order for all connections, so every connection waited for one late packet. And outside Bonded mode, only a heartbeat that stayed silent for two seconds showed that a link had failed.

In 1.13 each sender queues packets per flow with CoDel and passes a new or low-rate flow ahead of a backlog. The receiver reads inner TCP sequence numbers and holds a packet only for an earlier packet of the same connection. Each end reads the kernel’s acknowledgment state for every tunnel connection and treats two round trips without progress as a stall. A stalled link hands all of its unconfirmed packets to another link. Low-rate flows travel on two links. The [operations guide](docs/operations.md#how-to-read-the-dashboard) has the limits and timers.

### Speed, delay and CPU

We used the lab from [1.12](#test-conditions) with the 1.12.1 and 1.13.0 ARM64 builds in alternating order and CUBIC as the host default. Each row is the median of three six-second runs with four iperf3 streams, shown as 1.12.1 → 1.13.0. The loaded delay comes from tunnel pings every 100 ms during the transfer. The idle round trip on the faster link is the first delay in each row, 70 ms on the 22/4 pair and 8 ms on the 120/120 pair.

| Links and mode | Direction | Mbps | CPU s/GB | Loaded p50 ms | Loaded p95 ms |
| --- | --- | ---: | ---: | ---: | ---: |
| 150/50, 40/70 ms, Bonded | Down | 140.32 → 161.13 | 10.36 → 9.10 | 82 → 65 | 121 → 67 |
|  | Up | 29.17 → 29.02 | 34.40 → 35.42 | 166 → 66 | 235 → 75 |
| 150/50, 100/130 ms, Bonded | Down | 80.39 → 123.37 | 13.29 → 10.92 | 116 → 107 | 199 → 135 |
|  | Up | 28.16 → 31.96 | 31.64 → 35.05 | 131 → 129 | 285 → 154 |
| 22/4, Bonded | Down | 20.62 → 20.62 | 38.15 → 38.78 | 193 → 110 | 340 → 121 |
|  | Up | 30.05 → 34.06 | 28.29 → 24.44 | 137 → 93 | 232 → 103 |
| 120/120, Bonded | Down | 204.99 → 211.62 | 8.84 → 10.46 | 39 → 18 | 47 → 19 |
|  | Up | 210.86 → 212.00 | 8.44 → 10.02 | 38 → 18 | 42 → 19 |
| 150/50, 40/70 ms, 0.05% loss, Bonded | Down | 103.45 → 128.97 | 11.08 → 10.07 | 82 → 56 | 178 → 109 |
| 150/50, 40/70 ms, Bonded, second link Secondary | Down | 147.31 → 158.67 | 9.62 → 10.84 | 95 → 62 | 120 → 67 |
| 150/50, 40/70 ms, Bonded, BBR inside the tunnel | Down | 157.62 → 156.93 | 11.33 → 11.98 | 106 → 66 | 123 → 68 |
| 150/50, 40/70 ms, Redundant | Down | 128.97 → 128.97 | 10.85 → 10.77 | 165 → 153 | 240 → 221 |

At 100/130 ms the three 1.13.0 downloads ranged from 111.14 to 129.32 Mbps and the 1.12.1 downloads from 50.85 to 88.25 Mbps. Redundant mode kept its delay under load, because each tunnel connection still fills its link’s own queue. CPU per GB rose by about a fifth on the 120/120 pair, where the flow queue and the per-connection ordering add work for every packet and speed did not change. Elsewhere it moved between 18% lower and 13% higher.

A 60 Mbit/s UDP stream lost 1.50% of its packets with 1.12.1 and 0.005% with 1.13.0. A 1 Mbit/s stream lost none with either.

### Link failures

Each run lasted nine seconds on the 150/50 pair at 40/70 ms, with tunnel pings every 20 ms. Two seconds in, the faster link changed as the first column says. The table shows 1.12.0 → 1.13.0 from one run each: the longest gap between ping replies, and the number of replies that took over 250 ms. The download columns come from a second run with four iperf3 streams.

| Event on the faster link | Mode | Idle: longest gap ms | Idle: late replies | Download: longest gap ms | Download: late replies | Download Mbps |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Cut in both directions for 3.5 s | Bonded | 158 → 44 | 0 → 0 | 213 → 212 | 18 → 3 | 79.0 → 79.8 |
|  | Balanced | 142 → 61 | 0 → 0 | 269 → 216 | 5 → 3 | 63.4 → 75.7 |
|  | Redundant | 36 → 37 | 0 → 0 | 575 → 427 | 292 → 179 | 56.4 → 82.4 |
|  | Bonded, second link Backup | 144 → 144 | 0 → 0 | 940 → 515 | 10 → 20 | 75.8 → 72.7 |
|  | Redundant, second link Backup | 1689 → 146 | 65 → 0 | 1531 → 386 | 222 → 163 | 47.5 → 84.5 |
| Cut from the server only for 3.5 s | Bonded | 180 → 61 | 0 → 0 | 250 → 214 | 11 → 1 | 63.0 → 78.5 |
|  | Balanced | 180 → 61 | 0 → 0 | 257 → 222 | 12 → 1 | 57.4 → 71.0 |
|  | Redundant | 36 → 39 | 0 → 0 | 588 → 468 | 263 → 114 | 56.4 → 83.9 |
|  | Bonded, second link Backup | 179 → 158 | 0 → 0 | 633 → 256 | 28 → 7 | 74.6 → 49.9 |
|  | Redundant, second link Backup | 1691 → 195 | 68 → 0 | 2331 → 367 | 113 → 160 | 36.6 → 79.3 |
| 30% loss and 150 ms more delay for 4 s | Bonded | 177 → 61 | 0 → 0 | 453 → 208 | 14 → 2 | 64.2 → 63.7 |
|  | Balanced | 160 → 62 | 0 → 0 | 279 → 199 | 20 → 2 | 66.1 → 57.9 |
|  | Redundant | 39 → 40 | 0 → 0 | 560 → 483 | 186 → 152 | 85.2 → 82.1 |
|  | Bonded, second link Backup | 163 → 141 | 5 → 0 | 712 → 304 | 36 → 27 | 72.9 → 23.4 |
|  | Redundant, second link Backup | 752 → 253 | 66 → 6 | 1447 → 368 | 79 → 139 | 75.1 → 28.2 |
| Three cuts of 1 s | Bonded | 161 → 60 | 0 → 0 | 358 → 219 | 21 → 3 | 49.7 → 72.2 |
|  | Balanced | 174 → 62 | 0 → 0 | 214 → 205 | 12 → 2 | 53.5 → 77.7 |
|  | Redundant | 37 → 51 | 0 → 0 | 598 → 622 | 191 → 102 | 67.6 → 73.3 |
|  | Bonded, second link Backup | 752 → 179 | 22 → 0 | 964 → 295 | 84 → 16 | 60.1 → 34.8 |
|  | Redundant, second link Backup | 1661 → 162 | 105 → 0 | 1577 → 502 | 172 → 65 | 72.0 → 59.1 |

Up to two pings sent as a run ends count as lost in both versions, so the table leaves lost pings out. Counting those, 1.13.0 lost at most 20 pings in a run and 1.12.0 at most 148.

Download speed through a brownout with a Backup link varied widely between runs in both versions. Three more downloads each gave medians of 57.0 → 65.1 Mbps in Bonded and 24.4 → 70.7 Mbps in Redundant.

With a transfer running, a failure still delays pings by 0.2 to 0.6 seconds while the surviving link takes over the stalled link’s packets and the transfer’s backlog. Redundant mode under a download still shows many late replies for the reason above.

### Mixed versions and integrity

A 1.13.0 server with a 1.12.1 client measured 138.40 and 29.22 Mbps down and up on the 150/50 pair, and a 1.12.1 server with a 1.13.0 client 155.19 and 29.62. With a 1.4.0 peer the same test passed in both roles. Two 40 MiB transfers, one in each direction, completed through an 8.5-second cut of one link with matching SHA-256 hashes, and both links rejoined the same session.

## BBR servers in 1.12.1

When a server used BBR as its system default, its tunnel connections carried a fraction of the link speed and the second link carried little or nothing. The likely cause is that LinkBond limits the data in flight on each path from the delivery rate it measures, and BBR paces a connection from the delivery rate it measures in turn, so each estimate keeps the other low. Since 1.12.1 each end sets CUBIC on its own tunnel connections and leaves the system default alone. It uses Reno if the kernel cannot provide CUBIC. `sysctl net.ipv4.tcp_congestion_control` shows a host's default.

We used the lab from [1.12](#test-conditions) with BBR as the default on both hosts, the 1.12.0 and 1.12.1 ARM64 builds, and four iperf3 streams for six seconds per direction. The inner connections also used BBR. Rates are median Mbps and the loaded p95 is from tunnel pings every 100 ms.

| Links | Direction | 1.12.0 | 1.12.1 server, 1.12.0 client | 1.12.1 | Loaded p95 ms, 1.12.0 → 1.12.1 | Trials |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 150/50, 40/70 ms | Down | 93.14 | 153.61 | 156.92 | 430 → 129 | 3 |
| | Up | 26.86 | 24.85 | 29.33 | 151 → 124 | 3 |
| 150/50, 100/130 ms | Down | 49.72 | 125.91 | 129.06 | 478 → 252 | 2 |
| | Up | 22.61 | 21.82 | 31.85 | 472 → 304 | 2 |

In a separate test only the tunnel connections used BBR and the inner connections used CUBIC. Two downloads per setting measured 33 and 55 Mbps at 40/70 ms and 7 and 10 Mbps at 100/130 ms. Two more downloads per setting with Reno on the tunnel connections measured 153 and 162 Mbps at 40/70 ms and 135 and 139 Mbps at 100/130 ms, on a later build. With CUBIC as the host default, 1.12.1 behaves like 1.12.0.

## Uneven links in 1.12

A 150 Mbps connection paired with a 50 Mbps connection can behave very differently in the two modes. In Redundant, 1.11 kept waiting for the slower link’s copy queue as long as its probes came back. In 1.12, once any link has accepted a packet, the others get one short wait when their queues fill. They keep taking copies whenever there is space. The tradeoff is fewer duplicate packets during a bulk transfer.

In Bonded, 1.11 gave a path the same score whether it was idle or had a full round trip of data in flight. That could leave the second path idle. When the highest measured rate times the shortest round trip exceeds 256 KiB, 1.12 factors in partial use as well. A path that can deliver more than 256 KiB per round trip can have up to another half round trip of data outstanding, capped at 512 KiB of extra credit. The smaller limits in [1.11](#unequal-links-in-111) still apply to low-rate paths.

### Test conditions

We used the released 1.11 ARM64 binary and the 1.12 ARM64 build on Debian 13, Linux 6.12.111. Each peer ran in a separate network namespace with two Primary connections. We used `tc netem` on each end of both virtual links, with TSO, GSO and GRO off. Each trial started a new session with fresh TCP metrics. The hosts used CUBIC unless noted. These controlled tests cannot establish the cause or speed of a particular drive.

The first WAN allowed 150 Mbps down and 20 Mbps up at 40 ms RTT. The second allowed 50 Mbps down and 15 Mbps up at 70 ms RTT. For the longer path we changed the delays to 100 and 130 ms and the first upload limit to 25 Mbps. Each result below is the median of three trials unless noted.

### Four-stream HTTPS downloads

We ran the dashboard’s `router-speed` command against an isolated HTTPS server, checked the source addresses and four connections per test, and measured the two links directly. The direct controls used the same speed test code. The two tunnel versions alternated order. Rates are Mbps.

| RTTs | Direct WAN 1 | Direct WAN 2 | Mode | 1.11 | 1.12 |
| --- | ---: | ---: | --- | ---: | ---: |
| 40/70 ms | 136.56 | 45.06 | Redundant | 49.12 | 126.64 |
| 40/70 ms | 136.56 | 45.06 | Bonded | 109.00 | 104.61 |
| 100/130 ms | 113.22 | 39.25 | Bonded | 55.82 | 45.81 |

Redundant no longer ran near the slower link’s rate in this test. The short Bonded measurements were slower in 1.12. At 100/130 ms the three downloads ranged from 28.50 to 70.25 Mbps in 1.11 and 45.46 to 62.81 Mbps in 1.12. These results do not show a consistent gain on high-delay paths.

We also ran four consecutive Bonded downloads on one session per version and delay setting. At 40/70 ms, the first download measured 103.70 → 94.07 Mbps and the median of the next three measured 142.31 → 133.20 Mbps. At 100/130 ms, the first measured 87.07 → 50.07 Mbps and the next three had a median of 82.61 → 86.45 Mbps. Starting a fresh tunnel for each comparison can give different results from repeating a test on an established connection.

### Throughput, CPU and recovery

We ran four parallel iperf3 streams for six seconds in each measured direction. The table shows 1.11 → 1.12. CPU includes the two LinkBond processes per decimal GB of delivered payload. The loaded p95 uses tunnel pings every 100 ms. For the controls, the slower pair ran at 22/25 and 4/18 Mbps with 70/100 ms RTTs, and the equal pair at 120/120 Mbps each with 8 ms RTTs.

| Links and mode | Direction | Mbps | CPU s/GB | Loaded p95 ms |
| --- | --- | ---: | ---: | ---: |
| 150/50, 40/70 ms, Bonded | Down | 143.11 → 151.85 | 10.71 → 9.62 | 101 → 120 |
| | Up | 29.60 → 29.33 | 24.55 → 22.89 | 237 → 235 |
| 150/50, 100/130 ms, Bonded | Down | 73.75 → 63.61 | 16.27 → 15.30 | 180 → 172 |
| 150/50, 40/70 ms, Redundant | Down | 47.01 → 128.27 | 20.99 → 8.32 | 215 → 238 |
| 22/4, Bonded | Down | 20.97 → 20.62 | 46.85 → 27.80 | 341 → 339 |
| | Up | 34.13 → 33.76 | 24.43 → 18.88 | 237 → 236 |
| 120/120, Bonded | Down | 209.52 → 209.54 | 10.39 → 10.05 | 41.9 → 41.9 |
| | Up | 211.09 → 210.38 | 9.10 → 9.26 | 41.5 → 41.8 |

On the longer path, the three Bonded runs in 1.12 ranged from 49.11 to 125.99 Mbps. The median number of server TUN transmit drops increased from 50 to 467. On the shorter path, a single test with 0.05% random loss on each virtual interface delivered 91.22 → 82.82 Mbps. Random losses differed between runs.

We tested increasing the server TUN queue from 500 to 1,024 packets in the lab. The larger queue reduced median TUN drops on the long path to zero and raised the short HTTPS medians to 128.45 and 73.39 Mbps. On the 40/70 ms links, the six-second Bonded download fell to 140.83 Mbps and loaded p95 rose to 155 ms. The release keeps the system queue length.

In a separate ten-second download we cut the faster WAN in both directions for 3.5 seconds. Every one-second interval delivered data, and the longest gap between ping replies fell from 404 to 355 ms. On two 35 Mbps links at 10 ms RTT, 1.12 completed a 40 MiB transfer in each direction through an 8.5-second outage. Both SHA-256 hashes matched and both links rejoined the same session.

## Unequal links in 1.11

A slow path could delay packets already delivered on a faster one. Version 1.10 estimated at least 1,024 bytes per millisecond even after measuring a lower rate. Its minimum 128 KiB queue allowance represents about 260 ms of data at 4 Mbps. The receiver normally waits up to 150 ms without progress for missing packets.

Version 1.11 uses each path’s measured delivery rate. It limits outstanding bytes when a path trails the lowest round-trip time by more than 20 ms or delivers less than half the fastest rate. The smaller allowance covers a round trip of data plus a receipt block, with a minimum of two 16 KiB blocks. A faster path can send ahead by half the delay difference, up to 75 ms. Each end schedules its own direction.

### Dashboard speed test

We ran the four-stream HTTPS measurement against a local responder in a Debian 13 ARM64 VM. The two virtual links had limits of 22/25 Mbps at 70 ms RTT and 4/18 Mbps at 100 ms RTT. We rotated the order of three comparisons and checked the source of each connection. Figures are medians of three runs, in Mbps.

| Path | 1.10 down | 1.11 down | 1.10 up | 1.11 up |
| --- | ---: | ---: | ---: | ---: |
| Faster link directly | 20.50 | 20.53 | 23.21 | 23.25 |
| Tunnel on faster link alone | 18.75 | 18.66 | 21.46 | 21.14 |
| Both links, Primary | 15.76 | 21.28 | 21.93 | 23.96 |

Both links carried traffic. The new bonded median beat the faster direct link by about 4% down and 3% up. One of the three bonded uploads was slower than the direct link. These virtual links do not predict the result on a phone or a Slate 7.

### Throughput, CPU and recovery

We ran the ARM64 client and server in separate network namespaces in a four-vCPU Debian 13 VM with Linux 6.12.111. We disabled TSO, GSO and GRO on both ends of each virtual link. Each trial used four parallel iperf3 streams for six seconds per direction, with tunnel pings every 100 ms. Each cell shows the median of three trials, 1.10 to 1.11. CPU seconds per decimal GB include both LinkBond processes and their child processes. The VMs shared a host with other work, so CPU results vary with load.

| Links (down/up Mbps, RTT) | Flow | Mbps | CPU s/GB | Loaded p95 ms |
| --- | --- | ---: | ---: | ---: |
| 22/25, 70 ms + 4/18, 100 ms | Download | 17.30 → 20.79 | 40.07 → 21.09 | 381 → 340 |
| | Upload | 31.08 → 32.96 | 27.37 → 20.57 | 247 → 237 |
| 100/70, 8 ms + 22/10, 90 ms | Download | 98.02 → 96.98 | 12.92 → 10.39 | 129 → 124 |
| | Upload | 62.99 → 68.91 | 16.77 → 10.33 | 163 → 137 |
| Two 120/120, 8 ms | Download | 209.71 → 211.43 | 9.35 → 9.05 | 42.1 → 41.7 |
| | Upload | 211.94 → 211.05 | 8.99 → 8.38 | 41.9 → 41.9 |

The largest delay difference cost about 1% in download speed and gained about 9% on upload. In a separate ten-second test on equal links, we dropped all packets on one link for 3.4 seconds. Every one-second interval delivered data in both versions. The longest gap between ping replies changed from 226 to 170 ms during download and from 150 to 154 ms during upload.

We also sent a 40 MiB file in each direction on two 25 Mbps links with 10 ms RTT. We dropped all traffic on the first link for 8.5 seconds during each transfer. Both finished with matching SHA-256 checksums, the original session and both paths online.

## CPU use in 1.7

December 18, 2026. These tests compare local 1.6.0 and 1.7.0 ARM64 builds in two Debian 13 VMs. Each VM had two virtual CPUs and ran Linux 6.12.111. The endpoints and traffic generators shared the CPUs. These measurements do not predict the speed of a Slate 7, a physical WAN or a VPS.

We recorded each LinkBond process’s user and system time, including child processes it waited for (`/proc/PID/stat`, fields 14 to 17, 100 ticks per second). We divided that time by the decimal GB delivered to the TCP receiver. Lower is better. We measured the whole transfer without subtracting baseline CPU use. The counters exclude separate processes such as iperf3 and Tailscale. Both endpoints used TLS and MPTCP. We used the [Go build profile](CONTRIBUTING.md#go-build-profile) for 1.7. The measured builds had no profiling code.

### Idle router

The router VM used one virtual WAN, real Linux routing and nftables, and simulated GL.iNet settings and Multi-WAN status. Both samples included a periodic routing check. There were no test transfers or pings during the idle samples.

| Router configuration | Time | 1.6, % of one core | 1.7, % of one core | CPU ticks, 1.6 to 1.7 |
| --- | ---: | ---: | ---: | ---: |
| No VPN clients | 34 s | 0.618% | 0.059% | 21 to 2 |
| WireGuard and Tailscale connected | 32 s | 0.906% | 0.437% | 29 to 14 |

The router skips full routing checks between [network changes and periodic checks](docs/operations.md#routing-scope). A single timer handles short delivery receipts and checks for stalled packets while the bond has work pending. Previously every writer woke up 50 times per second even at idle. One tick is about 0.03 percentage points in these samples.

### Linux client and server

The other VM ran both peers in separate network namespaces. Each virtual WAN ran at 120 Mbps with 4 ms of added delay each way, except for the uncapped test with no added delay. We disabled TSO, GSO and GRO on both ends. We ran three six-second iperf3 transfers per direction with one TCP stream in Bonded mode and measured tunnel ping every 100 ms. The table shows medians of the individual trials, 1.6 to 1.7. Each combined CPU figure adds both ends before taking the median.

| WANs | Flow | Mbps | Client s/GB | Server s/GB | Combined s/GB | Loaded p95 ms |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| One, uncapped | Upload | 3,486 → 4,775 | 1.79 → 1.18 | 1.47 → 1.16 | 3.26 → 2.33 | 2.21 → 1.61 |
| One, uncapped | Download | 3,388 → 4,397 | 1.53 → 1.25 | 1.81 → 1.28 | 3.35 → 2.53 | 1.90 → 1.45 |
| One, capped | Upload | 105.9 → 106.0 | 4.99 → 4.49 | 5.37 → 4.99 | 10.36 → 9.60 | 65.5 → 63.8 |
| One, capped | Download | 105.7 → 106.1 | 6.05 → 5.15 | 5.30 → 4.15 | 11.35 → 9.19 | 66.3 → 65.0 |
| Two, capped | Upload | 209.1 → 208.0 | 3.68 → 4.20 | 3.93 → 4.64 | 7.61 → 8.84 | 42.5 → 40.5 |
| Two, capped | Download | 211.3 → 208.8 | 4.11 → 3.87 | 3.42 → 3.23 | 7.53 → 7.10 | 41.0 → 41.3 |

The uncapped VM used about 80% of its available CPU. Median combined CPU per GB fell 28% on upload and 24% on download. Dividing total CPU seconds by all delivered bytes gave smaller reductions of 22% and 19%. TCP retransmissions increased from 101 to 127 per GB on upload and from 77 to 98 per GB on download. These matched the TUN transmit queue drops in those runs. All pings returned during the six-second trials.

The short capped trials varied. One 1.6 single-WAN download ran at 55 Mbps. Two-WAN upload CPU rose 16% by median, but dividing total time by all delivered bytes gave 9.31 to 8.62 s/GB. Two-WAN download showed the opposite pattern, with an aggregate of 7.72 to 8.60 s/GB.

### Longer two-WAN comparison

We repeated the two-WAN tests with 15-second transfers in each direction, twice per build. The first series ran in the order 1.6, 1.7, 1.7, 1.6 while the VPN VM was also testing. After shutting down that VM we reversed the order. The table uses both endpoints’ total CPU seconds divided by all GB delivered in each series. Throughput is the mean across uploads and downloads.

| Host conditions | Mbps, 1.6 to 1.7 | Upload s/GB | Download s/GB | Overall s/GB | Change |
| --- | ---: | ---: | ---: | ---: | ---: |
| Concurrent VPN lab | 212.2 → 211.0 | 9.39 → 14.13 | 12.17 → 14.60 | 10.78 → 14.36 | +33% |
| Only the transport VM | 212.8 → 212.7 | 8.76 → 8.85 | 10.62 → 8.45 | 9.69 → 8.65 | −11% |

The slowdown did not repeat in isolation. Both host load and run order changed, so these tests cannot identify the cause or establish a consistent two-WAN CPU gain. The isolated 1.7 series had 252 TCP retries versus 190 on 1.6, with no ping losses. Check both physical WANs before relying on a CPU improvement under load.

### Router VPNs

The router VM ran Linux WireGuard at MTU 1312 and Tailscale 1.92.5 with a private Headscale server. Both VPNs were selected. We ran three seven-second transfers per direction over each VPN separately. The peer reported the LinkBond server’s address for both direct UDP connections. The table shows medians, 1.6 to 1.7. The 100 Mbps limit applied to iperf3 traffic.

| VPN | Flow | Mbps | Router s/GB | Server s/GB | Combined s/GB |
| --- | --- | ---: | ---: | ---: | ---: |
| WireGuard, capped | Upload | 100 → 100 | 5.14 → 2.51 | 5.37 → 3.31 | 10.51 → 5.82 |
| WireGuard, capped | Download | 100 → 100 | 4.91 → 2.63 | 4.00 → 2.06 | 8.91 → 4.68 |
| Tailscale, capped | Upload | 100 → 100 | 3.20 → 2.40 | 3.08 → 2.97 | 6.28 → 5.37 |
| Tailscale, capped | Download | 100 → 100 | 3.54 → 2.86 | 2.97 → 2.40 | 6.51 → 5.25 |
| WireGuard, uncapped | Upload | 1,090 → 1,473 | 2.52 → 1.50 | 3.10 → 2.29 | 5.62 → 3.79 |
| WireGuard, uncapped | Download | 1,296 → 1,480 | 2.37 → 2.08 | 2.06 → 1.56 | 4.43 → 3.64 |
| Tailscale, uncapped | Upload | 962 → 1,057 | 2.24 → 1.59 | 2.29 → 2.09 | 4.54 → 3.67 |
| Tailscale, uncapped | Download | 952 → 942 | 2.27 → 2.27 | 2.25 → 1.92 | 4.51 → 4.18 |

All 3,305 VPN pings returned. There were no TUN drops at 100 Mbps. Uncapped Tailscale download had 406 TCP retries across the 1.6 trials and 1,019 on 1.7. The first uncapped VPN trial was slower on 1.7 in all four cases. Later trials changed the medians substantially. The host ran both VMs during part of the comparison, and the short trials varied too much to predict hardware gains.

### Recovery and compatibility

On two 30 Mbps virtual WANs, we dropped all packets on one link in both directions for 8.5 seconds. Each 80 MiB TCP transfer continued on the other WAN and used both after recovery. The longest gap between reads was 232 ms up and 228 ms down on 1.7, compared with about 228 ms each way on 1.6. All SHA-256 digests matched. We also verified [mixed versions and router policy recovery](CONTRIBUTING.md#transport-and-routing-checks-for-17).

### Packet processing

A separate in-memory benchmark on an Apple M5 used Go 1.27.3 and five samples per case. Sending a 1,380-byte packet on one path took a median 344 ns in 1.6 and 131 ns in 1.7. The benchmark reported 1,408 allocated bytes per send in 1.6 and zero after warmup in 1.7. Processing a reversed pair of full-size packets went from four allocations to zero. These checks exclude kernel and TLS costs. Go can discard pooled buffers and allocate new ones.

## LinkBond 1.3

December 18, 2026. Version 1.3 improved throughput and reduced latency on the tested router. It also recovered faster when one simulated WAN stopped carrying traffic. Plain Linux MPTCP delivered more data on healthy mismatched paths.

## GL-BE3600 to VPS

Only WAN 2 had carrier. The test used a separate temporary TUN interface, the existing pairing, TLS 1.3 and a verified MPTCP socket. Both peers ran the same transport revision for each test. The regular LinkBond session stayed connected. This measures the router-to-server path, without a Wi-Fi client, public download site or second physical WAN.

| Measurement | 1.2.0-2 | 1.3 | Change |
| --- | ---: | ---: | ---: |
| Download | 134.21 Mbps | 155.41 Mbps | +15.8% |
| Upload | 252.85 Mbps | 307.92 Mbps | +21.8% |
| Median tunnel ping during transfers | 25.0 ms | 14.9 ms | −40% |
| 95th percentile tunnel ping | 57.6 ms | 29.0 ms | −50% |
| Router TUN transmit drops | 5,736 | 1,111 | −81% |

These are medians of three single-stream iperf3 transfers per direction, five seconds measured after one second of warmup, with 0.6 seconds between tests. Each version had 36 ping samples across both directions. Drops are the total increase in `tx_dropped` over each series. They measure kernel queue pressure, not loss at the application. One earlier series ended when an iperf3 invocation exited before the server accepted it. The table uses the complete, matched rerun of both versions. The cause of that failed invocation was not established.

The hardware harness ran Bonded directly. It used separate test addresses, a source-restricted test port and a test entry point. A subsequent change to the Redundant backup wait applies only to copies, outside the measured Bonded path. The final release package was built and checked separately.

## Installed release check

On December 18, 2026, both servers and the GL-BE3600 received 1.3.0-1. Each running executable matched its release artifact. The first router upgrade stopped during 1.2 route cleanup. After confirming that the tunnel and its rules were gone, a normal install succeeded. The router configuration, pairing files and server units matched their original checksums.

With Balanced selected, a Wi-Fi client downloaded the same 20,575,020-byte archive through Home and the VPS. Both downloads matched the direct Ethernet copy byte for byte. Each tunnel received over 21 MB, and neither reconnected during its transfer. Router and client public IPv4 checks matched the selected server. Home used the UDM Pro’s hairpin route. Only WAN 2 had carrier, so this check covered each exit separately on one physical WAN. The router finished on the VPS in Balanced mode.

## Two simulated WANs

The Linux 6.12 lab used two network namespaces in a two-core ARM64 VM, per-direction `tc netem` limits and delay on veth interfaces, and disabled TSO, GSO and GRO. Each trial used fresh connections. LinkBond used real TUN, TLS and MPTCP. The plain comparison ran iperf3 under `mptcpize` without tunnel encryption. Socket inspection verified two subflows on the plain MPTCP data connection and one per LinkBond WAN socket.

For the mismatched pair, WAN 1 was 100/70 Mbps at 8 ms RTT and WAN 2 was 22/10 Mbps at 90 ms RTT. Results are medians of three six-second, single-stream tests per direction. Latency is the median of the per-run 95th percentiles, measured through the tunnel every 100 ms. Plain MPTCP pings used WAN 1 directly and are not comparable.

| Transport | Download | Upload | Loaded p95, down / up |
| --- | ---: | ---: | ---: |
| LinkBond 1.2 Bonded | 78.98 Mbps | 48.38 Mbps | 143 / 252 ms |
| LinkBond 1.3 Bonded | 89.47 Mbps | 57.76 Mbps | 126 / 181 ms |
| Plain kernel MPTCP | 111.66 Mbps | 73.01 Mbps | n/a |

A single 1.3 trial on WAN 1 alone reached 88.25/61.60 Mbps. Adding a slower WAN did not improve every workload. On two equal 50 Mbps links at 15 ms RTT, one healthy trial reached 87.54/86.81 Mbps with 1.3 versus 86.84/85.16 Mbps with 1.2.

In Redundant mode the mismatched pair delivered 30.93 Mbps down versus 28.84 Mbps previously. Loaded p95 was 260 versus 259 ms. Median skipped copies rose from 2,644 to 3,054 and TCP retransmissions rose from 4 to 29. A faster prototype skipped over 31,000 copies. The release keeps the longer wait for responsive backups.

## Outage and recovery

On the two equal links, both directions of WAN 1 changed to 100% loss three seconds into a nine-second download. The table reports medians of three trials. The first-second figure is the iperf3 interval from second 3 to 4. Retransmissions refer to the tested TCP stream, not outer tunnel packets.

| Transport | First second after cut | Full transfer | Retransmissions |
| --- | ---: | ---: | ---: |
| LinkBond 1.2 Bonded | 38.79 Mbps | 57.32 Mbps | 758 |
| LinkBond 1.3 Bonded | 46.10 Mbps | 57.67 Mbps | 45 |
| Plain kernel MPTCP | 7.30 Mbps | 55.10 Mbps | 4 |

The outage trials measured 208 ms versus 126 ms for loaded p95 through the old and new tunnels. The plain comparison tests a different transport layer, so its retransmission count does not measure the same work as an inner TCP stream.

## Sudden delay

A separate test sent 18 MiB of random data over one TCP connection through the same two equal links. Two seconds in, the lab changed server egress delay to 550 ms on one or both WANs for eight seconds. Each test ran three times per build in Bonded mode to isolate the transport from the automatic mode switch. The receiver checked the byte count and SHA-256 hash. The stall measurement is the longest gap between reads in each run.

| Affected WANs | Median longest stall, 1.2 → 1.3 | Median completion time, 1.2 → 1.3 |
| --- | ---: | ---: |
| One | 356 → 84 ms | 16.60 → 14.70 s |
| Both | 552 → 548 ms | 18.25 → 20.59 s |

All 12 files matched and neither path reconnected. When both WANs slowed, the median transfer took longer in 1.3. Version 1.2 also stayed online in the lab, so the tests do not establish whether the previous reconnects on the physical Home path are resolved.

## What changed

- The TLS writer combines frames that are already queued, up to 16 KiB. It does not wait to fill a record.
- Each direction uses each WAN’s receipt rate, base RTT and outstanding bytes to limit queues and estimate arrival time. Traffic that would fail the peer’s address filter no longer consumes a sequence number and forces the receiver to wait for a missing packet.
- Each WAN can retain the most recent 512 striped frames for a single retry. Cumulative byte receipts release frames. If a path stops making progress, a different writer can resend unconfirmed frames using the original sequence numbers. Late originals are discarded. A short cooldown keeps delayed receipts from immediately pulling traffic back to the troubled path.

These tests do not establish performance against commercial bonding products. Repeat the comparisons on both physical WANs when the primary port has carrier. Keep the router, server, mode, test duration and traffic source the same between versions.
