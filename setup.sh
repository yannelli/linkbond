#!/bin/sh
set -eu
cd "$(dirname "$0")"

fail() {
    printf '\n  %s\n' "$1" >&2
    exit 1
}

ask() {
    printf '\n  %s > ' "$1"
    IFS= read -r answer || exit 1
    [ "$answer" != q ] || exit 0
}

verify() {
    [ -f "$1" ] && [ -f SHA256SUMS ] || fail 'Extract the entire LinkBond download, then run setup.sh from that folder.'
    hash=$(awk -v f="$1" '$2 == f {print $1}' SHA256SUMS)
    [ "${#hash}" = 64 ] || fail 'Missing checksum. Extract the original download again.'
    printf '%s  %s\n' "$hash" "$1" | sha256sum -c - >/dev/null || fail 'File check failed. Download a fresh copy of LinkBond.'
}

router_install() {
    [ "$(id -u)" = 0 ] || fail 'Sign in as root to install the router app.'
    if [ ! -r /proc/gl-kmwan/status ] || [ ! -d /usr/lib/oui-httpd/rpc ] || ! command -v opkg >/dev/null; then
        fail 'This app needs the GL.iNet 4.x admin panel, Multi-WAN and opkg.'
    fi
    pkg=
    for arch in $(opkg print-architecture | awk '{print $2}'); do
        for file in gl-sdk4-ui-linkbond_*_"$arch".ipk; do
            if [ -f "$file" ]; then pkg=$file; fi
        done
    done
    [ -n "$pkg" ] || fail 'This download does not include a package for your router. Check the supported models.'
    verify "$pkg"
    if [ "$(uci -q get linkbond.main.enabled || true)" = 1 ] || [ -e /sys/class/net/tunbond ]; then
        fail 'Turn off LinkBond in Applications, wait for Disconnected and try again.'
    fi
    printf '\n  Installing LinkBond in the GL.iNet admin panel...\n'
    opkg install "./$pkg" || fail 'Installation stopped. Check the package message above and your router Internet connection.'
    if command -v nginx >/dev/null; then nginx -t && nginx -s reload; fi
    printf '\n  Open the GL.iNet admin panel and reload Applications > LinkBond.\n  Paste the code from the server to connect.\n'
}

remote_install() {
    command -v ssh >/dev/null || fail 'Run this installer on a computer with OpenSSH.'
    case "$1" in
        router)
            ask 'Router address [192.168.8.1]'
            dest="root@${answer:-192.168.8.1}"
            action=router
            set -- setup.sh SHA256SUMS gl-sdk4-ui-linkbond_*.ipk ;;
        remote)
            ask 'Server SSH login, for example alex@myserver.net'
            dest=$answer
            action=server
            set -- setup.sh SHA256SUMS linkbond-linux-* ;;
    esac
    case "$dest" in ''|-*|*@|@*|*[!a-zA-Z0-9_@.-]*) fail 'Enter a host name or IPv4 address, with an optional user@ prefix.' ;; esac
    printf '\n  Connecting to %s. SSH may ask for the device password.\n' "$dest"
    work=$(mktemp -d)
    socket=$work/ssh
    trap 'if [ -S "$socket" ]; then ssh -S "$socket" -O exit "$dest" >/dev/null 2>&1 || true; fi; rmdir "$work"' EXIT
    ssh -o ConnectTimeout=12 -M -S "$socket" -fN "$dest" || fail 'Check the address and SSH login, then try again.'
    tmp=$(ssh -S "$socket" "$dest" 'mktemp -d /tmp/linkbond.XXXXXXXX')
    case "$tmp" in /tmp/linkbond.????????) ;; *) fail 'Could not create an installation folder.' ;; esac
    case "$tmp" in *[!a-zA-Z0-9./]*) fail 'Unexpected installation folder.' ;; esac
    result=0
    if [ "$(uname -s)" = Darwin ]; then set -- --no-mac-metadata --no-xattrs "$@"; fi
    if tar -cf - "$@" | ssh -S "$socket" "$dest" "cd '$tmp' && tar xf -"; then
        ssh -t -S "$socket" "$dest" "cd '$tmp' && sh setup.sh $action" || result=$?
    else
        result=1
    fi
    ssh -S "$socket" "$dest" "cd '$tmp' && rm -f setup.sh SHA256SUMS gl-sdk4-ui-linkbond_*.ipk linkbond-linux-* && rmdir '$tmp'"
    [ "$result" = 0 ] || fail 'Setup stopped. Check the message above and run setup again.'
}

linux_install() {
    [ "$(uname -s)" = Linux ] || fail 'Choose remote to set up a Linux server over SSH, or router for a GL.iNet router.'
    case "$(uname -m)" in
        x86_64|amd64) arch=amd64 ;;
        aarch64|arm64) arch=arm64 ;;
        armv7l|armv8l) arch=armv7 ;;
        *) fail 'Use Linux on x86-64, ARM64 or ARMv7.' ;;
    esac
    binary=linkbond-linux-$arch
    verify "$binary"
    chmod +x "$binary"
    if [ "$(id -u)" != 0 ]; then
        command -v sudo >/dev/null || fail 'Run sh setup.sh as root.'
        exec sudo "./$binary" setup "$@"
    fi
    exec "./$binary" setup "$@"
}

[ "$#" -le 1 ] || fail 'Usage: sh setup.sh [server|client|router|remote]'
role=${1-}
if [ -f /etc/openwrt_release ]; then
    [ -z "$role" ] || [ "$role" = router ] || fail 'Use the router option on this device.'
    router_install
    exit
fi
if [ -z "$role" ]; then
    printf '\n  LinkBond   Set up a device\n\n  Start with one server. Then connect a router or Linux computer.\n\n  1   Linux server on this computer\n  2   Linux client on this computer\n  3   GL.iNet router over SSH\n  4   Linux server over SSH\n'
    ask 'Choose a number, or q to quit'
    case "$answer" in 1) role=server ;; 2) role=client ;; 3) role=router ;; 4) role=remote ;; *) fail 'Choose 1, 2, 3 or 4.' ;; esac
fi
case "$role" in
    router|remote) remote_install "$role" ;;
    server|client) linux_install "$role" ;;
    *) fail 'Usage: sh setup.sh [server|client|router|remote]' ;;
esac
