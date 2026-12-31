#!/usr/bin/env python3
"""Build a private Vastbase native driver from the unmodified DBX Go module."""

import argparse
from pathlib import Path

from native_agent_package import ROOT, build_package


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


def build(dbx, output):
    return build_package(dbx, output, key='vastbase', directory='vastbase-go', pins=PINS)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.output))
