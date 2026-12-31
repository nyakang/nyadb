"""Build deterministic DBX agent packages from pinned local Go modules."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile


ROOT = Path(__file__).resolve().parents[1]


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def build_package(dbx, output, *, key, directory, pins, connector=None):
    source = dbx / 'agents/drivers' / directory
    env = dict(os.environ, CGO_ENABLED='0', GOWORK='off', GOFLAGS='')

    def run(*args, cwd=source):
        return subprocess.check_output(args, cwd=cwd, env=env, text=True).strip()

    revision = run('git', 'rev-parse', 'HEAD')
    if run('git', 'status', '--porcelain', '--', '.', '../../versions.json'):
        raise ValueError(f'Use a clean DBX {key} driver and version manifest')
    version = json.loads((dbx / 'agents/versions.json').read_text())[key]
    target = run('go', 'env', 'GOOS') + '-' + run('go', 'env', 'GOARCH')
    output = output.resolve()
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as scratch:
        binary = Path(scratch) / 'agent'
        inputs = sorted(source.glob('*.go')) + [source / 'go.mod', source / 'go.sum']
        work = source
        expected = pins
        replacements = []
        if connector is not None:
            # Use a relative replacement in a private copy. The binary and
            # build info must not embed a workstation or temporary directory.
            work = Path(scratch) / 'driver'
            work.mkdir()
            for file in inputs:
                (work / file.name).write_bytes(file.read_bytes())
            patch = connector(work / 'connector')
            name, release, checksum = pins[0]
            original = json.loads(run('go', 'list', '-mod=readonly', '-m', '-json', name))
            if ('Replace' in original or original['Version'] != release or
                    original.get('Sum') != checksum):
                raise ValueError(f'Unexpected {key} connector')
            run('go', 'mod', 'edit', f'-replace={name}=./connector', cwd=work)
            expected = [pins[0][:2], *pins[1:]]
            replacements = [['=>', './connector', '(devel)']]
            version += '-' + patch['revision']
        run('go', 'build', '-mod=readonly', '-buildvcs=false', '-trimpath',
            '-ldflags=-s -w', '-o', str(binary), '.', cwd=work)
        info = run('go', 'version', '-m', str(binary)).splitlines()
        deps = [line.split()[1:] for line in info[1:] if line.strip().startswith('dep\t')]
        if deps != expected or [line.split() for line in info if '=>' in line] != replacements:
            raise ValueError(f'Unexpected {key} driver dependency or module replacement')
        goroot = Path(run('go', 'env', 'GOROOT'))
        payload = {
            'bin/agent': binary.read_bytes(),
            'licenses/dbx-LICENSE': (dbx / 'LICENSE').read_bytes(),
            'licenses/dbx-NOTICE': (dbx / 'NOTICE').read_bytes(),
            'licenses/go-LICENSE': (goroot / 'LICENSE').read_bytes(),
        }
        for name, _, _ in pins:
            module = Path(run('go', 'list', '-mod=readonly', '-m', '-f', '{{.Dir}}', name, cwd=work))
            prefix = key if len(deps) == 1 else name.replace('/', '-')
            for file in sorted(module.iterdir()):
                if (file.is_file() and file.suffix.lower() in ('', '.txt', '.md', '.rst') and
                        file.stem.lower() in ('license', 'licence', 'notice', 'copying')):
                    payload[f'licenses/{prefix}-{file.name}'] = file.read_bytes()
        provenance = {
            'dbx_head': revision, 'driver': pins[0], 'go': run('go', 'version'),
            'sources': {p.relative_to(dbx).as_posix(): digest(p.read_bytes()) for p in inputs},
            'build_info': info[1:],
        }
        if len(pins) > 1:
            provenance['dependencies'] = pins
        if connector is not None:
            provenance['connector_patch'] = patch
            payload['licenses/connector-NYADB_PATCHES.md'] = (work / 'connector/NYADB_PATCHES.md').read_bytes()
        payload['sources.json'] = json.dumps(provenance, indent=2).encode()
        manifest = {
            'format': 1, 'key': key, 'version': version, 'platform': target,
            'runtime': 'native', 'executable': 'bin/agent', 'profiles': [key],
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
