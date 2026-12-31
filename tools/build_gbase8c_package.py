#!/usr/bin/env python3
"""Build a private Linux GBase 8c driver from the local DBX checkout and JDK 21."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


def build(dbx, dependencies, output):
    return build_package(
        dbx, dependencies, dbx / 'agents/drivers/gbase8c/libs', output,
        key='gbase8c', version='3.0.0B02', main='com.dbx.agent.gbase8c.Gbase8cAgent',
        pins={'gbase8c-jdbc-3.0.0B02.jar': 'fe115f05124f6b9f37e49c829a0def28f7d09a6d871dd62a0c9f856b0aaa7e91'},
    )


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.output))
