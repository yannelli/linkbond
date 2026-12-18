# LinkBond 1.3 performance checks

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
