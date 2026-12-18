#!/usr/bin/env python3
import gzip
import hashlib
import io
import os
from pathlib import Path
import re
import subprocess
import tarfile

ROOT = Path(__file__).resolve().parent
RELEASE = re.search(r'const version = "([0-9.]+)"', (ROOT / 'main_linux.go').read_text()).group(1)
OUT = ROOT / 'dist' / f'linkbond-{RELEASE}'
PACKAGE = 'gl-sdk4-ui-linkbond'
ARCH = 'aarch64_cortex-a53_neon-vfpv4'
VERSION = RELEASE + '-1'


def archive(files):
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode='w', format=tarfile.GNU_FORMAT) as tar:
        for path, (data, mode) in files.items():
            member = tarfile.TarInfo('./' + path)
            member.mode = mode
            member.size = len(data)
            tar.addfile(member, io.BytesIO(data))
    return gzip.compress(stream.getvalue(), mtime=0)


def build(arch, output):
    env = dict(os.environ, GOOS='linux', GOARCH=arch, CGO_ENABLED='0')
    if arch == 'armv7':
        env.update(GOARCH='arm', GOARM='7')
    subprocess.run(['go', 'build', '-trimpath', '-buildvcs=false', '-ldflags=-s -w', '-o', output, '.'],
                   cwd=ROOT, env=env, timeout=150, check=True)


OUT.mkdir(parents=True, exist_ok=True)
artifacts = []
for target in ('amd64', 'arm64', 'armv7'):
    binary = OUT / f'linkbond-linux-{target}'
    build(target, binary)
    artifacts.append(binary)

router = OUT / 'linkbond-linux-arm64'
files = {
    'usr/bin/linkbond': (router.read_bytes(), 0o755),
    'usr/libexec/linkbond-routes': ((ROOT / 'routes.sh').read_bytes(), 0o755),
    'etc/init.d/linkbond': ((ROOT / 'linkbond.init').read_bytes(), 0o755),
    'etc/config/linkbond': ((ROOT / 'linkbond.config').read_bytes(), 0o600),
    'usr/lib/oui-httpd/rpc/linkbond': ((ROOT / 'rpc.lua').read_bytes(), 0o644),
    'usr/share/oui/menu.d/linkbond.json': ((ROOT / 'menu.json').read_bytes(), 0o644),
    f'www/views/{PACKAGE}.common.js.gz': (gzip.compress((ROOT / 'view.js').read_bytes(), mtime=0), 0o644),
    f'www/i18n/{PACKAGE}.en.json': ((ROOT / 'en.json').read_bytes(), 0o644),
}

metadata = f'''Package: {PACKAGE}
Version: {VERSION}
Architecture: {ARCH}
Section: net
Depends: kmod-tun, curl, ca-bundle, ip-full, libuci-lua, lua-cjson, nftables-json
Installed-Size: {sum(len(data) for data, _ in files.values())}
Maintainer: LinkBond
Description: Adaptive multi-WAN IPv4 tunnel for the GL-BE3600 and paired LinkBond servers
'''
control = archive({
    'control': (metadata.encode(), 0o644),
    'conffiles': (b'/etc/config/linkbond\n', 0o644),
    'postinst': (b'''#!/bin/sh
[ -z "$IPKG_INSTROOT" ] || exit 0
/etc/init.d/linkbond enable && /etc/init.d/linkbond start
''', 0o755),
    'prerm': (b'''#!/bin/sh
[ -z "$IPKG_INSTROOT" ] || exit 0
/etc/init.d/linkbond stop && /etc/init.d/linkbond disable
''', 0o755),
})
package = OUT / f'{PACKAGE}_{VERSION}_{ARCH}.ipk'
package.write_bytes(archive({'debian-binary': (b'2.0\n', 0o644), 'data.tar.gz': (archive(files), 0o644),
                             'control.tar.gz': (control, 0o644)}))
artifacts.append(package)
for name in ('setup.sh', 'linkbond.service', 'START-HERE.txt', 'LICENSE'):
    dest = OUT / name
    dest.write_bytes((ROOT / name).read_bytes())
    dest.chmod(0o755 if name == 'setup.sh' else 0o644)
    artifacts.append(dest)


def checksum(path):
    return f'{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}\n'


contents = {f'{OUT.name}/{p.name}': (p.read_bytes(), p.stat().st_mode & 0o777) for p in artifacts}
contents[f'{OUT.name}/SHA256SUMS'] = (''.join(map(checksum, artifacts)).encode(), 0o644)
bundle = OUT / f'{OUT.name}.tar.gz'
bundle.write_bytes(archive(contents))
release = ''.join(map(checksum, [bundle, *artifacts]))
(OUT / 'SHA256SUMS').write_text(release)
print(release, end='')
