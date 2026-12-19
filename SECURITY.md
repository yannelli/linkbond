# Reporting a security issue

Contact the maintainer privately through the [GitHub profile](https://github.com/yannelli). Include the version, device, firmware or distribution and a small example using test addresses. Omit passwords, SSH credentials, pairing codes, private keys, session IDs and raw configuration exports.

A pairing code lets one device register with a waiting server. Share it only with that device. Close the waiting server terminal to invalidate an unused code. Private keys stay in `/etc/linkbond/key.pem` on each device. Back up each device separately.

A paired client can use the server’s public IPv4 connection. The tunnel encrypts traffic between the client and the server. When all paths fail, the client resumes native routing by default. The optional [router VPN block](docs/operations.md#router-vpn-clients) applies only to selected VPN connections while LinkBond is enabled. See [routing scope](docs/operations.md) before choosing which devices to connect.
