#!/usr/bin/env python3
"""Build a private Linux YashanDB driver using JDK 21 and local pinned jars."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


MAIN = 'com.dbx.agent.yashandb.YashandbAgent'
YASHANDB_JARS = {
    'yashandb-jdbc-1.10.7.jar': '0814694886721c050f2c4a3103dd41733a0426f8cbc18f6a46e9b356c639f5c4',
}


def build(dbx, dependencies, yashandb_jars, output):
    return build_package(dbx, dependencies, yashandb_jars, output,
                         key='yashandb', version='1.10.7', main=MAIN, pins=YASHANDB_JARS)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--yashandb-jars', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.yashandb_jars, args.output))
