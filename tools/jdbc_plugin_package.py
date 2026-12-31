"""Create private DBX JDBC bundles from fixed local artifacts."""
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tempfile
import zipfile

from build_prestosql_package import MAIN, PINS, canonical_archive, sha, verify_sources, write_json


def build_bundle(dbx, product, mode, driver_class, version, artifacts, output):
    arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine())
    if platform.system() != 'Linux' or not arch:
        raise RuntimeError('Requires Linux amd64 or arm64')
    pins = json.loads(PINS.read_text())
    verify_sources(dbx, pins)
    plugin = dbx / 'plugins/jdbc/build/libs/dbx-jdbc-plugin-all.jar'
    jdk = Path(shutil.which('javac') or 'javac').resolve(strict=True).parent
    compiler = subprocess.check_output([jdk / 'javac', '-version'], text=True).strip()
    if not compiler.startswith('javac 21'):
        raise RuntimeError('Requires JDK 21')
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as work:
        base = Path(work)
        root = base / 'package'
        (root / 'jdbc').mkdir(parents=True)
        shutil.copyfile(plugin, root / 'dbx-jdbc-plugin.jar')
        if sha(root / 'dbx-jdbc-plugin.jar') != pins['plugin_sha256']:
            raise ValueError('Unexpected DBX JDBC plugin digest')
        for name in ('LICENSE', 'NOTICE'):
            shutil.copyfile(dbx / name, root / ('DBX-' + name))
        classpath = []
        for i, (original, digest, source) in enumerate(artifacts):
            stem = 'driver' if i == 0 else f'library-{i}'
            relative = f'jdbc/{stem}.jar'
            target = root / relative
            shutil.copyfile(original, target)
            if sha(target) != digest:
                raise ValueError('Unexpected artifact digest for ' + original.name)
            classpath.append(relative)
            with zipfile.ZipFile(target) as archive:
                for name in archive.namelist():
                    if name.startswith(('META-INF/LICENSE', 'META-INF/NOTICE', 'META-INF/DEPENDENCIES')) and name.count('/') == 1:
                        (root / (stem.upper() + '-' + Path(name).name)).write_bytes(archive.read(name))
        subprocess.run([jdk / 'jlink', '--add-modules',
                        'java.se,jdk.crypto.ec,jdk.unsupported,jdk.security.auth,jdk.management',
                        '--strip-debug', '--no-header-files', '--no-man-pages',
                        '--output', root / 'jre'], check=True)
        write_json(root / 'sources.json', {
            'dbx_revision': pins['dbx_revision'], 'plugin_version': pins['plugin_version'],
            'plugin_sha256': pins['plugin_sha256'], 'jdk': compiler, 'mode': mode,
            'jdbc_source': artifacts[0][2], 'jdbc_sha256': artifacts[0][1],
            **({'libraries': [{'source': src, 'sha256': digest} for _, digest, src in artifacts[1:]]}
               if len(artifacts) > 1 else {}),
        })
        files = [{'path': p.relative_to(root).as_posix(), 'sha256': sha(p),
                  'executable': bool(p.stat().st_mode & 0o111)}
                 for p in sorted(root.rglob('*')) if p.is_file()]
        licenses = [f['path'] for f in files if f['path'].startswith(('DBX-', 'DRIVER-', 'LIBRARY-', 'jre/legal/'))]
        write_json(root / 'manifest.json', {
            'format': 1, 'key': product, 'version': f'{mode}-{version}',
            'platform': 'linux-' + arch, 'runtime': 'java', 'executable': 'jre/bin/java',
            'main_class': MAIN, 'classpath': ['dbx-jdbc-plugin.jar'], 'profiles': [product],
            'jdbc': {'class': driver_class, 'classpath': classpath},
            'files': files, 'licenses': licenses, 'provenance': 'sources.json',
        })
        archive = base / f'{product}.zip'
        canonical_archive(root, archive)
        archive.chmod(0o600)
        os.link(archive, output)
    return sha(output)
