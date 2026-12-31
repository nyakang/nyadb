#!/usr/bin/env python3
"""Build a private Linux Access driver using JDK 21 and local pinned jars."""
import argparse
from pathlib import Path

from java_agent_package import build_package
from verify_agent_h2_fixture import ROOT


MAIN = 'com.dbx.agent.access.AccessAgent'
ACCESS_JARS = {
    'ucanaccess-5.3.0.jar': '2293f6c968e18f26e572d1eb681b1faed6f64fcddb49537f822ff8170f739c2a',
    'jackcess-5.2.0.jar': '9451d6f336cfaa82f5af178d5f6668b933cda4f27e261f29a1faa83630f95775',
    'jackcess-encrypt-5.2.0.jar': 'd6a315647184ef925cbf75c18e0630f7fab9f3ca52cf99fb46d6255848a431ca',
    'hsqldb-2.7.4.jar': '5fab2bb4384ac06b762638c8fa2740c944b8d080e4796c0c6c2af8b90dd4e5ad',
    'bcprov-jdk18on-1.86.jar': '2af190b300cbb0b35e248ccf5f4a06b6072030aeb3da7a98ec73abe5b4cb371f',
}


def build(dbx, dependencies, access_jars, output):
    return build_package(dbx, dependencies, access_jars, output,
                         key='access', version='5.3.0', main=MAIN, pins=ACCESS_JARS)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dbx', type=Path, default=ROOT / 'temp/dbx')
    parser.add_argument('--dependencies', type=Path, default=ROOT / 'build/agentbridge/dependencies')
    parser.add_argument('--access-jars', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(build(args.dbx, args.dependencies, args.access_jars, args.output))
