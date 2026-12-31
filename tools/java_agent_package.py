"""Package DBX Java agents with verified local dependencies and a private JRE."""
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import tempfile
import zipfile

from verify_agent_h2_fixture import PINS, sha


def build_package(dbx, dependencies, driver_jars, output, *, key, version, main, pins):
    arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine())
    if platform.system() != 'Linux' or not arch:
        raise RuntimeError('Requires Linux amd64 or arm64')
    jdk = Path(shutil.which('javac') or 'javac').resolve(strict=True).parent
    sources = sorted((dbx / 'agents/common/src/main/java').rglob('*.java'))
    sources.extend(sorted((dbx / f'agents/drivers/{key}/src/main/java').rglob('*.java')))
    if not any(path.name == main.rsplit('.', 1)[1] + '.java' for path in sources):
        raise ValueError(f'Missing {key} agent sources')
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as scratch:
        base = Path(scratch)
        package, classes = base / 'package', base / 'classes'
        package.mkdir()
        classes.mkdir()
        jars = []
        for _, name, dep_version, expected, _ in PINS:
            if name not in {'gson', 'HikariCP', 'slf4j-api', 'slf4j-nop'}:
                continue
            jar = dependencies / f'{name}-{dep_version}.jar'
            target = package / jar.name
            shutil.copyfile(jar, target)
            if sha(target) != expected:
                raise ValueError(f'Unexpected dependency digest for {jar.name}')
            jars.append(target)
        for name, expected in pins.items():
            target = package / name
            shutil.copyfile(driver_jars / name, target)
            if sha(target) != expected:
                raise ValueError(f'Unexpected dependency digest for {name}')
            jars.append(target)
        subprocess.run([jdk / 'javac', '--release', '21', '-encoding', 'UTF-8',
                        '-cp', os.pathsep.join(map(str, jars)), '-d', classes,
                        *sources], check=True)
        shutil.copytree(dbx / 'agents/common/src/main/resources', classes, dirs_exist_ok=True)
        agent = package / f'{key}-agent.jar'
        subprocess.run([jdk / 'jar', '--create', '--file', agent, '--main-class',
                        main, '-C', classes, '.'], check=True)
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
            'format': 1, 'key': key, 'version': version,
            'platform': 'linux-' + arch, 'runtime': 'java', 'executable': 'jre/bin/java',
            'main_class': main, 'classpath': [agent.name] + [path.name for path in jars],
            'profiles': [key], 'files': files, 'provenance': 'sources.json',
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
