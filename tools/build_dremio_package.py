#!/usr/bin/env python3
"""Build a private Linux Dremio JDBC package from the pinned plugin and a local driver."""
import argparse
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tempfile
import zipfile

from build_prestosql_package import MAIN, PINS, ROOT, canonical_archive, sha, verify_sources, write_json

DRIVERS = {
    'arrow-flight-sql': (
        'org.apache.arrow.driver.jdbc.ArrowFlightJdbcDriver', '18.3.0',
        '3f418b46c880e263558c5de669bdbede2c5d4375527ced116fb29f795b03704c',
        'org.apache.arrow:flight-sql-jdbc-driver:18.3.0'),
    'legacy': (
        'com.dremio.jdbc.Driver', '26.0.5',
        '57bb472dd287f83adc4074ae9aba800cb7684aaaffd6fdaaad88dc364570a42c',
        'dremio/dremio-oss@sha256:b030b5dbffe2c789de51543763551c6b1fb6737c1030172a3a2d3b83c031588a'
        '/opt/dremio/jars/jdbc-driver/dremio-jdbc-driver-26.0.5-202509091642240013-f5051a07.jar'),
}


def build(dbx, mode, driver, output):
    arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine())
    if platform.system() != 'Linux' or not arch:
        raise RuntimeError('Requires Linux amd64 or arm64')
    pins = json.loads(PINS.read_text())
    verify_sources(dbx, pins)
    plugin = dbx / 'plugins/jdbc/build/libs/dbx-jdbc-plugin-all.jar'
    driver_class, version, digest, source = DRIVERS[mode]
    jdk = Path(shutil.which('javac') or 'javac').resolve(strict=True).parent
    compiler = subprocess.check_output([jdk / 'javac', '-version'], text=True).strip()
    if not compiler.startswith('javac 21'):
        raise RuntimeError('Requires JDK 21')
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as work:
        base = Path(work)
        root = base / 'package'
        (root / 'jdbc').mkdir(parents=True)
        for original, target, expected in [
            (driver, root / 'jdbc/driver.jar', digest),
            (plugin, root / 'dbx-jdbc-plugin.jar', pins['plugin_sha256']),
        ]:
            shutil.copyfile(original, target)
            if sha(target) != expected:
                raise ValueError('Unexpected artifact digest for ' + original.name)
        for name in ('LICENSE', 'NOTICE'):
            shutil.copyfile(dbx / name, root / ('DBX-' + name))
        with zipfile.ZipFile(root / 'jdbc/driver.jar') as archive:
            for name in archive.namelist():
                if name.startswith(('META-INF/LICENSE', 'META-INF/NOTICE', 'META-INF/DEPENDENCIES')) and name.count('/') == 1:
                    (root / ('DRIVER-' + Path(name).name)).write_bytes(archive.read(name))
        subprocess.run([jdk / 'jlink', '--add-modules',
                        'java.se,jdk.crypto.ec,jdk.unsupported,jdk.security.auth,jdk.management',
                        '--strip-debug', '--no-header-files', '--no-man-pages',
                        '--output', root / 'jre'], check=True)
        write_json(root / 'sources.json', {
            'dbx_revision': pins['dbx_revision'], 'plugin_version': pins['plugin_version'],
            'plugin_sha256': pins['plugin_sha256'], 'jdk': compiler, 'mode': mode,
            'jdbc_source': source, 'jdbc_sha256': digest,
        })
        files = [{'path': p.relative_to(root).as_posix(), 'sha256': sha(p),
                  'executable': bool(p.stat().st_mode & 0o111)}
                 for p in sorted(root.rglob('*')) if p.is_file()]
        licenses = [f['path'] for f in files if f['path'].startswith(('DBX-', 'DRIVER-', 'jre/legal/'))]
        write_json(root / 'manifest.json', {
            'format': 1, 'key': 'dremio', 'version': f'{mode}-{version}',
            'platform': 'linux-' + arch, 'runtime': 'java', 'executable': 'jre/bin/java',
            'main_class': MAIN, 'classpath': ['dbx-jdbc-plugin.jar'], 'profiles': ['dremio'],
            'jdbc': {'class': driver_class, 'classpath': ['jdbc/driver.jar']},
            'files': files, 'licenses': licenses, 'provenance': 'sources.json',
        })
        archive = base / 'dremio.zip'
        canonical_archive(root, archive)
        archive.chmod(0o600)
        os.link(archive, output)
    return sha(output)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--mode', choices=DRIVERS, required=True)
    parser.add_argument('--driver', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.mode, args.driver, args.output))
