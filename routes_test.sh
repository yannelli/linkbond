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
        '-4 route get 192.168.8.1') echo 'local 192.168.8.1 dev lo src 192.168.8.1' ;;
        '-4 route get 192.168.8.255') echo 'broadcast 192.168.8.255 dev br-lan src 192.168.8.1' ;;
        '-4 route get 192.168.8.'*) echo "$4 dev br-lan src 192.168.8.1 uid 0" ;;
        '-4 -o addr show dev br-lan')
            printf '%s\n' '5: br-lan    inet 192.168.8.1/24 brd 192.168.8.255 scope global br-lan\       valid_lft forever preferred_lft forever' ;;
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
grep -Fxq 'ip -4 rule add pref 32080 from 0.0.0.0/1 iif br-lan table 32080 protocol 231' "$log"
grep -Fxq 'ip -4 rule add pref 32080 from 128.0.0.0/1 iif br-lan table 32080 protocol 231' "$log"
grep -Fxq 'add rule ip linkbond linkbond_nat oifname "tunbond" masquerade comment "linkbond-nat"' "$log"
[ "$(grep -c 'tcp option maxseg size set 1300' "$log")" -eq 2 ]

routes_dump="default dev tunbond proto 231 scope link
$(awk '/^ip -4 route add throw / {print "throw", $6, "proto 231"}' "$log")"
rules_dump="$stock_rules
32080: from all oif tunbond lookup 32080 proto 231
32080: from 0.0.0.0/1 iif br-lan lookup 32080 proto 231
32080: from 128.0.0.0/1 iif br-lan lookup 32080 proto 231"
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

# An upgrade replaces the clamp of earlier versions.
(
    fw_dump="$allow # handle 42"
    app_dump=$(printf '%s\n' "$app_dump" | sed 's/size set 1300/size set 1340/')
    policy up
    grep -Fxq 'delete table ip linkbond' "$log"
    [ "$(grep -c 'tcp option maxseg size set 1300' "$log")" -eq 2 ]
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
[ "$(grep -c '^ip -4 rule del pref 32080 from [0-9.]*/1 iif br-lan' "$log")" -eq 2 ]
policy down
grep -Fxq 'delete rule inet fw4 forward_lan handle 43' "$log"
grep -Fxq 'delete table ip linkbond' "$log"
grep -Fxq 'ip -4 route flush table 32080 proto 231' "$log"
[ "$(grep -c '^ip -4 rule del pref 32080 .* table 32080 protocol 231$' "$log")" -eq 3 ]

# A 1.12 rule for all devices goes first when changing and last when stopping.
(
    rules_dump="$stock_rules
32080: from all oif tunbond lookup 32080 proto 231
32080: from all iif br-lan lookup 32080 proto 231"
    fw_dump="$allow # handle 42"
    policy up
    [ "$(head -n 1 "$log")" = 'ip -4 rule del pref 32080 from all iif br-lan table 32080 protocol 231' ]
    [ "$(grep -c '^ip -4 rule add pref 32080 from [0-9.]*/1 iif br-lan' "$log")" -eq 2 ]
    rules_dump="$rules_dump
32080: from 192.168.8.222 iif br-lan lookup 32080 proto 231"
    policy down
    [ "$(sed -n 1p "$log")" = 'ip -4 rule del pref 32080 from 192.168.8.222 iif br-lan table 32080 protocol 231' ]
    [ "$(sed -n 2p "$log")" = 'ip -4 rule del pref 32080 from all iif br-lan table 32080 protocol 231' ]
)

# Lists install one policy and one acceptance rule per entry, all after validation.
for list in '192.168.8.0/24/1' '192.168.8.10/' '/24' '192.168.8.*' '192.168.8.10,192.168.8.11' \
    192.168.8.010 192.168.8.256 192.168.8.10/32 192.168.8.65/26 192.168.8.0/0 0.0.0.0/0 224.0.0.0/4 \
    127.0.0.0/8 10.0.0.0/8 192.168.0.0/16 192.168.8.255 '192.168.8.10 192.168.8.10' \
    '192.168.8.0/25 192.168.8.10' '192.168.8.64/26 192.168.8.0/24' '192.168.8.10 8.8.8.8'; do
    reject up "$list"
done
max=
for i in $(seq 2 65); do max="$max 192.168.8.$i"; done
reject up "$max 192.168.8.66"

# Rebuild the dumps that the logged commands would produce.
adopt() {
    rules_dump="$stock_rules
$(sed -n 's/^ip -4 rule add pref 32080 \(.*\) table 32080 protocol 231$/32080: \1 lookup 32080 proto 231/p' "$log" | sed 's/^32080: oif/32080: from all oif/')"
    fw_dump=$(awk 'sub(/^add rule inet fw4 forward_lan /, "") {print $0 " # handle " 100 + ++n}' "$log")
    app_dump=$(awk 'sub(/^add rule ip linkbond [^ ]+ /, "")' "$log")
    routes_dump="default dev tunbond proto 231 scope link
$(awk '/^ip -4 route add throw / {print "throw", $6, "proto 231"}' "$log")"
}
fresh() {
    rules_dump=$stock_rules fw_dump=$stock_fw app_dump= routes_dump=
    policy "$@"
    adopt
}
(
    fresh up '192.168.8.10 192.168.8.11 192.168.8.64/26 192.168.8.200/30'
    for source in 192.168.8.10 192.168.8.11 192.168.8.64/26 192.168.8.200/30; do
        echo "$rules_dump" | grep -Fxq "32080: from $source iif br-lan lookup 32080 proto 231"
        echo "$fw_dump" | grep -Fq "oifname \"tunbond\" ip saddr $source accept comment \"linkbond-lan4\" # handle"
    done
    if echo "$rules_dump$fw_dump" | grep -q '/1 iif br-lan\|meta nfproto'; then exit 1; fi
    policy up '192.168.8.10 192.168.8.11 192.168.8.64/26 192.168.8.200/30'
    [ ! -s "$log" ]

    # A change keeps shared entries, adds new acceptance before routing and removes routing before acceptance.
    policy up '192.168.8.11 192.168.8.64/26 192.168.8.20' autosocks
    if grep -v linkbond-prefer "$log" | grep -q '192.168.8.11 \|192.168.8.64/26 '; then exit 1; fi
    [ "$(grep -c 'linkbond-prefer' "$log")" -eq 3 ]
    grep -Fq 'iifname "br-lan" ip saddr 192.168.8.64/26 tcp dport != 53 ip daddr != {' "$log"
    added=$(grep -n 'forward_lan .*ip saddr 192.168.8.20 accept' "$log" | cut -d: -f1)
    routed=$(grep -nFx 'ip -4 rule add pref 32080 from 192.168.8.20 iif br-lan table 32080 protocol 231' "$log" | cut -d: -f1)
    unrouted=$(grep -nFx 'ip -4 rule del pref 32080 from 192.168.8.10 iif br-lan table 32080 protocol 231' "$log" | cut -d: -f1)
    dropped=$(grep -nFx 'delete rule inet fw4 forward_lan handle 101' "$log" | cut -d: -f1)
    [ "$added" -lt "$routed" ] && [ "$routed" -lt "$unrouted" ] && [ "$unrouted" -lt "$dropped" ]
    grep -Fxq 'ip -4 rule del pref 32080 from 192.168.8.200/30 iif br-lan table 32080 protocol 231' "$log"
    grep -Fxq 'delete rule inet fw4 forward_lan handle 104' "$log"
    [ "$(grep -c '^ip -4 rule \|forward_lan' "$log")" -eq 6 ]

    # Switching to every device adds the catch-all first, then retires each entry.
    policy up ''
    [ "$(sed -n '/meta nfproto ipv4 accept/=' "$log")" -lt "$(sed -n '/rule add .* from 0.0.0.0\/1 iif br-lan/=' "$log")" ]
    [ "$(sed -n '/rule add .* from 128.0.0.0\/1 iif br-lan/=' "$log")" -lt "$(sed -n '/rule del .* from 192.168.8.11 /=' "$log")" ]
    [ "$(grep -c '^ip -4 rule del pref 32080 from 192.168.8' "$log")" -eq 4 ]
    [ "$(grep -c '^delete rule inet fw4 forward_lan' "$log")" -eq 4 ]
    tail -n 4 "$log" | grep -q '^delete rule inet fw4 forward_lan handle 10[1-4]$'

    # Down removes every owned rule for any list size, including a partial update.
    fresh up "$max"
    [ "$(echo "$rules_dump" | grep -c 'iif br-lan lookup 32080')" -eq 64 ]
    [ "$(echo "$fw_dump" | grep -c 'linkbond-lan4')" -eq 64 ]
    fw_dump="$fw_dump
iifname \"br-lan\" oifname \"tunbond\" meta nfproto ipv4 accept comment \"linkbond-lan4\" # handle 99"
    policy up "$max"
    [ "$(wc -l < "$log")" -eq 1 ]
    grep -Fxq 'delete rule inet fw4 forward_lan handle 99' "$log"
    policy down
    [ "$(grep -c '^ip -4 rule del pref 32080 from 192.168.8.[0-9]* iif br-lan table 32080 protocol 231$' "$log")" -eq 64 ]
    [ "$(grep -c '^delete rule inet fw4 forward_lan handle' "$log")" -eq 65 ]
    grep -Fxq 'ip -4 rule del pref 32080 oif tunbond table 32080 protocol 231' "$log"
    grep -Fxq 'ip -4 route flush table 32080 proto 231' "$log"
    grep -Fxq 'delete table ip linkbond' "$log"
    if grep -q ' add \|^add \|^create ' "$log"; then exit 1; fi

    # Foreign or repeated state stops the script before changes.
    (rules_dump="$rules_dump
32080: from 192.168.8.2 iif br-lan lookup 32080 proto 231"; reject down)
    (rules_dump="$rules_dump
32080: from 192.168.8.0/24 iif br-lan lookup 32080 proto 4"; reject down)
    (fw_dump="$fw_dump
iifname \"br-lan\" oifname \"tunbond\" ip saddr 192.168.8.2 accept comment \"linkbond-lan4\" # handle 7"; reject down)
    (fw_dump="$fw_dump
iifname \"br-lan\" oifname \"tunbond\" ip saddr { 192.168.8.2, 192.168.8.3 } accept comment \"linkbond-lan4\" # handle 7"; reject down)
)
