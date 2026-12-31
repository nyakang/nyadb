#!/usr/bin/env python3
"""Build a private Linux GBase 8a driver from the local DBX checkout and JDK 21."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


def build(dbx, dependencies, output):
    return build_package(
        dbx, dependencies, dbx / 'agents/drivers/gbase8a/libs', output,
        key='gbase8a', version='9.5.0.10-build1', main='com.dbx.agent.gbase8a.Gbase8aAgent',
        pins={'gbase-connector-java-9.5.0.10-build1-bin.jar': 'ac3d899f717c9fc6ae53277dd1d619884d619358ddfa9026db5add80e1d62ba8'},
    )


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.output))
