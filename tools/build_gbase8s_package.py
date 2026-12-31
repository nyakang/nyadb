#!/usr/bin/env python3
"""Build a private Linux GBase 8s driver from the local DBX checkout, jdbc 3.6.5.218_nobson and JDK 21."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


def build(dbx, dependencies, output):
    return build_package(
        dbx, dependencies, dependencies, output,
        key='gbase8s', version='3.6.5.218_nobson', main='com.dbx.agent.gbase8s.Gbase8sAgent',
        pins={'jdbc-3.6.5.218_nobson.jar': '4d3b1dd24c454693d1a13d1dc0d5629b7ade62614ca5398eca3b1c29e890c904'},
    )


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.output))
