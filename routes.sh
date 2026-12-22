#!/bin/sh
set -eu
export LC_ALL=C

fail() {
    printf 'linkbond: %s\n' "$1" >&2
    exit 1
}

id=32080
proto=231
max=64
bypass="0.0.0.0/8 10.0.0.0/8 100.64.0.0/10 127.0.0.0/8 169.254.0.0/16 172.16.0.0/12 \
192.0.0.0/24 192.0.2.0/24 192.88.99.0/24 192.168.0.0/16 198.18.0.0/15 198.51.100.0/24 \
203.0.113.0/24 224.0.0.0/3"

mode=${1-}
clients=${2-}
tailscale=${3-}
autosocks=
case "$mode:$#:$tailscale:${4-}" in
    up:1::|up:2::|up:3:tailscale:|down:1::) ;;
    up:3:autosocks:) autosocks=yes; tailscale= ;;
    up:4:tailscale:autosocks) autosocks=yes ;;
    *) fail 'Usage: linkbond-routes up ["clientIPv4[/prefix] ..." [tailscale] [autosocks]] | down' ;;
esac

# Sets value to the dotted IPv4 address as a number.
ipv4() {
    case "$1" in *[!0-9.]*|*..*|.*|*.) return 1 ;; esac
    saved_ifs=$IFS
    IFS=.
    set -- $1
    IFS=$saved_ifs
    [ $# -eq 4 ] || return 1
    value=0
    for octet; do
        case "$octet" in 0?*|????*) return 1 ;; esac
        [ "$octet" -le 255 ] || return 1
        value=$((value * 256 + octet))
    done
}

case "$clients" in *[!0-9./\ ]*) fail 'Invalid client address.' ;; esac
lan_ranges=
case "$clients" in
    */*)
        addresses=$(ip -4 -o addr show dev br-lan)
        while read -r _ _ family cidr _; do
            [ "$family" = inet ] && ipv4 "${cidr%/*}" || continue
            case "${cidr#*/}" in [1-9]|[12][0-9]|3[0-2]) size=$((1 << (32 - ${cidr#*/}))) ;; *) continue ;; esac
            start=$((value - value % size))
            lan_ranges="$lan_ranges $start-$((start + size - 1))"
        done <<EOF
$addresses
EOF
        ;;
esac
sources=
ranges=
count=0
for entry in $clients; do
    count=$((count + 1))
    [ "$count" -le "$max" ] || fail "Choose up to $max devices and networks."
    address=${entry%/*}
    bits=32
    if [ "$address" != "$entry" ]; then
        bits=${entry#*/}
        case "$bits" in [1-9]|[12][0-9]|3[01]) ;; *) fail "Invalid client network $entry." ;; esac
    fi
    ipv4 "$address" || fail "Invalid client address $entry."
    size=$((1 << (32 - bits)))
    [ $((value % size)) -eq 0 ] || fail "Use the network address for $entry."
    last=$((value + size - 1))
    if [ "$bits" -eq 32 ]; then
        # Only a directly connected host has this form. Local and broadcast routes have a type prefix.
        path=$(ip -4 route get "$address")
        case "$path " in
            "$address dev br-lan "*) ;;
            *) fail "Client $entry must be an IPv4 host on br-lan." ;;
        esac
    else
        inside=
        for lan in $lan_ranges; do
            [ "$value" -lt "${lan%-*}" ] || [ "$last" -gt "${lan#*-}" ] || inside=yes
        done
        [ -n "$inside" ] || fail "Client network $entry must be inside a br-lan subnet."
    fi
    for other in $ranges; do
        [ "$last" -lt "${other%-*}" ] || [ "$value" -gt "${other#*-}" ] || fail "Client $entry overlaps another entry."
    done
    ranges="$ranges $value-$last"
    sources="$sources $entry"
done
sources=${sources:-all}
# The kernel matches a new or deleted rule without a source against rules with any source.
# Two halves select all devices, so every LAN rule can be added and removed exactly.
policy=$sources
[ "$sources" != all ] || policy='0.0.0.0/1 128.0.0.0/1'

# Check both the priority and the lookup table before making any changes.
lan=
probe=
rules=$(ip -4 -N rule show)
while read -r pref from addr direction dev tail; do
    case "$pref $from $addr $direction $dev $tail " in
        "$id: "*|*" lookup $id "*) ;;
        *) continue ;;
    esac
    case "$pref $from $direction $dev ${tail#\[detached\] }" in
        "$id: from iif br-lan lookup $id proto $proto")
            case "$addr" in all) ;; ''|*[!0-9./]*) fail 'Unexpected LAN source.' ;; esac
            case "$lan " in *" $addr "*) fail 'Duplicate LAN policy.' ;; esac
            lan="$lan $addr" ;;
        "$id: from oif tunbond lookup $id proto $proto")
            [ "$addr:$probe" = all: ] || fail 'Unexpected probe policy.'
            probe=yes ;;
        *) fail "Conflicting IPv4 rule for $id." ;;
    esac
done <<EOF
$rules
EOF

# Delete LAN rules. A 1.12 rule for all devices goes last because deleting it matches any source.
drop_lan() {
    for source in $lan; do
        [ "$source" = all ] || ip -4 rule del pref "$id" from "$source" iif br-lan table "$id" protocol "$proto"
    done
    case "$lan " in *" all "*) ip -4 rule del pref "$id" from all iif br-lan table "$id" protocol "$proto" ;; esac
    lan=
}

if ! routes=$(ip -4 route show table "$id" 2>&1); then
    # This firmware omits the kernel's missing-table message. Confirm absence independently.
    case "$routes" in 'Dump terminated'|*'FIB table does not exist'*) ;; *) fail "$routes" ;; esac
    all_routes=$(ip -4 -N route show table all)
    case " $all_routes " in *" table $id "*) fail "Cannot inspect routing table $id." ;; esac
    routes=
fi
present=
default=
while read -r kind dest tail; do
    [ -n "$kind" ] || continue
    case "$kind $dest $tail" in
        "default dev tunbond proto $proto scope link") default=yes ;;
        "throw $dest proto $proto")
            case " $bypass " in
                *" $dest "*) present="$present $dest" ;;
                *) fail "Unexpected throw route for $dest." ;;
            esac ;;
        *) fail "Conflicting route in table $id." ;;
    esac
done <<EOF
$routes
EOF

nft_list() {
    if output=$(nft "$@" 2>&1); then
        printf '%s\n' "$output"
    else
        case "$output" in *'No such file or directory'*) ;; *) fail "$output" ;; esac
    fi
}

forward='iifname "br-lan" oifname "tunbond"'
reply='iifname "tunbond" oifname "br-lan"'
marker='comment "linkbond-lan4"'
chain=$(nft_list -a list chain inet fw4 forward_lan)
[ "$mode" = down ] || [ -n "$chain" ] || fail 'fw4 forward_lan is unavailable.'
# One acceptance rule per source, recorded as source=handle.
allowed=
while read -r line; do
    case "$line" in *"$marker"*) ;; *) continue ;; esac
    handle=${line##* }
    case "$handle" in ''|*[!0-9]*) fail 'Invalid firewall handle.' ;; esac
    current=${line%" # handle $handle"}
    case "$current" in
        "$forward meta nfproto ipv4 accept $marker") addr=all ;;
        "$forward ip saddr "*" accept $marker")
            addr=${current#"$forward ip saddr "}
            addr=${addr%" accept $marker"}
            case "$addr" in ''|*[!0-9./]*) fail 'Conflicting LinkBond firewall rule.' ;; esac ;;
        *) fail 'Conflicting LinkBond firewall rule.' ;;
    esac
    case "$allowed " in *" $addr="*) fail 'Duplicate LinkBond firewall rule.' ;; esac
    allowed="$allowed $addr=$handle"
done <<EOF
$chain
EOF

local_nets=
for net in $bypass; do local_nets="${local_nets:+$local_nets, }$net"; done
# Clamp both SYN directions to the tunnel MTU less IPv4 and TCP headers.
clamp='tcp flags syn tcp option maxseg size set 1300'
app=$(nft_list -y list table ip linkbond)
mss_out=
mss_in=
nat=
ts_input=
# Match the LAN policy here. A prerouting fib lookup with iif checks the reverse path.
prefer=
prefer_rules=
if [ -n "$autosocks" ]; then
    for source in $sources; do
        match="iifname \"br-lan\" tcp dport != 53"
        [ "$source" = all ] || match="iifname \"br-lan\" ip saddr $source tcp dport != 53"
        prefer="$prefer;$match"
        prefer_rules="$prefer_rules
add rule ip linkbond linkbond_prefer $match ip daddr != { $local_nets } fib daddr type unicast dnat to ip daddr comment \"linkbond-prefer\""
    done
fi
current_prefer=
while read -r line; do
    case "$line" in
        ''|'table ip linkbond {'|'}'|'chain linkbond_mss {'|'chain linkbond_nat {'|'chain linkbond_ts {') ;;
        'type filter hook forward priority -151; policy accept;'|'type nat hook postrouting priority 99; policy accept;') ;;
        'type filter hook input priority -1; policy accept;'|'chain linkbond_prefer {'|'type nat hook prerouting priority -102; policy accept;') ;;
        'iifname "br-lan" '*'tcp dport != 53 ip daddr != { '*' } fib daddr type unicast dnat to ip daddr comment "linkbond-prefer"') current_prefer="$current_prefer;${line%% ip daddr != *}" ;;
        'iifname != "tunbond" meta l4proto udp socket mark & 0x00ff0000 == 0x00080000 ip saddr != { '*' } drop comment "linkbond-ts"') ts_input=tailscale ;;
        "$forward tcp flags "*'tcp option maxseg size set 1300 comment "linkbond-mss-out"') mss_out=yes ;;
        "$reply tcp flags "*'tcp option maxseg size set 1300 comment "linkbond-mss-in"') mss_in=yes ;;
        # Versions before 1.15 clamped to 1340. Replace their table.
        "$forward tcp flags "*'tcp option maxseg size set 1340 comment "linkbond-mss-out"') ;;
        "$reply tcp flags "*'tcp option maxseg size set 1340 comment "linkbond-mss-in"') ;;
        'oifname "tunbond" masquerade comment "linkbond-nat"') nat=yes ;;
        *) fail 'Conflicting object in nft table ip linkbond.' ;;
    esac
done <<EOF
$app
EOF

batch=
if [ -n "$app" ]; then
    [ -n "$mss_out$mss_in$nat" ] || fail 'Unrecognized nft table ip linkbond.'
    if [ "$mode" = down ] || [ -z "$mss_out" ] || [ -z "$mss_in" ] || [ -z "$nat" ] || [ "$ts_input" != "$tailscale" ] || [ "$current_prefer" != "$prefer" ]; then
        batch="delete table ip linkbond"
        app=
    fi
fi
# Sources that stay selected keep their rules. Others lose routing before their firewall rule.
stale=
for pair in $allowed; do
    case "$mode: $sources " in "up:"*" ${pair%=*} "*) continue ;; esac
    stale="$stale
delete rule inet fw4 forward_lan handle ${pair#*=}"
done
if [ "$mode" = down ]; then
    drop_lan
    if [ -n "$probe" ]; then
        ip -4 rule del pref "$id" oif tunbond table "$id" protocol "$proto"
    fi
    if [ -n "$routes" ]; then
        ip -4 route flush table "$id" proto "$proto"
    fi
    batch="$batch$stale"
    stale=
else
    case "$lan " in *" all "*) drop_lan ;; esac
    for net in $bypass; do
        case "$present " in *" $net "*) continue ;; esac
        ip -4 route add throw "$net" table "$id" proto "$proto"
    done
    if [ -z "$default" ]; then
        ip -4 route add default dev tunbond table "$id" proto "$proto"
    fi
    if [ -z "$app" ]; then
        batch="$batch
create table ip linkbond
add chain ip linkbond linkbond_mss { type filter hook forward priority -151; policy accept; }
add rule ip linkbond linkbond_mss $forward $clamp comment \"linkbond-mss-out\"
add rule ip linkbond linkbond_mss $reply $clamp comment \"linkbond-mss-in\"
add chain ip linkbond linkbond_nat { type nat hook postrouting priority 99; policy accept; }
add rule ip linkbond linkbond_nat oifname \"tunbond\" masquerade comment \"linkbond-nat\""
        if [ -n "$prefer" ]; then
            batch="$batch
add chain ip linkbond linkbond_prefer { type nat hook prerouting priority -102; policy accept; }$prefer_rules"
        fi
        if [ -n "$tailscale" ]; then
            # Tailscale peers can keep sending to the old WAN after the bond recovers.
            batch="$batch
add chain ip linkbond linkbond_ts { type filter hook input priority -1; policy accept; }
add rule ip linkbond linkbond_ts iifname != \"tunbond\" meta l4proto udp socket mark & 0x00ff0000 == 0x00080000 ip saddr != { $local_nets } drop comment \"linkbond-ts\""
        fi
    fi
    for source in $sources; do
        case "$allowed " in *" $source="*) continue ;; esac
        if [ "$source" = all ]; then
            batch="$batch
add rule inet fw4 forward_lan $forward meta nfproto ipv4 accept $marker"
        else
            batch="$batch
add rule inet fw4 forward_lan $forward ip saddr $source accept $marker"
        fi
    done
fi
if [ -n "$batch" ]; then
    nft -f - <<EOF
$batch
EOF
fi

# Activate policy only after every exception and firewall rule is in place.
if [ "$mode" = up ]; then
    if [ -z "$probe" ]; then
        ip -4 rule add pref "$id" oif tunbond table "$id" protocol "$proto"
    fi
    for source in $policy; do
        case "$lan " in *" $source "*) ;; *) ip -4 rule add pref "$id" from "$source" iif br-lan table "$id" protocol "$proto" ;; esac
    done
    for source in $lan; do
        case " $policy " in *" $source "*) ;; *) ip -4 rule del pref "$id" from "$source" iif br-lan table "$id" protocol "$proto" ;; esac
    done
    if [ -n "$stale" ]; then
        nft -f - <<EOF
$stale
EOF
    fi
fi
