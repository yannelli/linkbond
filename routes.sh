#!/bin/sh
set -eu
export LC_ALL=C

fail() {
    printf 'linkbond: %s\n' "$1" >&2
    exit 1
}

id=32080
proto=231
bypass="0.0.0.0/8 10.0.0.0/8 100.64.0.0/10 127.0.0.0/8 169.254.0.0/16 172.16.0.0/12 \
192.0.0.0/24 192.0.2.0/24 192.88.99.0/24 192.168.0.0/16 198.18.0.0/15 198.51.100.0/24 \
203.0.113.0/24 224.0.0.0/3"

mode=${1-}
client=${2-}
tailscale=${3-}
autosocks=
case "$mode:$#:$tailscale:${4-}" in
    up:1::|up:2::|up:3:tailscale:|down:1::) ;;
    up:3:autosocks:) autosocks=yes; tailscale= ;;
    up:4:tailscale:autosocks) autosocks=yes ;;
    *) fail 'Usage: linkbond-routes up [clientIPv4 [tailscale] [autosocks]] | down' ;;
esac

source=${client:-all}
scope='meta nfproto ipv4'
if [ -n "$client" ]; then
    case "$client" in *[!0-9.]*) fail 'Invalid client address.' ;; esac
    # Only a directly connected host has this form. Local and broadcast routes have a type prefix.
    path=$(ip -4 route get "$client")
    case "$path " in
        "$client dev br-lan "*) scope="ip saddr $client" ;;
        *) fail 'Client must be an IPv4 host on br-lan.' ;;
    esac
fi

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
            case "$addr" in all) ;; ''|*[!0-9.]*) fail 'Unexpected LAN source.' ;; esac
            [ -z "$lan" ] || fail 'Duplicate LAN policy.'
            lan=$addr ;;
        "$id: from oif tunbond lookup $id proto $proto")
            [ "$addr:$probe" = all: ] || fail 'Unexpected probe policy.'
            probe=yes ;;
        *) fail "Conflicting IPv4 rule for $id." ;;
    esac
done <<EOF
$rules
EOF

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
allow="$forward $scope accept $marker"
chain=$(nft_list -a list chain inet fw4 forward_lan)
[ "$mode" = down ] || [ -n "$chain" ] || fail 'fw4 forward_lan is unavailable.'
handle=
current=
while read -r line; do
    case "$line" in *"$marker"*) ;; *) continue ;; esac
    [ -z "$handle" ] || fail 'Duplicate LinkBond firewall rule.'
    handle=${line##* }
    case "$handle" in ''|*[!0-9]*) fail 'Invalid firewall handle.' ;; esac
    current=${line%" # handle $handle"}
    case "$current" in
        "$forward meta nfproto ipv4 accept $marker"|"$forward ip saddr "*" accept $marker") ;;
        *) fail 'Conflicting LinkBond firewall rule.' ;;
    esac
done <<EOF
$chain
EOF

# Clamp both SYN directions to the tunnel MTU less IPv4 and TCP headers.
clamp='tcp flags syn tcp option maxseg size set 1340'
app=$(nft_list -y list table ip linkbond)
mss_out=
mss_in=
nat=
ts_input=
prefer=
# Match the LAN policy here. A prerouting fib lookup with iif checks the reverse path.
if [ -n "$autosocks" ]; then
    prefer="iifname \"br-lan\" ${client:+ip saddr $client }tcp dport != 53"
fi
current_prefer=
while read -r line; do
    case "$line" in
        ''|'table ip linkbond {'|'}'|'chain linkbond_mss {'|'chain linkbond_nat {'|'chain linkbond_ts {') ;;
        'type filter hook forward priority -151; policy accept;'|'type nat hook postrouting priority 99; policy accept;') ;;
        'type filter hook input priority -1; policy accept;'|'chain linkbond_prefer {'|'type nat hook prerouting priority -102; policy accept;') ;;
        'iifname "br-lan" '*'tcp dport != 53 ip daddr != { '*' } fib daddr type unicast dnat to ip daddr comment "linkbond-prefer"') current_prefer=${line%% ip daddr != *} ;;
        'iifname != "tunbond" meta l4proto udp socket mark & 0x00ff0000 == 0x00080000 ip saddr != { '*' } drop comment "linkbond-ts"') ts_input=tailscale ;;
        "$forward tcp flags "*'tcp option maxseg size set 1340 comment "linkbond-mss-out"') mss_out=yes ;;
        "$reply tcp flags "*'tcp option maxseg size set 1340 comment "linkbond-mss-in"') mss_in=yes ;;
        'oifname "tunbond" masquerade comment "linkbond-nat"') nat=yes ;;
        *) fail 'Conflicting object in nft table ip linkbond.' ;;
    esac
done <<EOF
$app
EOF

batch=
if [ -n "$handle" ] && { [ "$mode" = down ] || [ "$current" != "$allow" ]; }; then
    batch="delete rule inet fw4 forward_lan handle $handle"
    handle=
fi
if [ -n "$app" ]; then
    [ -n "$mss_out$mss_in$nat" ] || fail 'Unrecognized nft table ip linkbond.'
    if [ "$mode" = down ] || [ -z "$mss_out" ] || [ -z "$mss_in" ] || [ -z "$nat" ] || [ "$ts_input" != "$tailscale" ] || [ "$current_prefer" != "$prefer" ]; then
        batch="$batch
delete table ip linkbond"
        app=
    fi
fi
if [ -n "$lan" ] && { [ "$mode" = down ] || [ "$lan" != "$source" ]; }; then
    ip -4 rule del pref "$id" from "$lan" iif br-lan table "$id" protocol "$proto"
    lan=
fi
if [ "$mode" = down ]; then
    if [ -n "$probe" ]; then
        ip -4 rule del pref "$id" oif tunbond table "$id" protocol "$proto"
    fi
    if [ -n "$routes" ]; then
        ip -4 route flush table "$id" proto "$proto"
    fi
else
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
        local_nets=
        for net in $bypass; do local_nets="${local_nets:+$local_nets, }$net"; done
        if [ -n "$prefer" ]; then
            batch="$batch
add chain ip linkbond linkbond_prefer { type nat hook prerouting priority -102; policy accept; }
add rule ip linkbond linkbond_prefer $prefer ip daddr != { $local_nets } fib daddr type unicast dnat to ip daddr comment \"linkbond-prefer\""
        fi
        if [ -n "$tailscale" ]; then
            # Tailscale peers can keep sending to the old WAN after the bond recovers.
            batch="$batch
add chain ip linkbond linkbond_ts { type filter hook input priority -1; policy accept; }
add rule ip linkbond linkbond_ts iifname != \"tunbond\" meta l4proto udp socket mark & 0x00ff0000 == 0x00080000 ip saddr != { $local_nets } drop comment \"linkbond-ts\""
        fi
    fi
    if [ -z "$handle" ]; then
        batch="$batch
add rule inet fw4 forward_lan $allow"
    fi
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
    if [ -z "$lan" ]; then
        ip -4 rule add pref "$id" from "$source" iif br-lan table "$id" protocol "$proto"
    fi
fi
