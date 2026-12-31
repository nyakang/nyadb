#!/usr/bin/env python3
"""Build a private Xugu native driver from the unmodified DBX Go module."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile


ROOT = Path(__file__).resolve().parents[1]
MODULE = 'gitee.com/XuguDB/go-xugu-driver'
VERSION = 'v1.0.12'
CHECKSUM = 'h1:Le49iCI5YJBmQDJUUWx2SHHR3aYio0CTFjNx5O8m2Ew='


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def build(dbx, output):
    source = dbx / 'agents/drivers/xugu'
    env = dict(os.environ, CGO_ENABLED='0', GOWORK='off', GOFLAGS='')

    def run(*args):
        return subprocess.check_output(args, cwd=source, env=env, text=True).strip()

    revision = run('git', 'rev-parse', 'HEAD')
    if run('git', 'status', '--porcelain', '--', '.', '../../versions.json'):
        raise ValueError('Use a clean DBX Xugu driver and version manifest')
    version = json.loads((dbx / 'agents/versions.json').read_text())['xugu']
    target = run('go', 'env', 'GOOS') + '-' + run('go', 'env', 'GOARCH')
    output = output.resolve()
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as scratch:
        binary = Path(scratch) / 'agent'
        run('go', 'build', '-mod=readonly', '-buildvcs=false', '-trimpath',
            '-ldflags=-s -w', '-o', str(binary), '.')
        info = run('go', 'version', '-m', str(binary)).splitlines()
        deps = [line.split()[1:] for line in info[1:] if line.strip().startswith('dep\t')]
        if deps != [[MODULE, VERSION, CHECKSUM]] or any('=>' in line for line in info):
            raise ValueError('Unexpected Xugu driver dependency or module replacement')
        goroot = Path(run('go', 'env', 'GOROOT'))
        payload = {
            'bin/agent': binary.read_bytes(),
            'licenses/dbx-LICENSE': (dbx / 'LICENSE').read_bytes(),
            'licenses/dbx-NOTICE': (dbx / 'NOTICE').read_bytes(),
            'licenses/go-LICENSE': (goroot / 'LICENSE').read_bytes(),
        }
        module = Path(run('go', 'list', '-mod=readonly', '-m', '-f', '{{.Dir}}', MODULE))
        for file in sorted(module.iterdir()):
            if file.is_file() and file.stem.lower() in ('license', 'licence', 'notice', 'copying'):
                payload['licenses/xugu-' + file.name] = file.read_bytes()
        inputs = sorted(source.glob('*.go')) + [source / 'go.mod', source / 'go.sum']
        payload['sources.json'] = json.dumps({
            'dbx_head': revision, 'driver': deps[0], 'go': run('go', 'version'),
            'sources': {p.relative_to(dbx).as_posix(): digest(p.read_bytes()) for p in inputs},
            'build_info': info[1:],
        }, indent=2).encode()
        manifest = {
            'format': 1, 'key': 'xugu', 'version': version, 'platform': target,
            'runtime': 'native', 'executable': 'bin/agent', 'profiles': ['xugu'],
            'provenance': 'sources.json',
            'licenses': sorted(k for k in payload if k.startswith('licenses/')),
            'files': [{'path': k, 'sha256': digest(v), 'executable': k == 'bin/agent'}
                      for k, v in sorted(payload.items())],
        }
        archive = Path(scratch) / 'bundle.zip'
        with zipfile.ZipFile(archive, 'w') as z:
            for name, raw in [('manifest.json', json.dumps(manifest).encode()), *sorted(payload.items())]:
                z.writestr(zipfile.ZipInfo(name), raw, compress_type=zipfile.ZIP_DEFLATED)
        archive.chmod(0o600)
        os.link(archive, output)
    return digest(output.read_bytes())


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.output))
