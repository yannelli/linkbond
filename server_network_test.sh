#!/bin/sh
set -eu
cd "$(dirname "$0")"
fixture=$(mktemp -d "${TMPDIR:-/tmp}/linkbond-server.XXXXXXXX")
export fixture
trap 'rm -rf "$fixture"' EXIT

# Use only disposable paths and mocks, even when running as root on Linux.
awk '
    /^ipv4=/ { $0 = "ipv4=$fixture/ipv4" }
    /^state=/ { $0 = "state=$fixture/state" }
    /\/proc\/|\/run\// { exit 1 }
    { print }
' server-network.sh > "$fixture/helper"
mkdir "$fixture/bin"
for cmd in cat mv rm; do ln -s "$(command -v "$cmd")" "$fixture/bin/$cmd"; done
for dev in all default ens3.10; do
    mkdir -p "$fixture/ipv4/conf/$dev"
    ln -s ../../ip_forward "$fixture/ipv4/conf/$dev/forwarding"
done
forward=$fixture/ipv4/ip_forward
redirects=$fixture/ipv4/conf/all/accept_redirects
printf 0 > "$forward"
printf 1 > "$redirects"
export defaults='default via 192.0.2.1 dev ens3.10 proto dhcp metric 100'
cat > "$fixture/bin/mock" <<'EOF'
#!/bin/sh
set -eu
cd "$fixture"
case "${0##*/}:$*" in
    'id:-u') echo "${uid:-0}" ;;
    'flock:-w 5 9') ;;
    'ip:-4 route show table main default') echo "$defaults" ;;
    'ip:-4 route show table all match 172.31.254.249'|'ip:-4 route show table all match 172.31.254.250')
        echo "$defaults"
        echo "${overlap-}" ;;
    'ip:-4 -o addr show dev tunbond') echo '9: tunbond inet 172.31.254.249 peer 172.31.254.250/32 scope global tunbond' ;;
    'ip:-4 route show table main dev ens3.10 scope link type unicast') echo '192.0.2.0/24 proto kernel src 192.0.2.5' ;;
    'nft:list tables inet')
        [ "${failure-}" != list ] || exit 1
        echo 'table inet unrelated'
        if [ -f table ]; then echo 'table inet linkbond_server'; fi ;;
    'nft:-an list table inet linkbond_server')
        [ "${failure-}" != snapshot ] || exit 1
        echo 'table inet linkbond_server { # handle 23'
        cat table
        echo '}' ;;
    'nft:-c -f -') cat > checked; [ "${failure-}" != check ] ;;
    'nft:-ae -f -')
        [ ! -f table ] && [ "${failure-}" != create ] || exit 1
        echo "create $(cat ipv4/ip_forward)" >> log
        cat > table
        echo 'add table inet linkbond_server # handle 23' ;;
    'nft:delete table inet handle 23')
        [ "${failure-}" != delete ] || exit 1
        echo "delete $(cat ipv4/ip_forward) $(cat ipv4/conf/all/accept_redirects)" >> log
        rm table ;;
    *) echo "Unexpected command: ${0##*/} $*" >&2; exit 1 ;;
esac
EOF
chmod +x "$fixture/bin/mock"
for cmd in id flock ip nft; do ln -s mock "$fixture/bin/$cmd"; done

network() {
    PATH="$fixture/bin" "${TEST_SHELL:-/bin/sh}" "$fixture/helper" "$@"
}
reject() {
    if network "$@" 2> "$fixture/error"; then echo "Unexpected success: $*" >&2; exit 1; fi
    if grep -F 'Unexpected command:' "$fixture/error" >&2; then exit 1; fi
}

reject up extra
(uid=1000 reject up)
(defaults='' reject up)
(defaults='default dev tunbond' reject up)
(defaults='default dev eth0;drop' reject up)
(defaults='default dev eth0 linkdown' reject up)
(defaults='default dev ens3.10
default dev eth1' reject up)
(overlap='172.31.0.0/16 dev eth1 scope link' reject up)
mkdir "$fixture/ipv4/conf/tunbond"
reject up
rmdir "$fixture/ipv4/conf/tunbond"
mkdir "$fixture/ipv4/conf/other"
printf 1 > "$fixture/ipv4/conf/other/forwarding"
reject up
rm "$fixture/ipv4/conf/other/forwarding"
(failure=check reject check)
(failure=create reject up)
# The wizard runs the embedded helper from stdin before installing it.
PATH="$fixture/bin" "${TEST_SHELL:-/bin/sh}" -s -- check < "$fixture/helper"
[ -s "$fixture/checked" ]
[ ! -e "$fixture/log" ]
[ ! -e "$fixture/state" ]
[ ! -e "$fixture/table" ]
[ "$(cat "$forward")" = 0 ]

# An existing manual container.nft installation belongs to its administrator.
cp container.nft "$fixture/table"
reject check
reject up
network down
cmp container.nft "$fixture/table"
rm "$fixture/table"
printf '0 1 ens3.10\ntable inet linkbond_server { # handle 0\n' > "$fixture/state"
reject down
rm "$fixture/state"

network up
table=$fixture/table
cmp "$fixture/checked" "$table"
[ "$(cat "$forward")" = 1 ]
[ -f "$fixture/state" ]
grep -Fq 'input iifname "tunbond" drop' "$table"
grep -Fq 'forward iifname "tunbond" ip daddr 192.0.2.0/24 drop' "$table"
for net in 10.0.0.0/8 100.64.0.0/10 169.254.0.0/16 172.16.0.0/12 192.168.0.0/16 224.0.0.0/3; do
    grep -Fq "$net" "$table"
done
outbound='iifname "tunbond" oifname "ens3.10" ip saddr 172.31.254.250'
grep -Fq "forward $outbound accept" "$table"
grep -Fq "postrouting $outbound masquerade" "$table"
grep -Fq 'iifname "ens3.10" oifname "tunbond" ip daddr 172.31.254.250 ct state established,related accept' "$table"
grep -Fq 'forward meta nfproto ipv4 drop' "$table"
mkdir "$fixture/ipv4/conf/tunbond"
(overlap='172.31.254.250 dev tunbond scope link' network check)
network up
[ "$(cat "$fixture/log")" = 'create 0' ]
rmdir "$fixture/ipv4/conf/tunbond"
printf 0 > "$redirects"
(defaults='' network down)
network down
[ "$(cat "$fixture/log")" = 'create 0
delete 0 1' ]
[ ! -e "$fixture/state" ]

# Preserve preexisting forwarding and reject all other tunnel traffic.
printf 1 > "$forward"
network up
if grep -Fq 'meta nfproto ipv4 drop' "$table"; then exit 1; fi
grep -Fq 'forward iifname "tunbond" drop' "$table"
grep -Fq 'forward oifname "tunbond" drop' "$table"
network down
[ "$(cat "$forward")" = 1 ]

# Failed starts and interrupted cleanup must not leave general forwarding enabled.
printf 0 > "$forward"
(failure=snapshot reject up)
[ ! -e "$table" ]
[ ! -e "$fixture/state" ]
network up
(failure=delete reject down)
[ "$(cat "$forward")" = 0 ]
[ -e "$fixture/state" ]
network down
network up
echo 'chain foreign { }' >> "$table"
reject up
reject down
[ "$(cat "$forward")" = 0 ]
grep -Fq 'chain foreign' "$table"
rm "$table"
network down
network up
rm "$table"
(failure=list reject down)
[ "$(cat "$forward")" = 0 ]
network down
[ ! -e "$fixture/state" ]
