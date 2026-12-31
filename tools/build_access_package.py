#!/usr/bin/env python3
"""Build a private Linux Access driver using JDK 21 and local pinned jars."""
import argparse
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tempfile
import zipfile

from verify_agent_h2_fixture import PINS, ROOT, sha


MAIN = 'com.dbx.agent.access.AccessAgent'
ACCESS_JARS = {
    'ucanaccess-5.3.0.jar': '2293f6c968e18f26e572d1eb681b1faed6f64fcddb49537f822ff8170f739c2a',
    'jackcess-5.2.0.jar': '9451d6f336cfaa82f5af178d5f6668b933cda4f27e261f29a1faa83630f95775',
    'jackcess-encrypt-5.2.0.jar': 'd6a315647184ef925cbf75c18e0630f7fab9f3ca52cf99fb46d6255848a431ca',
    'hsqldb-2.7.4.jar': '5fab2bb4384ac06b762638c8fa2740c944b8d080e4796c0c6c2af8b90dd4e5ad',
    'bcprov-jdk18on-1.86.jar': '2af190b300cbb0b35e248ccf5f4a06b6072030aeb3da7a98ec73abe5b4cb371f',
}


def build(dbx, dependencies, access_jars, output):
    arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine())
    if platform.system() != 'Linux' or not arch:
        raise RuntimeError('Requires Linux amd64 or arm64')
    jdk = Path(shutil.which('javac') or 'javac').resolve(strict=True).parent
    sources = sorted((dbx / 'agents/common/src/main/java').rglob('*.java'))
    sources.extend(sorted((dbx / 'agents/drivers/access/src/main/java').rglob('*.java')))
    if not any(path.name == 'AccessAgent.java' for path in sources):
        raise ValueError('Missing Access agent sources')
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as scratch:
        base = Path(scratch)
        package, classes = base / 'package', base / 'classes'
        package.mkdir()
        classes.mkdir()
        jars = []
        for _, name, version, expected, _ in PINS:
            if name not in {'gson', 'HikariCP', 'slf4j-api', 'slf4j-nop'}:
                continue
            jar = dependencies / f'{name}-{version}.jar'
            target = package / jar.name
            shutil.copyfile(jar, target)
            if sha(target) != expected:
                raise ValueError(f'Unexpected dependency digest for {jar.name}')
            jars.append(target)
        for name, expected in ACCESS_JARS.items():
            target = package / name
            shutil.copyfile(access_jars / name, target)
            if sha(target) != expected:
                raise ValueError(f'Unexpected dependency digest for {name}')
            jars.append(target)
        subprocess.run([jdk / 'javac', '--release', '21', '-encoding', 'UTF-8',
                        '-cp', os.pathsep.join(map(str, jars)), '-d', classes,
                        *sources], check=True)
        shutil.copytree(dbx / 'agents/common/src/main/resources', classes, dirs_exist_ok=True)
        agent = package / 'access-agent.jar'
        subprocess.run([jdk / 'jar', '--create', '--file', agent, '--main-class',
                        MAIN, '-C', classes, '.'], check=True)
        subprocess.run([jdk / 'jlink', '--add-modules',
                        'java.base,java.sql,java.sql.rowset,java.desktop,jdk.charsets,java.naming,java.management,java.logging,java.xml,java.security.jgss,jdk.crypto.ec,jdk.unsupported',
                        '--strip-debug', '--no-header-files', '--no-man-pages',
                        '--output', package / 'jre'], check=True)
        shutil.copyfile(dbx / 'LICENSE', package / 'DBX-LICENSE')
        shutil.copyfile(dbx / 'NOTICE', package / 'DBX-NOTICE')
        provenance = {
            'dbx_head': subprocess.check_output(['git', '-C', dbx, 'rev-parse', 'HEAD'], text=True).strip(),
            'sources': {str(path.relative_to(dbx)): sha(path) for path in sources},
            'dependencies': {path.name: sha(path) for path in jars},
            'jdk': subprocess.check_output([jdk / 'javac', '-version'], text=True).strip(),
        }
        (package / 'sources.json').write_text(json.dumps(provenance, indent=2))
        files = [{'path': path.relative_to(package).as_posix(), 'sha256': sha(path),
                  'executable': bool(path.stat().st_mode & 0o111)}
                 for path in sorted(package.rglob('*')) if path.is_file()]
        manifest = {
            'format': 1, 'key': 'access', 'version': '5.3.0',
            'platform': 'linux-' + arch, 'runtime': 'java', 'executable': 'jre/bin/java',
            'main_class': MAIN, 'classpath': [agent.name] + [path.name for path in jars],
            'profiles': ['access'], 'files': files, 'provenance': 'sources.json',
            'licenses': ['DBX-LICENSE', 'DBX-NOTICE'] +
                        [item['path'] for item in files if item['path'].startswith('jre/legal/')],
        }
        archive = base / 'package.zip'
        with zipfile.ZipFile(archive, 'w', compression=zipfile.ZIP_DEFLATED) as z:
            z.writestr('manifest.json', json.dumps(manifest, indent=2))
            for item in files:
                z.writestr(item['path'], (package / item['path']).read_bytes())
        archive.chmod(0o600)
        os.link(archive, output)
    return sha(output)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--access-jars', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.access_jars, args.output))
