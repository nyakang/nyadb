#!/usr/bin/env python3
"""Build a private Linux Db2 11.5.9 test bundle from licensed local inputs.

Supply db2jcc4.jar and ese_LI_en from the accepted Db2 distribution.
Uses JDK 21 and the same verified Java dependencies as the H2 fixture.
Does not download software, accept licenses, or install a driver.
"""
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


MAIN = 'com.dbx.agent.db2.Db2Agent'
JCC_SHA256 = '3d7ddbfe04b63cc349fe6cc7f5aaf92cf21a1a11dd57225298aa716f9f4ecda4'


def build(dbx, dependencies, jcc, license_file, output):
    arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine())
    if platform.system() != 'Linux' or not arch:
        raise RuntimeError('Requires Linux amd64 or arm64')
    if sha(jcc) != JCC_SHA256 or not license_file.stat().st_size:
        raise ValueError('Expected Db2 11.5.9 db2jcc4.jar and its license')
    jdk = Path(shutil.which('javac') or 'javac').resolve(strict=True).parent
    sources = sorted((dbx / 'agents/common/src/main/java').rglob('*.java'))
    sources.extend(sorted((dbx / 'agents/drivers/db2/src/main/java').rglob('*.java')))
    if not any(path.name == 'Db2Agent.java' for path in sources):
        raise ValueError('Missing Db2 agent sources')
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
        shutil.copyfile(jcc, package / 'db2jcc4.jar')
        if sha(package / 'db2jcc4.jar') != JCC_SHA256:
            raise ValueError('JCC changed during packaging')
        jars.append(package / 'db2jcc4.jar')
        subprocess.run([jdk / 'javac', '--release', '21', '-encoding', 'UTF-8',
                        '-cp', os.pathsep.join(map(str, jars)), '-d', classes,
                        *sources], check=True)
        shutil.copytree(dbx / 'agents/common/src/main/resources', classes, dirs_exist_ok=True)
        agent = package / 'db2-agent.jar'
        subprocess.run([jdk / 'jar', '--create', '--file', agent, '--main-class',
                        MAIN, '-C', classes, '.'], check=True)
        subprocess.run([jdk / 'jlink', '--add-modules',
                        'java.base,java.sql,java.naming,java.management,java.logging,java.xml,java.security.jgss,jdk.crypto.ec,jdk.unsupported',
                        '--strip-debug', '--no-header-files', '--no-man-pages',
                        '--output', package / 'jre'], check=True)
        shutil.copyfile(dbx / 'LICENSE', package / 'DBX-LICENSE')
        shutil.copyfile(dbx / 'NOTICE', package / 'DBX-NOTICE')
        shutil.copyfile(license_file, package / 'IBM-LICENSE')
        provenance = {
            'dbx_head': subprocess.check_output(['git', '-C', dbx, 'rev-parse', 'HEAD'], text=True).strip(),
            'sources': {str(path.relative_to(dbx)): sha(path) for path in sources},
            'jcc': 'IBM Db2 LUW 11.5.9.0 db2jcc4.jar',
            'jdk': subprocess.check_output([jdk / 'javac', '-version'], text=True).strip(),
        }
        (package / 'sources.json').write_text(json.dumps(provenance, indent=2))
        files = [{'path': path.relative_to(package).as_posix(), 'sha256': sha(path),
                  'executable': bool(path.stat().st_mode & 0o111)}
                 for path in sorted(package.rglob('*')) if path.is_file()]
        manifest = {
            'format': 1, 'key': 'db2', 'version': '11.5.9.0',
            'platform': 'linux-' + arch, 'runtime': 'java', 'executable': 'jre/bin/java',
            'main_class': MAIN, 'classpath': [agent.name] + [path.name for path in jars],
            'profiles': ['db2'], 'files': files, 'provenance': 'sources.json',
            'licenses': ['DBX-LICENSE', 'DBX-NOTICE', 'IBM-LICENSE'] +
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
    parser.add_argument('--jcc', type=Path, required=True)
    parser.add_argument('--license', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.jcc, args.license, args.output))
