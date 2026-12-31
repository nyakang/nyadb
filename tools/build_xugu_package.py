#!/usr/bin/env python3
"""Build a private Xugu native driver from the unmodified DBX Go module."""

import argparse
from pathlib import Path

from native_agent_package import ROOT, build_package


MODULE = 'gitee.com/XuguDB/go-xugu-driver'
VERSION = 'v1.0.12'
CHECKSUM = 'h1:Le49iCI5YJBmQDJUUWx2SHHR3aYio0CTFjNx5O8m2Ew='


def build(dbx, output):
    return build_package(dbx, output, key='xugu', directory='xugu',
                         pins=[[MODULE, VERSION, CHECKSUM]])


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.output))
