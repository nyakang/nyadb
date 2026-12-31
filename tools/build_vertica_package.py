#!/usr/bin/env python3
"""Build a private Linux Vertica driver from the local DBX checkout, vertica-jdbc 25.3.0-0 and JDK 21."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


def build(dbx, dependencies, output):
    return build_package(
        dbx, dependencies, dependencies, output,
        key='vertica', version='25.3.0-0', main='com.dbx.agent.vertica.VerticaAgent',
        pins={'vertica-jdbc-25.3.0-0.jar': 'f43c4ed61a9639d95214e00c888fd21c4ea283d60ca2ce06c6855a774ff5e583'},
    )


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.output))
