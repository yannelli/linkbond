#!/bin/sh
set -eu
cd "$(dirname "$0")"
log=$(mktemp)
trap 'rm -f "$log"' EXIT

stock_rules='0: from all lookup 255
1: from all iif lo lookup 16800
5270: from all lookup 52
32766: from all lookup 254'
all_dump='default via 192.168.1.1 dev eth0'
routes_dump=
app_dump=
stock_fw='jump accept_to_wan comment "!fw4: Accept forwards" # handle 21'
rules_dump=$stock_rules
fw_dump=$stock_fw

ip() {
    case "$*" in
        '-4 route get 192.168.8.222') echo '192.168.8.222 dev br-lan src 192.168.8.1 uid 0' ;;
        '-4 route get 192.168.8.1') echo 'local 192.168.8.1 dev lo src 192.168.8.1' ;;
        '-4 route get '*) echo "$4 via 192.168.1.1 dev eth0" ;;
        '-4 -N rule show') echo "$rules_dump" ;;
        '-4 -N route show table all') echo "$all_dump" ;;
        '-4 route show table 32080')
            if [ -z "$routes_dump" ]; then echo 'Dump terminated' >&2; return 2; fi
            echo "$routes_dump" ;;
        *) echo "ip $*" >> "$log" ;;
    esac
}

nft() {
    case "$*" in
        '-a list chain inet fw4 forward_lan') echo "$fw_dump" ;;
        '-y list table ip linkbond')
            if [ -z "$app_dump" ]; then echo 'Error: No such file or directory' >&2; return 1; fi
            echo "$app_dump" ;;
        '-f -') while IFS= read -r line; do [ -z "$line" ] || echo "$line" >> "$log"; done ;;
        *) echo "Unexpected nft command: $*" >&2; exit 1 ;;
    esac
}

# Only the shell functions above can run, even on a host with ip and nft installed.
policy() (
    : > "$log"
    export PATH=/dev/null
    . ./routes.sh
)

reject() {
    if policy "$@" 2>/dev/null; then echo "Unexpected success: $*" >&2; exit 1; fi
    [ ! -s "$log" ]
}

reject up '192.168.8.222; echo bad'
reject up 192.168.8.1
reject up 8.8.8.8
reject down extra
reject up '' unwanted
reject up '' autosocks extra
(rules_dump='32080: from all lookup 254'; reject up)
(rules_dump='100: from all lookup 32080'; reject up)
(routes_dump='default dev eth1 proto static'; reject up)
(all_dump='default dev eth1 table 32080 proto 4'; reject up)
(app_dump='table ip linkbond { chain foreign { } }'; reject down)
policy down
[ ! -s "$log" ]

policy up ''
for net in 10.0.0.0/8 100.64.0.0/10 169.254.0.0/16 192.168.0.0/16 224.0.0.0/3; do
    grep -Fxq "ip -4 route add throw $net table 32080 proto 231" "$log"
done
grep -Fxq 'ip -4 route add default dev tunbond table 32080 proto 231' "$log"
grep -Fxq 'ip -4 rule add pref 32080 oif tunbond table 32080 protocol 231' "$log"
grep -Fxq 'ip -4 rule add pref 32080 from all iif br-lan table 32080 protocol 231' "$log"
grep -Fxq 'add rule ip linkbond linkbond_nat oifname "tunbond" masquerade comment "linkbond-nat"' "$log"
[ "$(grep -c 'tcp option maxseg size set 1340' "$log")" -eq 2 ]

routes_dump="default dev tunbond proto 231 scope link
$(awk '/^ip -4 route add throw / {print "throw", $6, "proto 231"}' "$log")"
rules_dump="$stock_rules
32080: from all oif tunbond lookup 32080 proto 231
32080: from all iif br-lan lookup 32080 proto 231"
app_dump=$(awk 'sub(/^add rule ip linkbond [^ ]+ /, "")' "$log")
allow='iifname "br-lan" oifname "tunbond" meta nfproto ipv4 accept comment "linkbond-lan4"'
(fw_dump="$allow # handle 42"; policy up)
[ ! -s "$log" ]

# Public UDP to the Tailscale transport must return over the bond, including after fallback.
(
    fw_dump="$allow # handle 42"
    policy up '' tailscale
    grep -Fq 'iifname != "tunbond" meta l4proto udp socket mark & 0x00ff0000 == 0x00080000 ip saddr != {' "$log"
    grep -q '100.64.0.0/10.*192.168.0.0/16.*drop comment "linkbond-ts"' "$log"
    app_dump=$(awk 'sub(/^add rule ip linkbond [^ ]+ /, "")' "$log")
    policy up '' tailscale
    [ ! -s "$log" ]
    policy up ''
    grep -Fxq 'delete table ip linkbond' "$log"
    if grep -q 'linkbond-ts' "$log"; then exit 1; fi
)

(
    fw_dump="$allow # handle 42"
    policy up '' autosocks
    grep -Fq 'type nat hook prerouting priority -102;' "$log"
    grep -Fq 'iifname "br-lan" tcp dport != 53 ip daddr != {' "$log"
    grep -q '192.168.0.0/16.*fib daddr type unicast dnat to ip daddr' "$log"
    app_dump=$(awk 'sub(/^add rule ip linkbond [^ ]+ /, "")' "$log")
    policy up '' autosocks
    [ ! -s "$log" ]
    policy up 192.168.8.222 tailscale autosocks
    grep -Fq 'iifname "br-lan" ip saddr 192.168.8.222 tcp dport != 53 ip daddr != {' "$log"
    grep -Fq 'linkbond-ts' "$log"
    policy up ''
    grep -Fxq 'delete table ip linkbond' "$log"
    if grep -q 'linkbond-prefer' "$log"; then exit 1; fi
)

# A fw4 reload loses just the acceptance rule.
policy up
[ "$(wc -l < "$log")" -eq 1 ]
grep -Fxq "add rule inet fw4 forward_lan $allow" "$log"
fw_dump="$stock_fw
$allow # handle 43"
policy up 192.168.8.222
grep -Fq 'from 192.168.8.222 iif br-lan' "$log"
grep -Fq 'ip saddr 192.168.8.222 accept' "$log"
policy down
grep -Fxq 'delete rule inet fw4 forward_lan handle 43' "$log"
grep -Fxq 'delete table ip linkbond' "$log"
grep -Fxq 'ip -4 route flush table 32080 proto 231' "$log"
[ "$(grep -c '^ip -4 rule del pref 32080 .* table 32080 protocol 231$' "$log")" -eq 2 ]
