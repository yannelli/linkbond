#!/bin/sh
set -eu
export LC_ALL=C
umask 077

fail() {
    printf 'linkbond: %s\n' "$1" >&2
    exit 1
}

mode=${1-}
case "$mode:$#" in
    check:1|up:1|down:1) ;;
    *) fail 'Usage: linkbond-server-network check | up | down' ;;
esac
[ "$(id -u)" = 0 ] || fail 'Run the server network helper as root.'

ipv4=/proc/sys/net/ipv4
state=/run/linkbond-server-network.state
if [ "$mode" != check ]; then
    exec 9<"$0"
    flock -w 5 9 || fail 'Cannot lock the server helper. Check util-linux and retry.'
fi

# Some procfs sysctls only return data on the first read, even for a one-byte read.
flag() {
    value=$(cat "$1") || fail "Cannot read $1."
    case "$value" in
        0|1) printf '%s\n' "$value" ;;
        *) fail "Unexpected value in $1." ;;
    esac
}

set_flag() {
    current=$(flag "$1")
    if [ "$current" != "$2" ]; then
        printf '%s\n' "$2" > "$1" || fail "Cannot set $1. Check the server's network permissions."
    fi
}

# Changing ip_forward also resets all.accept_redirects and per-device forwarding.
restore() {
    if [ "$previous" = 0 ]; then
        set_flag "$ipv4/ip_forward" 0
        set_flag "$ipv4/conf/all/accept_redirects" "$redirects"
    fi
}

table_handle() {
    read -r header <<EOF
$1
EOF
    handle=${header##* }
    case "$handle" in
        ''|0*|*[!0-9]*) fail 'Cannot identify the LinkBond table. Check nftables support.' ;;
    esac
}

saved=
if [ -e "$state" ] || [ -L "$state" ]; then
    [ -f "$state" ] && [ ! -L "$state" ] || fail "Check the ownership of $state."
    {
        read -r previous redirects old_wan || fail "Cannot read $state."
        saved=$(cat)
    } < "$state"
    case "$previous:$redirects:$saved" in
        [01]:[01]:'table inet linkbond_server { # handle '*) ;;
        *) fail "Unexpected server state. Inspect $state before restarting LinkBond." ;;
    esac
    table_handle "$saved"
    # Never remove the forwarding guard before restoring the host setting.
    if [ "$mode" = down ]; then restore; fi
elif [ "$mode" = down ]; then
    exit 0
fi

tables=$(nft list tables inet) || fail 'Install nftables and allow network administration on this server.'
case "
$tables
" in
    *'
table inet linkbond_server
'*)
        [ -n "$saved" ] || fail 'The nftables table inet linkbond_server is in use. Keep the manual setup or use a clean server.'
        live=$(nft -an list table inet linkbond_server)
        [ "$saved" = "$live" ] || fail 'The nftables table inet linkbond_server changed. Inspect it before restarting LinkBond.'
        if [ "$mode" = down ]; then
            nft delete table inet handle "$handle" || fail 'Cannot remove the LinkBond table. Retry down.'
        fi ;;
    *)
        [ -z "$saved" ] || [ "$mode" = down ] || fail 'LinkBond firewall rules are missing. Stop the service and run linkbond-server-network down.' ;;
esac
if [ "$mode" = down ]; then
    rm "$state"
    exit 0
fi

command -v ip >/dev/null || fail 'Install iproute2 and retry.'
command -v flock >/dev/null || fail 'Install util-linux and retry.'
if [ -d "$ipv4/conf/tunbond" ]; then
    [ -n "$saved" ] || fail 'The tunbond interface is in use. Stop its owner or use another server.'
    address=$(ip -4 -o addr show dev tunbond)
    case "$address " in
        *' inet 172.31.254.249 peer 172.31.254.250/32 '*) ;;
        *) fail 'Unexpected tunbond address. Check the server interface.' ;;
    esac
fi
for endpoint in 172.31.254.249 172.31.254.250; do
    matches=$(ip -4 route show table all match "$endpoint")
    while read -r route; do
        case "$route " in
            ' '|'default '*|*' dev tunbond '*) ;;
            *) fail "A local route overlaps $endpoint. Use a server on another subnet." ;;
        esac
    done <<EOF
$matches
EOF
done

defaults=$(ip -4 route show table main default)
case " $defaults " in
    *'
'*|*' nexthop '*|*' linkdown '*) fail 'Use a server with one active IPv4 default route.' ;;
    ' default '*'dev '*) dev=${defaults#*dev }; wan=${dev%% *} ;;
    *) fail 'Set up the server IPv4 default route and retry.' ;;
esac
case "$wan" in
    ''|lo|tunbond|*[!a-zA-Z0-9_.-]*) fail 'Unsupported default interface. Check the server IPv4 route.' ;;
esac

forwarding=$(flag "$ipv4/ip_forward")
if [ -n "$saved" ]; then
    [ "$forwarding:$wan" = "1:$old_wan" ] || fail 'Server networking changed. Restart the LinkBond service.'
else
    previous=$forwarding
    redirects=$(flag "$ipv4/conf/all/accept_redirects")
fi
if [ "$forwarding" = 0 ]; then
    [ -w "$ipv4/ip_forward" ] || fail 'Allow IPv4 forwarding changes or enable forwarding on the dedicated server.'
    for file in "$ipv4"/conf/*/forwarding; do
        enabled=$(flag "$file")
        [ "$enabled" = 0 ] || fail 'This server uses per-interface forwarding. Use a dedicated server.'
    done
else
    for dev in default "$wan"; do
        enabled=$(flag "$ipv4/conf/$dev/forwarding")
        [ "$enabled" = 1 ] || fail "Check IPv4 forwarding on $dev."
    done
fi

# Separate rules avoid overlapping CIDRs when the LAN uses a private subnet.
table=linkbond_server
if [ -n "$saved" ]; then
    [ "$mode" = check ] || exit 0
    table=linkbond_server_check
fi
lan=
routes=$(ip -4 route show table main dev "$wan" scope link type unicast)
while read -r net rest; do
    case "$net" in
        ''|default) continue ;;
        *[!0-9./]*) fail 'Cannot identify the connected IPv4 network.' ;;
    esac
    lan="$lan
add rule inet $table forward iifname \"tunbond\" ip daddr $net drop"
done <<EOF
$routes
EOF
guard=
if [ "$previous" = 0 ]; then
    guard="add rule inet $table forward meta nfproto ipv4 drop"
fi
firewall() {
    nft "$@" -f - <<EOF
create table inet $table
add chain inet $table input { type filter hook input priority filter; policy accept; }
add rule inet $table input iifname "tunbond" drop
add chain inet $table forward { type filter hook forward priority filter; policy accept; }
add rule inet $table forward iifname "tunbond" ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.0.0.0/24, 192.0.2.0/24, 192.88.99.0/24, 192.168.0.0/16, 198.18.0.0/15, 198.51.100.0/24, 203.0.113.0/24, 224.0.0.0/3 } drop
$lan
add rule inet $table forward iifname "tunbond" oifname "$wan" ip saddr 172.31.254.250 accept
add rule inet $table forward iifname "$wan" oifname "tunbond" ip daddr 172.31.254.250 ct state established,related accept
add rule inet $table forward iifname "tunbond" drop
add rule inet $table forward oifname "tunbond" drop
$guard
add chain inet $table postrouting { type nat hook postrouting priority srcnat; policy accept; }
add rule inet $table postrouting iifname "tunbond" oifname "$wan" ip saddr 172.31.254.250 masquerade
EOF
}
if [ "$mode" = check ]; then
    firewall -c || fail 'Cannot validate firewall rules. Check nftables and NAT support.'
    exit 0
fi

rollback() {
    restore
    nft delete table inet handle "$handle"
    rm -f "$state" "$state.$$"
}
created=$(firewall -ae) || fail 'Cannot create the LinkBond firewall. Check nftables and NAT support.'
table_handle "$created"
trap rollback EXIT
trap 'exit 1' HUP INT TERM
live=$(nft -an list table inet linkbond_server)
case "$live" in
    "table inet linkbond_server { # handle $handle
"*) ;;
    *) fail 'The LinkBond firewall changed during startup. Check nftables.' ;;
esac
printf '%s %s %s\n%s\n' "$previous" "$redirects" "$wan" "$live" > "$state.$$"
mv "$state.$$" "$state"
if [ "$previous" = 0 ]; then set_flag "$ipv4/ip_forward" 1; fi
trap - EXIT HUP INT TERM
