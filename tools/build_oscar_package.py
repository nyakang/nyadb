#!/usr/bin/env python3
"""Build a private Linux OSCAR driver from the local DBX checkout and JDK 21."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


def build(dbx, dependencies, output):
    return build_package(
        dbx, dependencies, dbx / 'agents/drivers/oscar/libs', output,
        key='oscar', version='4.1.167', main='com.dbx.agent.oscar.OscarAgent',
        pins={'oscarJDBC8.jar': '91a05d96da16d57b906cd488cc8c90066fa3878ef17bbf48b88a9d083bafb7be'},
    )


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.output))
