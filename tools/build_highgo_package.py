#!/usr/bin/env python3
"""Build a private Linux HighGo driver from the local DBX checkout, HgdbJdbc 6.2.5 and JDK 21."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


def build(dbx, dependencies, output):
    return build_package(
        dbx, dependencies, dependencies, output,
        key='highgo', version='6.2.5', main='com.dbx.agent.highgo.HighgoAgent',
        pins={'HgdbJdbc-6.2.5.jar': '189e2559967c895955a0d2d41d1a6dbdf9b4271a5ddf6bcf045fceba830b5538'},
    )


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.output))
