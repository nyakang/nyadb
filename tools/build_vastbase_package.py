#!/usr/bin/env python3
"""Build a private DBX Vastbase agent with NyaDB's TLS cancellation fix."""

import argparse
import json
from pathlib import Path

from native_agent_package import ROOT, build_package, digest


PINS = [
    ['gitcode.com/opengauss/openGauss-connector-go-pq', 'v1.0.9',
     'h1:0JBGKG5oMVxd7ZL/ZqM6IhUd2fpuiZj3bpvcg/wSoV4='],
    ['github.com/tjfoc/gmsm', 'v1.4.1',
     'h1:aMe1GlZb+0bLjn+cKTPEvvn9oUEBlJitaZiiBwsbgho='],
    ['golang.org/x/crypto', 'v0.0.0-20210711020723-a769d52b0f97',
     'h1:/UOmuWzQfxxo9UtlXMwuQU8CMgg1eZXqTRwkSQJWKOI='],
    ['golang.org/x/text', 'v0.3.3',
     'h1:cokOdA+Jmi5PJGXLlLllQSgYigAEfHXJAERHVMaCc2k='],
    ['golang.org/x/xerrors', 'v0.0.0-20200804184101-5ec99f83aff1',
     'h1:go1bK/D/BFZV2I8cIQd1NKEZ+0owSTG1fDTci4IqFcE='],
]


PATCHES = {
    'connector.go': '279be3ff62f7a2c7872066a63cdb6fcb6b8b69b3f32ef894b3e2f68c447b55a6',
    'conn_go18.go': '3557b6ece7c1d8f0ee7dc9ca8a8af7b2c36b13f5483442b71e63454ad00a93b0',
}


def stage_connector(destination, source=ROOT / 'third_party/opengauss_pq'):
    raw = (source / 'UPSTREAM.json').read_bytes()
    if digest(raw) != '61df8a921da0c722b434f4f384e4437bce5b29336dcdef37bdde018d42048031':
        raise ValueError('Unexpected openGauss source inventory')
    upstream = json.loads(raw)
    if [upstream['module'], upstream['version'], upstream['module_sum']] != PINS[0]:
        raise ValueError('Unexpected openGauss release')
    sources = {}
    for entry in upstream['files']:
        name = entry['path']
        data = (source / name).read_bytes()
        sources[name] = digest(data)
        if sources[name] != PATCHES.get(name, entry['upstream_sha256']):
            raise ValueError(f'Unexpected connector file {name}')
        target = destination / name
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
    (destination / 'NYADB_PATCHES.md').write_bytes((source / 'NYADB_PATCHES.md').read_bytes())
    return {'revision': 'nyadb.1', 'upstream_commit': upstream['commit'], 'sources': sources}


def build(dbx, output):
    return build_package(dbx, output, key='vastbase', directory='vastbase-go', pins=PINS,
                         connector=stage_connector)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.output))
