#!/usr/bin/env python3
"""Build a private Linux Uxdb driver from the local DBX checkout and JDK 21."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


def build(dbx, dependencies, output):
    return build_package(
        dbx, dependencies, dbx / 'agents/drivers/uxdb/libs', output,
        key='uxdb', version='2.1.2.3p', main='com.dbx.agent.uxdb.UxdbAgent',
        pins={'uxdbjdbc-2.1.2.3p.jre8.jar': '5e80fd4ceb270033e394ed5a1d94ed99dcfd44e777896a421f9f0b102c277c4e'},
    )


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.output))
